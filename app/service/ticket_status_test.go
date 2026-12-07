package service

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/app/repository"
	"github.com/vyerru/lapor-kampus/helper"
)

var allTicketStatuses = []model.TicketStatus{
	model.TicketStatusOpen,
	model.TicketStatusAssigned,
	model.TicketStatusInProgress,
	model.TicketStatusWaiting,
	model.TicketStatusResolved,
	model.TicketStatusClosed,
}

var allRoles = []string{
	model.RoleMahasiswa,
	model.RoleAgen,
	model.RoleSupervisor,
	model.RoleAdmin,
}

func TestCanTransition(t *testing.T) {
	// Spesifikasi PRD §7 ditulis ulang di sini, bukan diturunkan dari
	// implementasi, supaya perubahan tabel produksi langsung terlihat.
	allowed := map[string][]string{
		"OPEN>ASSIGNED":            {model.RoleAgen, model.RoleSupervisor, model.RoleAdmin},
		"ASSIGNED>IN_PROGRESS":     {model.RoleAgen},
		"IN_PROGRESS>WAITING_USER": {model.RoleAgen},
		"WAITING_USER>IN_PROGRESS": {model.RoleMahasiswa},
		"IN_PROGRESS>RESOLVED":     {model.RoleAgen},
		"RESOLVED>CLOSED":          {model.RoleMahasiswa, model.RoleSupervisor, model.RoleAdmin},
		"RESOLVED>OPEN":            {model.RoleMahasiswa},
		"OPEN>CLOSED":              {model.RoleSupervisor, model.RoleAdmin},
		"ASSIGNED>CLOSED":          {model.RoleSupervisor, model.RoleAdmin},
	}

	for _, from := range allTicketStatuses {
		for _, to := range allTicketStatuses {
			key := string(from) + ">" + string(to)
			for _, role := range allRoles {
				wantAllowed := isStatus(allowed[key], role)
				err := CanTransition(from, to, role)
				if wantAllowed && err != nil {
					t.Errorf("%s oleh %s seharusnya boleh, dapat error: %v", key, role, err)
				}
				if !wantAllowed {
					requireInvalidTransition(t, err)
				}
			}
		}
	}
}

func TestCanTransitionPeranTidakDikenal(t *testing.T) {
	requireInvalidTransition(t, CanTransition(
		model.TicketStatusOpen, model.TicketStatusAssigned, "tamu"))
}

func TestCanTransitionStatusTidakDikenal(t *testing.T) {
	requireInvalidTransition(t, CanTransition(
		model.TicketStatus("DONE"), model.TicketStatusClosed, model.RoleAdmin))
}

func requireInvalidTransition(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("ingin INVALID_TRANSITION, dapat nil")
	}
	var appErr *helper.AppError
	if !errors.As(err, &appErr) {
		t.Fatalf("error bukan AppError: %T", err)
	}
	if appErr.Code != helper.CodeInvalidTransition {
		t.Fatalf("code = %q, ingin %q", appErr.Code, helper.CodeInvalidTransition)
	}
	if appErr.Status != fiber.StatusUnprocessableEntity {
		t.Fatalf("status = %d, ingin %d", appErr.Status, fiber.StatusUnprocessableEntity)
	}
}

func TestDueAt(t *testing.T) {
	wib := time.FixedZone("WIB", 7*60*60)
	created := time.Date(2026, 1, 1, 10, 0, 0, 0, wib)

	got := DueAt(created, 24)
	want := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("DueAt = %v, ingin %v", got, want)
	}
	if got.Location() != time.UTC {
		t.Fatalf("zona = %v, ingin UTC", got.Location())
	}
}

func TestUpdateStatusBerhasil(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 9, Role: model.RoleAgen}

	ticket := model.Ticket{ID: 5, RequesterID: 7, Status: model.TicketStatusInProgress}
	f.tickets.findByIDFn = func(_ context.Context, id int) (model.Ticket, error) {
		if id != 5 {
			t.Fatalf("FindByID id = %d, ingin 5", id)
		}
		return ticket, nil
	}

	var gotResolved *time.Time
	f.tickets.updateStatusFn = func(
		_ context.Context, id int, from, to model.TicketStatus, resolvedAt *time.Time,
	) (model.Ticket, error) {
		if id != 5 || from != model.TicketStatusInProgress || to != model.TicketStatusResolved {
			t.Fatalf("argumen UpdateStatus tidak sesuai: %d %s %s", id, from, to)
		}
		gotResolved = resolvedAt
		updated := ticket
		updated.Status = to
		updated.ResolvedAt = resolvedAt
		return updated, nil
	}

	resp := f.request(http.MethodPatch, "/tickets/5/status", `{"status":"RESOLVED"}`)
	f.expectStatus(resp, http.StatusOK)
	body := decodeBody[ticketSuccess[model.Ticket]](t, resp)
	if body.Data.Status != model.TicketStatusResolved {
		t.Fatalf("status = %s, ingin RESOLVED", body.Data.Status)
	}

	if gotResolved == nil || !gotResolved.Equal(f.now) {
		t.Fatalf("resolved_at = %v, ingin %v", gotResolved, f.now)
	}
	if len(f.events.events) != 1 {
		t.Fatalf("jumlah event = %d, ingin 1", len(f.events.events))
	}
	event := f.events.events[0]
	if event.ActorID != 9 || event.ToStatus != model.TicketStatusResolved {
		t.Fatalf("event tidak sesuai: %+v", event)
	}
	if event.FromStatus == nil || *event.FromStatus != model.TicketStatusInProgress {
		t.Fatalf("from_status tidak sesuai: %v", event.FromStatus)
	}
	if len(f.outbox.entries) != 1 || f.outbox.entries[0].event != "ticket.status_changed" {
		t.Fatalf("outbox tidak sesuai: %+v", f.outbox.entries)
	}
}

func TestUpdateStatusTransisiIlegal(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 9, Role: model.RoleAgen}
	f.tickets.findByIDFn = func(_ context.Context, _ int) (model.Ticket, error) {
		return model.Ticket{ID: 5, RequesterID: 7, Status: model.TicketStatusOpen}, nil
	}

	resp := f.request(http.MethodPatch, "/tickets/5/status", `{"status":"RESOLVED"}`)
	f.expectStatus(resp, http.StatusUnprocessableEntity)
	body := decodeBody[model.ErrorResponse](t, resp)
	if body.Code != helper.CodeInvalidTransition {
		t.Fatalf("code = %q, ingin %q", body.Code, helper.CodeInvalidTransition)
	}
	if f.runTxCalls != 0 {
		t.Fatalf("transaksi dipanggil %d kali, ingin 0", f.runTxCalls)
	}
}

func TestUpdateStatusMahasiswaBukanPemilik(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleMahasiswa}
	f.tickets.findByIDFn = func(_ context.Context, _ int) (model.Ticket, error) {
		return model.Ticket{ID: 5, RequesterID: 7, Status: model.TicketStatusResolved}, nil
	}

	resp := f.request(http.MethodPatch, "/tickets/5/status", `{"status":"CLOSED"}`)
	f.expectStatus(resp, http.StatusNotFound)
}

func TestUpdateStatusBukaKembaliMengosongkanResolvedAt(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleMahasiswa}

	resolved := f.now.Add(-time.Hour)
	f.tickets.findByIDFn = func(_ context.Context, _ int) (model.Ticket, error) {
		return model.Ticket{
			ID: 5, RequesterID: 1, Status: model.TicketStatusResolved, ResolvedAt: &resolved,
		}, nil
	}

	var gotResolved *time.Time
	f.tickets.updateStatusFn = func(
		_ context.Context, _ int, _, to model.TicketStatus, resolvedAt *time.Time,
	) (model.Ticket, error) {
		gotResolved = resolvedAt
		return model.Ticket{ID: 5, RequesterID: 1, Status: to}, nil
	}

	resp := f.request(http.MethodPatch, "/tickets/5/status", `{"status":"OPEN"}`)
	f.expectStatus(resp, http.StatusOK)
	if gotResolved != nil {
		t.Fatalf("resolved_at = %v, ingin nil", gotResolved)
	}
}

func TestUpdateStatusTutupMempertahankanResolvedAt(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleMahasiswa}

	resolved := f.now.Add(-time.Hour)
	f.tickets.findByIDFn = func(_ context.Context, _ int) (model.Ticket, error) {
		return model.Ticket{
			ID: 5, RequesterID: 1, Status: model.TicketStatusResolved, ResolvedAt: &resolved,
		}, nil
	}

	var gotResolved *time.Time
	f.tickets.updateStatusFn = func(
		_ context.Context, _ int, _, to model.TicketStatus, resolvedAt *time.Time,
	) (model.Ticket, error) {
		gotResolved = resolvedAt
		return model.Ticket{ID: 5, RequesterID: 1, Status: to, ResolvedAt: resolvedAt}, nil
	}

	resp := f.request(http.MethodPatch, "/tickets/5/status", `{"status":"CLOSED"}`)
	f.expectStatus(resp, http.StatusOK)
	if gotResolved == nil || !gotResolved.Equal(resolved) {
		t.Fatalf("resolved_at = %v, ingin tetap %v", gotResolved, resolved)
	}
}

func TestUpdateStatusKonflikStatus(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 9, Role: model.RoleAgen}
	f.tickets.findByIDFn = func(_ context.Context, _ int) (model.Ticket, error) {
		return model.Ticket{ID: 5, RequesterID: 7, Status: model.TicketStatusAssigned}, nil
	}
	f.tickets.updateStatusFn = func(
		_ context.Context, _ int, _, _ model.TicketStatus, _ *time.Time,
	) (model.Ticket, error) {
		return model.Ticket{}, repository.ErrStateConflict
	}

	resp := f.request(http.MethodPatch, "/tickets/5/status", `{"status":"IN_PROGRESS"}`)
	f.expectStatus(resp, http.StatusUnprocessableEntity)
	body := decodeBody[model.ErrorResponse](t, resp)
	if body.Code != helper.CodeInvalidTransition {
		t.Fatalf("code = %q, ingin %q", body.Code, helper.CodeInvalidTransition)
	}
}

func TestUpdateStatusTiketTidakAda(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 9, Role: model.RoleAgen}

	resp := f.request(http.MethodPatch, "/tickets/5/status", `{"status":"ASSIGNED"}`)
	f.expectStatus(resp, http.StatusNotFound)
}

func TestUpdateStatusValidasi(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 9, Role: model.RoleAgen}

	resp := f.request(http.MethodPatch, "/tickets/5/status", `{"status":"DONE"}`)
	f.expectStatus(resp, http.StatusUnprocessableEntity)
	body := decodeBody[model.ErrorResponse](t, resp)
	if body.Code != helper.CodeValidation {
		t.Fatalf("code = %q, ingin %q", body.Code, helper.CodeValidation)
	}
}

func TestUpdateStatusTanpaAutentikasi(t *testing.T) {
	f := newTicketFixture(t)
	f.authenticated = false

	resp := f.request(http.MethodPatch, "/tickets/5/status", `{"status":"ASSIGNED"}`)
	f.expectStatus(resp, http.StatusUnauthorized)
}

func TestUpdateStatusBodyRusak(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 9, Role: model.RoleAgen}

	resp := f.request(http.MethodPatch, "/tickets/5/status", `{`)
	f.expectStatus(resp, http.StatusBadRequest)
}

func TestUpdateStatusIDTidakValid(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 9, Role: model.RoleAgen}

	resp := f.request(http.MethodPatch, "/tickets/abc/status", `{"status":"ASSIGNED"}`)
	f.expectStatus(resp, http.StatusNotFound)
}

func TestUpdateStatusFindGagal(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 9, Role: model.RoleAgen}
	f.tickets.findByIDFn = func(_ context.Context, _ int) (model.Ticket, error) {
		return model.Ticket{}, errors.New("database mati")
	}

	resp := f.request(http.MethodPatch, "/tickets/5/status", `{"status":"ASSIGNED"}`)
	f.expectStatus(resp, http.StatusInternalServerError)
}

func TestUpdateStatusGagalSimpan(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 9, Role: model.RoleAgen}
	f.tickets.findByIDFn = func(_ context.Context, _ int) (model.Ticket, error) {
		return model.Ticket{ID: 5, Status: model.TicketStatusAssigned}, nil
	}
	f.tickets.updateStatusFn = func(
		_ context.Context, _ int, _, _ model.TicketStatus, _ *time.Time,
	) (model.Ticket, error) {
		return model.Ticket{}, errors.New("koneksi putus")
	}

	resp := f.request(http.MethodPatch, "/tickets/5/status", `{"status":"IN_PROGRESS"}`)
	f.expectStatus(resp, http.StatusInternalServerError)
}

func TestUpdateStatusGagalTulisEvent(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 9, Role: model.RoleAgen}
	f.tickets.findByIDFn = func(_ context.Context, _ int) (model.Ticket, error) {
		return model.Ticket{ID: 5, Status: model.TicketStatusAssigned}, nil
	}
	f.tickets.updateStatusFn = func(
		_ context.Context, id int, _, to model.TicketStatus, _ *time.Time,
	) (model.Ticket, error) {
		return model.Ticket{ID: id, Status: to}, nil
	}
	f.events.err = errors.New("gagal tulis event")

	resp := f.request(http.MethodPatch, "/tickets/5/status", `{"status":"IN_PROGRESS"}`)
	f.expectStatus(resp, http.StatusInternalServerError)
	if len(f.outbox.entries) != 0 {
		t.Fatal("outbox tidak boleh ditulis bila event gagal")
	}
}
