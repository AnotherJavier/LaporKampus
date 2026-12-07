package service

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/app/repository"
	"github.com/vyerru/lapor-kampus/helper"
)

func TestAssignBerhasil(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 9, Role: model.RoleAgen}
	f.tickets.findByIDFn = func(_ context.Context, _ int) (model.Ticket, error) {
		return model.Ticket{ID: 5, RequesterID: 7, Status: model.TicketStatusOpen}, nil
	}

	var gotMaxActive int
	f.tickets.assignFn = func(
		_ context.Context, ticketID, assigneeID, maxActive int,
	) (model.Ticket, error) {
		gotMaxActive = maxActive
		return model.Ticket{
			ID: ticketID, RequesterID: 7, AssigneeID: &assigneeID,
			Status: model.TicketStatusAssigned,
		}, nil
	}

	resp := f.request(http.MethodPost, "/tickets/5/assign", `{"assignee_id":4}`)
	f.expectStatus(resp, http.StatusOK)
	body := decodeBody[ticketSuccess[model.Ticket]](t, resp)
	if body.Data.Status != model.TicketStatusAssigned {
		t.Fatalf("status = %s, ingin ASSIGNED", body.Data.Status)
	}
	if gotMaxActive != 10 {
		t.Fatalf("maxActive = %d, ingin 10", gotMaxActive)
	}

	if len(f.events.events) != 1 {
		t.Fatalf("jumlah event = %d, ingin 1", len(f.events.events))
	}
	event := f.events.events[0]
	if event.ActorID != 9 || event.ToStatus != model.TicketStatusAssigned {
		t.Fatalf("event tidak sesuai: %+v", event)
	}
	if event.FromStatus == nil || *event.FromStatus != model.TicketStatusOpen {
		t.Fatalf("from_status = %v", event.FromStatus)
	}
	if len(f.outbox.entries) != 1 || f.outbox.entries[0].event != "ticket.assigned" {
		t.Fatalf("outbox tidak sesuai: %+v", f.outbox.entries)
	}
}

func TestAssignKuotaPenuh(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 9, Role: model.RoleAgen}
	f.tickets.findByIDFn = func(_ context.Context, _ int) (model.Ticket, error) {
		return model.Ticket{ID: 5, RequesterID: 7, Status: model.TicketStatusOpen}, nil
	}
	f.tickets.assignFn = func(_ context.Context, _, _, _ int) (model.Ticket, error) {
		return model.Ticket{}, repository.ErrAgentCapacity
	}

	resp := f.request(http.MethodPost, "/tickets/5/assign", `{"assignee_id":4}`)
	f.expectStatus(resp, http.StatusConflict)
	body := decodeBody[model.ErrorResponse](t, resp)
	if body.Code != helper.CodeAgentCapacity {
		t.Fatalf("code = %q, ingin %q", body.Code, helper.CodeAgentCapacity)
	}
}

func TestAssignTiketBukanOpen(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 9, Role: model.RoleAgen}
	f.tickets.findByIDFn = func(_ context.Context, _ int) (model.Ticket, error) {
		return model.Ticket{ID: 5, RequesterID: 7, Status: model.TicketStatusAssigned}, nil
	}

	resp := f.request(http.MethodPost, "/tickets/5/assign", `{"assignee_id":4}`)
	f.expectStatus(resp, http.StatusUnprocessableEntity)
	body := decodeBody[model.ErrorResponse](t, resp)
	if body.Code != helper.CodeInvalidTransition {
		t.Fatalf("code = %q, ingin %q", body.Code, helper.CodeInvalidTransition)
	}
	if f.runTxCalls != 0 {
		t.Fatalf("transaksi dipanggil %d kali, ingin 0", f.runTxCalls)
	}
}

func TestAssignKonflikStatus(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 9, Role: model.RoleAgen}
	f.tickets.findByIDFn = func(_ context.Context, _ int) (model.Ticket, error) {
		return model.Ticket{ID: 5, RequesterID: 7, Status: model.TicketStatusOpen}, nil
	}
	f.tickets.assignFn = func(_ context.Context, _, _, _ int) (model.Ticket, error) {
		return model.Ticket{}, repository.ErrStateConflict
	}

	resp := f.request(http.MethodPost, "/tickets/5/assign", `{"assignee_id":4}`)
	f.expectStatus(resp, http.StatusUnprocessableEntity)
}

func TestAssignAgenTidakAda(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 9, Role: model.RoleAgen}
	f.tickets.findByIDFn = func(_ context.Context, _ int) (model.Ticket, error) {
		return model.Ticket{ID: 5, RequesterID: 7, Status: model.TicketStatusOpen}, nil
	}
	f.tickets.assignFn = func(_ context.Context, _, _, _ int) (model.Ticket, error) {
		return model.Ticket{}, repository.ErrNotFound
	}

	resp := f.request(http.MethodPost, "/tickets/5/assign", `{"assignee_id":4}`)
	f.expectStatus(resp, http.StatusNotFound)
}

func TestAssignValidasi(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 9, Role: model.RoleAgen}

	resp := f.request(http.MethodPost, "/tickets/5/assign", `{}`)
	f.expectStatus(resp, http.StatusUnprocessableEntity)
	body := decodeBody[model.ErrorResponse](t, resp)
	if body.Code != helper.CodeValidation {
		t.Fatalf("code = %q, ingin %q", body.Code, helper.CodeValidation)
	}
}

func TestAssignTiketTidakAda(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 9, Role: model.RoleAgen}

	resp := f.request(http.MethodPost, "/tickets/5/assign", `{"assignee_id":4}`)
	f.expectStatus(resp, http.StatusNotFound)
}

func TestAssignTanpaAutentikasi(t *testing.T) {
	f := newTicketFixture(t)
	f.authenticated = false

	resp := f.request(http.MethodPost, "/tickets/5/assign", `{"assignee_id":4}`)
	f.expectStatus(resp, http.StatusUnauthorized)
}

func TestAssignBodyRusak(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 9, Role: model.RoleAgen}

	resp := f.request(http.MethodPost, "/tickets/5/assign", `{`)
	f.expectStatus(resp, http.StatusBadRequest)
}

func TestAssignIDTidakValid(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 9, Role: model.RoleAgen}

	resp := f.request(http.MethodPost, "/tickets/abc/assign", `{"assignee_id":4}`)
	f.expectStatus(resp, http.StatusNotFound)
}

func TestAssignFindGagal(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 9, Role: model.RoleAgen}
	f.tickets.findByIDFn = func(_ context.Context, _ int) (model.Ticket, error) {
		return model.Ticket{}, errors.New("database mati")
	}

	resp := f.request(http.MethodPost, "/tickets/5/assign", `{"assignee_id":4}`)
	f.expectStatus(resp, http.StatusInternalServerError)
}

func TestAssignGagalSimpan(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 9, Role: model.RoleAgen}
	f.tickets.findByIDFn = func(_ context.Context, _ int) (model.Ticket, error) {
		return model.Ticket{ID: 5, Status: model.TicketStatusOpen}, nil
	}
	f.tickets.assignFn = func(_ context.Context, _, _, _ int) (model.Ticket, error) {
		return model.Ticket{}, errors.New("koneksi putus")
	}

	resp := f.request(http.MethodPost, "/tickets/5/assign", `{"assignee_id":4}`)
	f.expectStatus(resp, http.StatusInternalServerError)
}

func TestAssignGagalTulisEvent(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 9, Role: model.RoleAgen}
	f.tickets.findByIDFn = func(_ context.Context, _ int) (model.Ticket, error) {
		return model.Ticket{ID: 5, Status: model.TicketStatusOpen}, nil
	}
	f.tickets.assignFn = func(_ context.Context, ticketID, assigneeID, _ int) (model.Ticket, error) {
		return model.Ticket{
			ID: ticketID, AssigneeID: &assigneeID, Status: model.TicketStatusAssigned,
		}, nil
	}
	f.events.err = errors.New("gagal tulis event")

	resp := f.request(http.MethodPost, "/tickets/5/assign", `{"assignee_id":4}`)
	f.expectStatus(resp, http.StatusInternalServerError)
	if len(f.outbox.entries) != 0 {
		t.Fatal("outbox tidak boleh ditulis bila event gagal")
	}
}
