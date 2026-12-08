package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/helper"
)

type ticketListBody struct {
	Success bool             `json:"success"`
	Data    []model.Ticket   `json:"data"`
	Meta    model.CursorMeta `json:"meta"`
}

func TestCreateTicketBerhasil(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 3, Role: model.RoleMahasiswa}
	f.categories.findByIDFn = func(_ context.Context, id int) (model.Category, error) {
		if id != 2 {
			t.Fatalf("FindByID kategori = %d, ingin 2", id)
		}
		return model.Category{ID: 2, Name: "Akademik", SLAHours: 24, IsActive: true}, nil
	}

	var stored model.Ticket
	f.tickets.createFn = func(_ context.Context, ticket model.Ticket) (model.Ticket, error) {
		stored = ticket
		ticket.ID = 11
		ticket.Code = "TKT-00000011"
		return ticket, nil
	}

	resp := f.request(http.MethodPost, "/tickets",
		`{"category_id":2,"subject":"KRS tidak muncul","description":"KRS semester ini kosong di portal"}`)
	f.expectStatus(resp, http.StatusCreated)
	if got := resp.Header.Get("Location"); got != "/api/v1/tickets/11" {
		t.Fatalf("Location = %q", got)
	}
	body := decodeBody[ticketSuccess[model.Ticket]](t, resp)
	if body.Data.Code != "TKT-00000011" {
		t.Fatalf("code = %q", body.Data.Code)
	}

	if stored.RequesterID != 3 || stored.CategoryID != 2 {
		t.Fatalf("tiket tidak sesuai pemohon/kategori: %+v", stored)
	}
	if stored.Status != model.TicketStatusOpen {
		t.Fatalf("status awal = %s, ingin OPEN", stored.Status)
	}
	if stored.Priority != model.PriorityNormal {
		t.Fatalf("priority = %s, ingin NORMAL", stored.Priority)
	}
	wantDue := f.now.Add(24 * time.Hour)
	if !stored.DueAt.Equal(wantDue) {
		t.Fatalf("due_at = %v, ingin %v", stored.DueAt, wantDue)
	}

	if len(f.events.events) != 1 {
		t.Fatalf("jumlah event = %d, ingin 1", len(f.events.events))
	}
	event := f.events.events[0]
	if event.FromStatus != nil || event.ToStatus != model.TicketStatusOpen || event.ActorID != 3 {
		t.Fatalf("event create tidak sesuai: %+v", event)
	}
	if len(f.outbox.entries) != 1 || f.outbox.entries[0].event != "ticket.created" {
		t.Fatalf("outbox tidak sesuai: %+v", f.outbox.entries)
	}
	payload := decodeOutboxPayload(t, f.outbox.entries[0].payload)
	if payload.TicketCode != "TKT-00000011" {
		t.Fatalf("ticket_code = %q", payload.TicketCode)
	}
	if payload.ActorID != 3 {
		t.Fatalf("actor_id = %d, ingin 3", payload.ActorID)
	}
	if payload.Event != model.EventTicketCreated || payload.Status != model.TicketStatusOpen {
		t.Fatalf("event/status payload tidak sesuai: %+v", payload)
	}
	if !payload.OccurredAt.Equal(f.now) {
		t.Fatalf("occurred_at = %v, ingin %v", payload.OccurredAt, f.now)
	}
}

// decodeOutboxPayload membaca payload outbox dengan tipe yang sama seperti
// consumer, sehingga kesalahan nama kunci langsung menggagalkan test.
func decodeOutboxPayload(t *testing.T, raw []byte) model.OutboxPayload {
	t.Helper()
	var payload model.OutboxPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("payload outbox bukan JSON kontrak: %v", err)
	}
	return payload
}

func TestCreateTicketPenerimaSupervisorDanAdmin(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 3, Role: model.RoleMahasiswa}
	f.recipients.roles = []int{3, 7, 9, 7}
	f.categories.findByIDFn = func(_ context.Context, _ int) (model.Category, error) {
		return model.Category{ID: 2, SLAHours: 4, IsActive: true}, nil
	}

	resp := f.request(http.MethodPost, "/tickets",
		`{"category_id":2,"subject":"Server lambat","description":"Portal lambat sejak pagi"}`)
	f.expectStatus(resp, http.StatusCreated)

	payload := decodeOutboxPayload(t, f.outbox.entries[0].payload)
	// Aktor (3) dibuang, duplikat (7) disatukan, urutan asli dipertahankan.
	if len(payload.RecipientIDs) != 2 || payload.RecipientIDs[0] != 7 || payload.RecipientIDs[1] != 9 {
		t.Fatalf("recipient_ids = %v, ingin [7 9]", payload.RecipientIDs)
	}
}

func TestCreateTicketPrioritasEksplisit(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 3, Role: model.RoleMahasiswa}
	f.categories.findByIDFn = func(_ context.Context, _ int) (model.Category, error) {
		return model.Category{ID: 2, SLAHours: 4, IsActive: true}, nil
	}
	var stored model.Ticket
	f.tickets.createFn = func(_ context.Context, ticket model.Ticket) (model.Ticket, error) {
		stored = ticket
		ticket.ID = 1
		return ticket, nil
	}

	resp := f.request(http.MethodPost, "/tickets",
		`{"category_id":2,"subject":"Server lambat","description":"Portal lambat sejak pagi","priority":"URGENT"}`)
	f.expectStatus(resp, http.StatusCreated)
	if stored.Priority != model.PriorityUrgent {
		t.Fatalf("priority = %s, ingin URGENT", stored.Priority)
	}
	if !stored.DueAt.Equal(f.now.Add(4 * time.Hour)) {
		t.Fatalf("due_at = %v", stored.DueAt)
	}
}

func TestCreateTicketKategoriTidakAda(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 3, Role: model.RoleMahasiswa}

	resp := f.request(http.MethodPost, "/tickets",
		`{"category_id":99,"subject":"KRS tidak muncul","description":"KRS semester ini kosong"}`)
	f.expectStatus(resp, http.StatusUnprocessableEntity)
	body := decodeBody[model.ErrorResponse](t, resp)
	if body.Code != helper.CodeValidation {
		t.Fatalf("code = %q, ingin %q", body.Code, helper.CodeValidation)
	}
	if body.Fields["category_id"] == "" {
		t.Fatal("field category_id harus dijelaskan")
	}
	if f.runTxCalls != 0 {
		t.Fatalf("transaksi dipanggil %d kali, ingin 0", f.runTxCalls)
	}
}

func TestCreateTicketKategoriNonaktif(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 3, Role: model.RoleMahasiswa}
	f.categories.findByIDFn = func(_ context.Context, _ int) (model.Category, error) {
		return model.Category{ID: 2, SLAHours: 24, IsActive: false}, nil
	}

	resp := f.request(http.MethodPost, "/tickets",
		`{"category_id":2,"subject":"KRS tidak muncul","description":"KRS semester ini kosong"}`)
	f.expectStatus(resp, http.StatusUnprocessableEntity)
}

func TestCreateTicketValidasi(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 3, Role: model.RoleMahasiswa}

	resp := f.request(http.MethodPost, "/tickets", `{"category_id":0}`)
	f.expectStatus(resp, http.StatusUnprocessableEntity)
	body := decodeBody[model.ErrorResponse](t, resp)
	if body.Code != helper.CodeValidation {
		t.Fatalf("code = %q, ingin %q", body.Code, helper.CodeValidation)
	}
}

func TestCreateTicketBodyRusak(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 3, Role: model.RoleMahasiswa}

	resp := f.request(http.MethodPost, "/tickets", `{`)
	f.expectStatus(resp, http.StatusBadRequest)
}

func TestCreateTicketTanpaAutentikasi(t *testing.T) {
	f := newTicketFixture(t)
	f.authenticated = false

	resp := f.request(http.MethodPost, "/tickets", `{}`)
	f.expectStatus(resp, http.StatusUnauthorized)
}

func TestCreateTicketGagalSimpan(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 3, Role: model.RoleMahasiswa}
	f.categories.findByIDFn = func(_ context.Context, _ int) (model.Category, error) {
		return model.Category{ID: 2, SLAHours: 24, IsActive: true}, nil
	}
	f.tickets.createFn = func(_ context.Context, _ model.Ticket) (model.Ticket, error) {
		return model.Ticket{}, errors.New("koneksi putus")
	}

	resp := f.request(http.MethodPost, "/tickets",
		`{"category_id":2,"subject":"KRS tidak muncul","description":"KRS semester ini kosong"}`)
	f.expectStatus(resp, http.StatusInternalServerError)
}

func TestCreateTicketGagalTulisEvent(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 3, Role: model.RoleMahasiswa}
	f.categories.findByIDFn = func(_ context.Context, _ int) (model.Category, error) {
		return model.Category{ID: 2, SLAHours: 24, IsActive: true}, nil
	}
	f.tickets.createFn = func(_ context.Context, ticket model.Ticket) (model.Ticket, error) {
		ticket.ID = 1
		return ticket, nil
	}
	f.events.err = errors.New("gagal tulis event")

	resp := f.request(http.MethodPost, "/tickets",
		`{"category_id":2,"subject":"KRS tidak muncul","description":"KRS semester ini kosong"}`)
	f.expectStatus(resp, http.StatusInternalServerError)
	if len(f.outbox.entries) != 0 {
		t.Fatal("outbox tidak boleh ditulis bila event gagal")
	}
}

func TestListMahasiswaSelaluDibatasi(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleMahasiswa}

	created := f.now.Add(-time.Hour)
	var captured model.TicketFilter
	f.tickets.listFn = func(_ context.Context, filter model.TicketFilter) ([]model.Ticket, bool, error) {
		captured = filter
		return []model.Ticket{
			{ID: 9, RequesterID: 1, CreatedAt: created},
			{ID: 8, RequesterID: 1, CreatedAt: created.Add(-time.Minute)},
		}, true, nil
	}

	cursor := helper.EncodeCursor(created.Add(time.Hour), 30)
	resp := f.request(http.MethodGet,
		"/tickets?status=open&category_id=2&assignee_id=4&requester_id=99&limit=5&cursor="+cursor, "")
	f.expectStatus(resp, http.StatusOK)

	if captured.RequesterID == nil || *captured.RequesterID != 1 {
		t.Fatalf("requester filter = %v, ingin 1 (milik sendiri)", captured.RequesterID)
	}
	if captured.Status == nil || *captured.Status != model.TicketStatusOpen {
		t.Fatalf("status filter = %v", captured.Status)
	}
	if captured.CategoryID == nil || *captured.CategoryID != 2 {
		t.Fatalf("category filter = %v", captured.CategoryID)
	}
	if captured.AssigneeID == nil || *captured.AssigneeID != 4 {
		t.Fatalf("assignee filter = %v", captured.AssigneeID)
	}
	if captured.Limit != 5 || captured.After == nil {
		t.Fatalf("limit/cursor tidak terbaca: %+v", captured)
	}

	body := decodeBody[ticketListBody](t, resp)
	if !body.Meta.HasMore || body.Meta.Limit != 5 {
		t.Fatalf("meta = %+v", body.Meta)
	}
	if body.Meta.NextCursor == "" {
		t.Fatal("next_cursor harus terisi saat has_more")
	}
	next, err := helper.DecodeCursor(body.Meta.NextCursor)
	if err != nil {
		t.Fatalf("next_cursor tidak dapat didekode: %v", err)
	}
	if next.ID != 8 || !next.CreatedAt.Equal(created.Add(-time.Minute)) {
		t.Fatalf("next cursor = %+v", next)
	}
}

func TestListAgenBolehFilterRequester(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 5, Role: model.RoleAgen}

	var captured model.TicketFilter
	f.tickets.listFn = func(_ context.Context, filter model.TicketFilter) ([]model.Ticket, bool, error) {
		captured = filter
		return nil, false, nil
	}

	resp := f.request(http.MethodGet, "/tickets?requester_id=7&priority=high", "")
	f.expectStatus(resp, http.StatusOK)
	if captured.RequesterID == nil || *captured.RequesterID != 7 {
		t.Fatalf("requester filter = %v", captured.RequesterID)
	}
	if captured.Priority == nil || *captured.Priority != model.PriorityHigh {
		t.Fatalf("priority filter = %v", captured.Priority)
	}
}

func TestListCursorTidakValid(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleMahasiswa}

	resp := f.request(http.MethodGet, "/tickets?cursor=bukan-cursor", "")
	f.expectStatus(resp, http.StatusBadRequest)
}

func TestListStatusTidakValid(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleMahasiswa}

	resp := f.request(http.MethodGet, "/tickets?status=DONE", "")
	f.expectStatus(resp, http.StatusBadRequest)
}

func TestListLimitDiklamp(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 5, Role: model.RoleAgen}

	var captured model.TicketFilter
	f.tickets.listFn = func(_ context.Context, filter model.TicketFilter) ([]model.Ticket, bool, error) {
		captured = filter
		return nil, false, nil
	}

	resp := f.request(http.MethodGet, "/tickets?limit=500", "")
	f.expectStatus(resp, http.StatusOK)
	if captured.Limit != maxTicketLimit {
		t.Fatalf("limit = %d, ingin %d", captured.Limit, maxTicketLimit)
	}

	resp = f.request(http.MethodGet, "/tickets?limit=-1", "")
	f.expectStatus(resp, http.StatusOK)
	if captured.Limit != defaultTicketLimit {
		t.Fatalf("limit = %d, ingin %d", captured.Limit, defaultTicketLimit)
	}
}

func TestListTanpaAutentikasi(t *testing.T) {
	f := newTicketFixture(t)
	f.authenticated = false

	resp := f.request(http.MethodGet, "/tickets", "")
	f.expectStatus(resp, http.StatusUnauthorized)
}

func TestListGagalBaca(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 5, Role: model.RoleAgen}
	f.tickets.listFn = func(_ context.Context, _ model.TicketFilter) ([]model.Ticket, bool, error) {
		return nil, false, errors.New("database mati")
	}

	resp := f.request(http.MethodGet, "/tickets", "")
	f.expectStatus(resp, http.StatusInternalServerError)
}

func TestDetailPemilik(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleMahasiswa}
	f.tickets.findByIDFn = func(_ context.Context, id int) (model.Ticket, error) {
		return model.Ticket{ID: id, RequesterID: 1, Subject: "KRS"}, nil
	}

	resp := f.request(http.MethodGet, "/tickets/5", "")
	f.expectStatus(resp, http.StatusOK)
	body := decodeBody[ticketSuccess[model.Ticket]](t, resp)
	if body.Data.ID != 5 {
		t.Fatalf("id = %d", body.Data.ID)
	}
}

func TestDetailMahasiswaBukanPemilik(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleMahasiswa}
	f.tickets.findByIDFn = func(_ context.Context, id int) (model.Ticket, error) {
		return model.Ticket{ID: id, RequesterID: 2}, nil
	}

	resp := f.request(http.MethodGet, "/tickets/5", "")
	f.expectStatus(resp, http.StatusNotFound)
}

func TestDetailAgenBolehLihatSemua(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 9, Role: model.RoleAgen}
	f.tickets.findByIDFn = func(_ context.Context, id int) (model.Ticket, error) {
		return model.Ticket{ID: id, RequesterID: 2}, nil
	}

	resp := f.request(http.MethodGet, "/tickets/5", "")
	f.expectStatus(resp, http.StatusOK)
}

func TestDetailTidakAda(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 9, Role: model.RoleAgen}

	resp := f.request(http.MethodGet, "/tickets/5", "")
	f.expectStatus(resp, http.StatusNotFound)
}

func TestDetailIDTidakValid(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 9, Role: model.RoleAgen}

	resp := f.request(http.MethodGet, "/tickets/abc", "")
	f.expectStatus(resp, http.StatusNotFound)
}

func TestDetailTanpaAutentikasi(t *testing.T) {
	f := newTicketFixture(t)
	f.authenticated = false

	resp := f.request(http.MethodGet, "/tickets/5", "")
	f.expectStatus(resp, http.StatusUnauthorized)
}

func TestDetailGagalBaca(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 9, Role: model.RoleAgen}
	f.tickets.findByIDFn = func(_ context.Context, _ int) (model.Ticket, error) {
		return model.Ticket{}, errors.New("database mati")
	}

	resp := f.request(http.MethodGet, "/tickets/5", "")
	f.expectStatus(resp, http.StatusInternalServerError)
}

func TestCreateTicketKategoriGagalBaca(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 3, Role: model.RoleMahasiswa}
	f.categories.findByIDFn = func(_ context.Context, _ int) (model.Category, error) {
		return model.Category{}, errors.New("database mati")
	}

	resp := f.request(http.MethodPost, "/tickets",
		`{"category_id":2,"subject":"KRS tidak muncul","description":"KRS semester ini kosong"}`)
	f.expectStatus(resp, http.StatusInternalServerError)
}

func TestCreateTicketGagalTulisOutbox(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 3, Role: model.RoleMahasiswa}
	f.categories.findByIDFn = func(_ context.Context, _ int) (model.Category, error) {
		return model.Category{ID: 2, SLAHours: 24, IsActive: true}, nil
	}
	f.tickets.createFn = func(_ context.Context, ticket model.Ticket) (model.Ticket, error) {
		ticket.ID = 1
		return ticket, nil
	}
	f.outbox.err = errors.New("gagal tulis outbox")

	resp := f.request(http.MethodPost, "/tickets",
		`{"category_id":2,"subject":"KRS tidak muncul","description":"KRS semester ini kosong"}`)
	f.expectStatus(resp, http.StatusInternalServerError)
}

func TestListPriorityTidakValid(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleMahasiswa}

	resp := f.request(http.MethodGet, "/tickets?priority=EXSTREAM", "")
	f.expectStatus(resp, http.StatusBadRequest)
}

func TestListFilterIDTidakValid(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleMahasiswa}

	resp := f.request(http.MethodGet, "/tickets?category_id=abc", "")
	f.expectStatus(resp, http.StatusBadRequest)
}

func TestListFilterIDNegatif(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleMahasiswa}

	resp := f.request(http.MethodGet, "/tickets?assignee_id=0", "")
	f.expectStatus(resp, http.StatusBadRequest)
}
