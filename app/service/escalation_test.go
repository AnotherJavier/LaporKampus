package service

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/app/repository"
	"github.com/vyerru/lapor-kampus/helper"
)

// escalationFixture merakit EscalationService di atas repository fake. Waktu
// dipatok supaya perbandingan cooldown deterministik.
type escalationFixture struct {
	base        *ticketFixture
	tickets     *fakeTicketRepo
	escalations *fakeEscalationRepo
	outbox      *fakeOutboxRepo
	recipients  *fakeRecipientRepo
	svc         *EscalationService
	updates     []escalationUpdate
	now         time.Time
}

type escalationUpdate struct {
	ticketID     int
	from, to     model.TicketPriority
	supervisorID *int
}

func newEscalationFixture(t *testing.T) *escalationFixture {
	t.Helper()

	base := newTicketFixture(t)
	f := &escalationFixture{
		base:        base,
		tickets:     base.tickets,
		escalations: base.escalations,
		outbox:      base.outbox,
		recipients:  base.recipients,
		now:         base.now,
	}

	// UpdateOnEscalation meniru UPDATE ... RETURNING PostgreSQL: prioritas
	// berubah, sedangkan assignee hanya diganti supervisor bila pemegang
	// sekarang bukan supervisor (kontrak §2 butir 3).
	f.tickets.escalateFn = func(
		ctx context.Context, ticketID int, from, to model.TicketPriority, supervisorID *int,
	) (model.Ticket, error) {
		existing, err := f.tickets.FindByID(ctx, ticketID)
		if err != nil {
			return model.Ticket{}, err
		}
		f.updates = append(f.updates, escalationUpdate{ticketID, from, to, supervisorID})

		if supervisorID != nil && existing.AssigneeID != nil {
			held, err := f.escalations.IsSupervisor(ctx, *existing.AssigneeID)
			if err != nil {
				return model.Ticket{}, err
			}
			if !held {
				existing.AssigneeID = supervisorID
			}
		}
		existing.Priority = to
		return existing, nil
	}

	f.svc = NewEscalationService(
		func(ctx context.Context, fn func(TicketTxRepos) error) error {
			return fn(TicketTxRepos{
				Tickets:     f.tickets,
				Events:      base.events,
				Outbox:      f.outbox,
				Escalations: f.escalations,
			})
		},
		f.escalations,
		f.recipients,
		slog.New(slog.NewTextHandler(io.Discard, nil)),
	)
	f.svc.now = func() time.Time { return f.now }

	base.app.Post("/tickets/:id/escalate", func(c *fiber.Ctx) error {
		c.Locals(helper.LocalsAuthUser, base.user)
		return f.svc.Escalate(c)
	})
	return f
}

// ticketWith mengatur FindByID agar tiket tertentu dikembalikan.
func (f *escalationFixture) ticketWith(ticket model.Ticket) {
	f.tickets.findByIDFn = func(_ context.Context, id int) (model.Ticket, error) {
		if id != ticket.ID {
			return model.Ticket{}, repository.ErrNotFound
		}
		return ticket, nil
	}
}

func sampleTicket(priority model.TicketPriority, status model.TicketStatus) model.Ticket {
	return model.Ticket{
		ID:          7,
		Code:        "TKT-0007",
		Priority:    priority,
		Status:      status,
		Subject:     "Wi-Fi lantai 3 mati",
		DueAt:       time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
		AssigneeID:  new(3),
		RequesterID: 2,
	}
}

func escalateBody(t *testing.T, reason string, priority *model.TicketPriority) string {
	t.Helper()
	payload := map[string]any{"reason": reason}
	if priority != nil {
		payload["priority"] = *priority
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	return string(raw)
}

const validReason = "Pelanggan menunggu lebih dari satu hari"

func TestEscalateMenaikkanPrioritasSatuTingkat(t *testing.T) {
	f := newEscalationFixture(t)
	f.ticketWith(sampleTicket(model.PriorityNormal, model.TicketStatusAssigned))

	resp := f.base.request(http.MethodPost, "/tickets/7/escalate", escalateBody(t, validReason, nil))
	f.base.expectStatus(resp, 200)

	if len(f.updates) != 1 {
		t.Fatalf("jumlah update = %d, ingin 1", len(f.updates))
	}
	got := f.updates[0]
	if got.from != model.PriorityNormal || got.to != model.PriorityHigh {
		t.Fatalf("prioritas %s→%s, ingin NORMAL→HIGH", got.from, got.to)
	}
	if len(f.escalations.created) != 1 {
		t.Fatalf("jumlah catatan eskalasi = %d, ingin 1", len(f.escalations.created))
	}
	if f.escalations.created[0].EscalatedBy == nil {
		t.Fatal("eskalasi manual harus menyimpan aktor")
	}
	if len(f.outbox.entries) != 1 || f.outbox.entries[0].event != model.EventTicketEscalated {
		t.Fatalf("outbox = %+v, ingin satu event %s", f.outbox.entries, model.EventTicketEscalated)
	}
}

func TestEscalateTidakMelewatiUrgent(t *testing.T) {
	f := newEscalationFixture(t)
	f.ticketWith(sampleTicket(model.PriorityUrgent, model.TicketStatusAssigned))

	resp := f.base.request(http.MethodPost, "/tickets/7/escalate", escalateBody(t, validReason, nil))
	f.base.expectStatus(resp, 200)

	if got := f.updates[0]; got.from != model.PriorityUrgent || got.to != model.PriorityUrgent {
		t.Fatalf("prioritas %s→%s, ingin URGENT tetap", got.from, got.to)
	}
}

func TestEscalatePrioritasRequestTidakBolehMenurunkan(t *testing.T) {
	f := newEscalationFixture(t)
	f.ticketWith(sampleTicket(model.PriorityHigh, model.TicketStatusAssigned))

	low := model.PriorityLow
	resp := f.base.request(http.MethodPost, "/tickets/7/escalate", escalateBody(t, validReason, &low))
	f.base.expectStatus(resp, 200)

	if got := f.updates[0].to; got != model.PriorityHigh {
		t.Fatalf("prioritas tujuan = %s, ingin HIGH (tidak turun)", got)
	}
}

func TestEscalatePrioritasRequestDipakai(t *testing.T) {
	f := newEscalationFixture(t)
	f.ticketWith(sampleTicket(model.PriorityLow, model.TicketStatusOpen))

	urgent := model.PriorityUrgent
	resp := f.base.request(http.MethodPost, "/tickets/7/escalate", escalateBody(t, validReason, &urgent))
	f.base.expectStatus(resp, 200)

	if got := f.updates[0].to; got != model.PriorityUrgent {
		t.Fatalf("prioritas tujuan = %s, ingin URGENT", got)
	}
}

func TestEscalateTiketSelesaiDitolak(t *testing.T) {
	for _, status := range []model.TicketStatus{model.TicketStatusResolved, model.TicketStatusClosed} {
		t.Run(string(status), func(t *testing.T) {
			f := newEscalationFixture(t)
			f.ticketWith(sampleTicket(model.PriorityNormal, status))

			resp := f.base.request(http.MethodPost, "/tickets/7/escalate", escalateBody(t, validReason, nil))
			f.base.expectStatus(resp, 422)

			body := decodeBody[model.ErrorResponse](t, resp)
			if body.Code != helper.CodeInvalidTransition {
				t.Fatalf("kode = %q, ingin %q", body.Code, helper.CodeInvalidTransition)
			}
			if len(f.updates) != 0 {
				t.Fatalf("tiket selesai tidak boleh mengubah baris, dapat %d update", len(f.updates))
			}
		})
	}
}

func TestEscalateCooldownManualSatuJam(t *testing.T) {
	f := newEscalationFixture(t)
	f.ticketWith(sampleTicket(model.PriorityNormal, model.TicketStatusAssigned))
	recent := f.now.Add(-30 * time.Minute)
	f.escalations.lastEscalationFn = func(context.Context, int) (*time.Time, error) {
		return new(recent), nil
	}

	resp := f.base.request(http.MethodPost, "/tickets/7/escalate", escalateBody(t, validReason, nil))
	f.base.expectStatus(resp, 409)

	body := decodeBody[model.ErrorResponse](t, resp)
	if body.Code != helper.CodeEscalationCooldown {
		t.Fatalf("kode = %q, ingin %q", body.Code, helper.CodeEscalationCooldown)
	}
}

func TestEscalateCooldownManualLewatBoleh(t *testing.T) {
	f := newEscalationFixture(t)
	f.ticketWith(sampleTicket(model.PriorityNormal, model.TicketStatusAssigned))
	older := f.now.Add(-61 * time.Minute)
	f.escalations.lastEscalationFn = func(context.Context, int) (*time.Time, error) {
		return new(older), nil
	}

	resp := f.base.request(http.MethodPost, "/tickets/7/escalate", escalateBody(t, validReason, nil))
	f.base.expectStatus(resp, 200)
}

func TestEscalateTanpaSupervisorTetapTercatat(t *testing.T) {
	f := newEscalationFixture(t)
	f.ticketWith(sampleTicket(model.PriorityNormal, model.TicketStatusAssigned))

	resp := f.base.request(http.MethodPost, "/tickets/7/escalate", escalateBody(t, validReason, nil))
	f.base.expectStatus(resp, 200)

	if f.updates[0].supervisorID != nil {
		t.Fatalf("supervisor = %v, ingin nil", f.updates[0].supervisorID)
	}
	if len(f.escalations.created) != 1 {
		t.Fatal("eskalasi tanpa supervisor tetap harus mencatat riwayat")
	}
}

func TestEscalateSupervisorDipakaiSebagaiAssignee(t *testing.T) {
	f := newEscalationFixture(t)
	f.ticketWith(sampleTicket(model.PriorityNormal, model.TicketStatusAssigned))
	f.escalations.supervisorFn = func(context.Context) (int, error) { return 9, nil }

	resp := f.base.request(http.MethodPost, "/tickets/7/escalate", escalateBody(t, validReason, nil))
	f.base.expectStatus(resp, 200)

	if got := f.updates[0].supervisorID; got == nil || *got != 9 {
		t.Fatalf("supervisor = %v, ingin 9", got)
	}
}

func TestEscalateTiketTidakAda(t *testing.T) {
	f := newEscalationFixture(t)

	resp := f.base.request(http.MethodPost, "/tickets/404/escalate", escalateBody(t, validReason, nil))
	f.base.expectStatus(resp, 404)
}

func TestEscalateAlasanTerlaluPendek(t *testing.T) {
	f := newEscalationFixture(t)

	resp := f.base.request(http.MethodPost, "/tickets/7/escalate", escalateBody(t, "pendek", nil))
	f.base.expectStatus(resp, 422)

	body := decodeBody[model.ErrorResponse](t, resp)
	if body.Code != helper.CodeValidation {
		t.Fatalf("kode = %q, ingin %q", body.Code, helper.CodeValidation)
	}
}

func TestHandleScanMengeskalasiTiketLewatSLA(t *testing.T) {
	f := newEscalationFixture(t)
	due := []model.Ticket{
		sampleTicket(model.PriorityLow, model.TicketStatusOpen),
		sampleTicket(model.PriorityNormal, model.TicketStatusAssigned),
	}
	due[1].ID = 8
	f.tickets.findByIDFn = func(_ context.Context, id int) (model.Ticket, error) {
		for _, ticket := range due {
			if ticket.ID == id {
				return ticket, nil
			}
		}
		return model.Ticket{}, repository.ErrNotFound
	}
	f.escalations.findDueFn = func(
		_ context.Context, now, since time.Time, limit int,
	) ([]model.Ticket, error) {
		// Cooldown otomatis 24 jam harus diteruskan ke kueri, bukan hanya
		// diperiksa di service.
		if d := now.Sub(since); d != 24*time.Hour {
			t.Fatalf("jendela cooldown = %v, ingin 24h", d)
		}
		if limit != slaScanBatch {
			t.Fatalf("limit = %d, ingin %d", limit, slaScanBatch)
		}
		return due, nil
	}

	if err := f.svc.HandleScan(context.Background(), nil); err != nil {
		t.Fatalf("HandleScan gagal: %v", err)
	}

	if len(f.escalations.created) != 2 {
		t.Fatalf("catatan eskalasi = %d, ingin 2", len(f.escalations.created))
	}
	for _, escalation := range f.escalations.created {
		if escalation.EscalatedBy != nil {
			t.Fatalf("eskalasi otomatis harus EscalatedBy nil, dapat %v", escalation.EscalatedBy)
		}
	}
}

func TestHandleScanMelewatiTiketYangBerubah(t *testing.T) {
	f := newEscalationFixture(t)
	ticket := sampleTicket(model.PriorityNormal, model.TicketStatusResolved)
	f.ticketWith(ticket)
	f.escalations.findDueFn = func(context.Context, time.Time, time.Time, int) ([]model.Ticket, error) {
		return []model.Ticket{ticket}, nil
	}

	if err := f.svc.HandleScan(context.Background(), nil); err != nil {
		t.Fatalf("tiket yang sudah selesai bukan kegagalan scan: %v", err)
	}
	if len(f.escalations.created) != 0 {
		t.Fatal("tiket RESOLVED tidak boleh dieskalasi")
	}
}

func TestAutomaticReasonMenyebutDueAt(t *testing.T) {
	f := newEscalationFixture(t)
	due := sampleTicket(model.PriorityNormal, model.TicketStatusAssigned)
	f.ticketWith(due)
	f.escalations.findDueFn = func(context.Context, time.Time, time.Time, int) ([]model.Ticket, error) {
		return []model.Ticket{due}, nil
	}

	if err := f.svc.HandleScan(context.Background(), nil); err != nil {
		t.Fatalf("HandleScan gagal: %v", err)
	}
	if len(f.escalations.created) != 1 {
		t.Fatalf("catatan eskalasi = %d, ingin 1", len(f.escalations.created))
	}
	reason := f.escalations.created[0].Reason
	if want := "SLA terlampaui: due_at < 2026-12-01T00:00:00Z"; reason != want {
		t.Fatalf("alasan = %q, ingin %q", reason, want)
	}
}

func TestEscalationPayloadMemuatPrioritas(t *testing.T) {
	f := newEscalationFixture(t)
	f.ticketWith(sampleTicket(model.PriorityNormal, model.TicketStatusAssigned))

	resp := f.base.request(http.MethodPost, "/tickets/7/escalate", escalateBody(t, validReason, nil))
	f.base.expectStatus(resp, 200)

	if len(f.outbox.entries) != 1 {
		t.Fatalf("outbox = %d baris, ingin 1", len(f.outbox.entries))
	}
	var payload model.OutboxPayload
	if err := json.Unmarshal(f.outbox.entries[0].payload, &payload); err != nil {
		t.Fatalf("payload bukan JSON: %v", err)
	}
	if payload.FromPriority != model.PriorityNormal || payload.ToPriority != model.PriorityHigh {
		t.Fatalf("payload prioritas %s→%s, ingin NORMAL→HIGH", payload.FromPriority, payload.ToPriority)
	}
	if payload.TicketID != 7 {
		t.Fatalf("ticket_id = %d, ingin 7", payload.TicketID)
	}
}

func TestEscalationRecipientsTambahkanSupervisorDanAdmin(t *testing.T) {
	f := newEscalationFixture(t)
	f.ticketWith(sampleTicket(model.PriorityNormal, model.TicketStatusAssigned))
	f.recipients.byRole = map[string][]int{
		model.RoleSupervisor: {9, 10},
		model.RoleAdmin:      {11},
	}

	resp := f.base.request(http.MethodPost, "/tickets/7/escalate", escalateBody(t, validReason, nil))
	f.base.expectStatus(resp, 200)

	var payload model.OutboxPayload
	if err := json.Unmarshal(f.outbox.entries[0].payload, &payload); err != nil {
		t.Fatalf("payload bukan JSON: %v", err)
	}
	want := []int{3, 9, 10, 11}
	if len(payload.RecipientIDs) != len(want) {
		t.Fatalf("penerima = %v, ingin %v", payload.RecipientIDs, want)
	}
	for i, id := range want {
		if payload.RecipientIDs[i] != id {
			t.Fatalf("penerima = %v, ingin %v", payload.RecipientIDs, want)
		}
	}
}

// TestEscalationRecipientsSertakanAgenLamaSaatSupervisorMengambilAlih
// menutup kasus nyata yang tidak tercakup fake tanpa supervisor: setelah
// UpdateOnEscalation memindahkan tiket ke supervisor, agen pemegang
// sebelumnya tetap harus menerima notifikasi eskalasi.
func TestEscalationRecipientsSertakanAgenLamaSaatSupervisorMengambilAlih(t *testing.T) {
	f := newEscalationFixture(t)
	f.ticketWith(sampleTicket(model.PriorityNormal, model.TicketStatusAssigned))
	f.escalations.supervisorFn = func(context.Context) (int, error) { return 9, nil }
	f.recipients.byRole = map[string][]int{
		model.RoleSupervisor: {9, 10},
		model.RoleAdmin:      {11},
	}

	resp := f.base.request(http.MethodPost, "/tickets/7/escalate", escalateBody(t, validReason, nil))
	f.base.expectStatus(resp, 200)

	var payload model.OutboxPayload
	if err := json.Unmarshal(f.outbox.entries[0].payload, &payload); err != nil {
		t.Fatalf("payload bukan JSON: %v", err)
	}

	got := append([]int{}, payload.RecipientIDs...)
	sort.Ints(got)
	want := []int{3, 9, 10, 11}
	if len(got) != len(want) {
		t.Fatalf("penerima = %v, ingin %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("penerima = %v, ingin %v", got, want)
		}
	}
}

func TestEscalateMengabaikanAktorSebagaiPenerima(t *testing.T) {
	f := newEscalationFixture(t)
	f.ticketWith(sampleTicket(model.PriorityNormal, model.TicketStatusAssigned))
	f.base.user = model.AuthUser{UserID: 3, Username: "sup", Role: model.RoleSupervisor}

	resp := f.base.request(http.MethodPost, "/tickets/7/escalate", escalateBody(t, validReason, nil))
	f.base.expectStatus(resp, 200)

	var payload model.OutboxPayload
	if err := json.Unmarshal(f.outbox.entries[0].payload, &payload); err != nil {
		t.Fatalf("payload bukan JSON: %v", err)
	}
	for _, id := range payload.RecipientIDs {
		if id == f.base.user.UserID {
			t.Fatalf("aktor %d tidak boleh menerima notifikasi eskalasinya sendiri", id)
		}
	}
}
