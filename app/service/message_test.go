package service

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/app/repository"
	"github.com/vyerru/lapor-kampus/config"
	"github.com/vyerru/lapor-kampus/helper"
	"github.com/vyerru/lapor-kampus/route"
)

const testMessageID = "65a1b2c3d4e5f60718293a4b"

type fakeMessageRepo struct {
	createFn func(context.Context, model.TicketMessage) (model.TicketMessage, error)
	listFn   func(context.Context, model.TicketMessageQuery) ([]model.TicketMessage, bool, error)
}

func (f *fakeMessageRepo) EnsureIndexes(_ context.Context) error { return nil }

func (f *fakeMessageRepo) Create(
	ctx context.Context,
	message model.TicketMessage,
) (model.TicketMessage, error) {
	if f.createFn != nil {
		return f.createFn(ctx, message)
	}
	message.ID = testMessageID
	return message, nil
}

func (f *fakeMessageRepo) List(
	ctx context.Context,
	query model.TicketMessageQuery,
) ([]model.TicketMessage, bool, error) {
	if f.listFn != nil {
		return f.listFn(ctx, query)
	}
	return []model.TicketMessage{}, false, nil
}

type messageFixture struct {
	t          *testing.T
	app        *fiber.App
	tickets    *fakeTicketRepo
	messages   *fakeMessageRepo
	recipients *fakeRecipientRepo
	outbox     *fakeOutboxRepo
	user       model.AuthUser
	now        time.Time
}

func newMessageFixture(t *testing.T) *messageFixture {
	t.Helper()

	f := &messageFixture{
		t:          t,
		tickets:    &fakeTicketRepo{},
		messages:   &fakeMessageRepo{},
		recipients: &fakeRecipientRepo{},
		outbox:     &fakeOutboxRepo{},
		user:       model.AuthUser{UserID: 7, Role: model.RoleMahasiswa},
		now:        time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC),
	}
	f.tickets.findByIDFn = func(_ context.Context, id int) (model.Ticket, error) {
		if id != 5 {
			return model.Ticket{}, repository.ErrNotFound
		}
		assignee := 4
		return model.Ticket{
			ID: 5, RequesterID: 7, AssigneeID: &assignee,
			Status: model.TicketStatusInProgress,
		}, nil
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := NewMessageService(f.tickets, f.messages, f.recipients, f.outbox, logger)
	svc.now = func() time.Time { return f.now }

	app := config.NewApp(logger, route.Dependencies{})
	auth := func(c *fiber.Ctx) error {
		c.Locals(helper.LocalsAuthUser, f.user)
		return c.Next()
	}
	app.Get("/tickets/:id/messages", auth, svc.List)
	app.Post("/tickets/:id/messages", auth, svc.Create)
	f.app = app
	return f
}

func (f *messageFixture) request(t *testing.T, method, path, body string) *apiResponse {
	t.Helper()

	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequestWithContext(context.Background(), method, path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := f.app.Test(req, -1)
	if err != nil {
		t.Fatalf("request gagal: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	payload, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("membaca body gagal: %v", err)
	}
	return &apiResponse{StatusCode: resp.StatusCode, Header: resp.Header, Body: payload}
}

func (f *messageFixture) expectStatus(resp *apiResponse, want int) {
	f.t.Helper()
	if resp.StatusCode != want {
		f.t.Fatalf("status = %d, ingin %d, body: %s", resp.StatusCode, want, resp.Body)
	}
}

func TestListMessagesMemakaiCursor(t *testing.T) {
	f := newMessageFixture(t)
	created := time.Date(2026, 12, 8, 9, 30, 0, 0, time.UTC)
	var captured model.TicketMessageQuery
	f.messages.listFn = func(_ context.Context, query model.TicketMessageQuery) ([]model.TicketMessage, bool, error) {
		captured = query
		return []model.TicketMessage{{
			ID: testMessageID, TicketID: 5, AuthorID: 7, Body: "Halo",
			Attachments: []model.Attachment{}, CreatedAt: created,
		}}, true, nil
	}

	resp := f.request(t, http.MethodGet, "/tickets/5/messages?limit=1", "")
	f.expectStatus(resp, http.StatusOK)

	body := decodeBody[struct {
		Data []model.TicketMessage `json:"data"`
		Meta model.CursorMeta      `json:"meta"`
	}](t, resp)
	if captured.TicketID != 5 || captured.Limit != 1 {
		t.Fatalf("query = %+v, ingin ticket 5 limit 1", captured)
	}
	if len(body.Data) != 1 || body.Data[0].ID != testMessageID {
		t.Fatalf("data pesan tidak sesuai: %+v", body.Data)
	}
	if !body.Meta.HasMore || body.Meta.NextCursor == "" {
		t.Fatalf("meta = %+v, ingin has_more + next_cursor", body.Meta)
	}
	decoded, err := helper.DecodeMessageCursor(body.Meta.NextCursor)
	if err != nil {
		t.Fatalf("next_cursor tidak dapat didekode: %v", err)
	}
	if decoded.ID != testMessageID || !decoded.CreatedAt.Equal(created) {
		t.Fatalf("cursor = %+v, ingin (%s, %s)", decoded, created, testMessageID)
	}
}

func TestListMessagesMenolakBukanPeserta(t *testing.T) {
	for _, user := range []model.AuthUser{
		{UserID: 99, Role: model.RoleMahasiswa},
		{UserID: 3, Role: model.RoleAgen},
		{UserID: 2, Role: model.RoleSupervisor},
		{UserID: 1, Role: model.RoleAdmin},
	} {
		f := newMessageFixture(t)
		f.user = user
		called := false
		f.messages.listFn = func(_ context.Context, _ model.TicketMessageQuery) ([]model.TicketMessage, bool, error) {
			called = true
			return nil, false, nil
		}

		resp := f.request(t, http.MethodGet, "/tickets/5/messages", "")
		f.expectStatus(resp, http.StatusNotFound)
		if called {
			t.Fatalf("role %s tidak boleh membaca pesan", user.Role)
		}
	}
}

func TestListMessagesQueryTidakValid(t *testing.T) {
	cases := []string{
		"/tickets/5/messages?limit=0",
		"/tickets/5/messages?limit=101",
		"/tickets/5/messages?limit=abc",
		"/tickets/5/messages?cursor=bukan-cursor",
	}
	for _, path := range cases {
		f := newMessageFixture(t)
		resp := f.request(t, http.MethodGet, path, "")
		f.expectStatus(resp, http.StatusBadRequest)
	}
}

func TestCreateMessagePemilik(t *testing.T) {
	f := newMessageFixture(t)
	var stored model.TicketMessage
	f.messages.createFn = func(_ context.Context, message model.TicketMessage) (model.TicketMessage, error) {
		stored = message
		message.ID = testMessageID
		return message, nil
	}

	resp := f.request(t, http.MethodPost, "/tickets/5/messages",
		`{"body":"  tolong dicek  ","attachments":[{"filename":"  bukti.png  ","url":" https://example.invalid/bukti.png ","mime_type":" image/png ","size":123}]}`)
	f.expectStatus(resp, http.StatusCreated)

	body := decodeBody[ticketSuccess[model.TicketMessage]](t, resp)
	if body.Data.ID != testMessageID || body.Data.AuthorID != 7 || body.Data.TicketID != 5 {
		t.Fatalf("field server tidak sesuai: %+v", body.Data)
	}
	if !body.Data.CreatedAt.Equal(f.now) {
		t.Fatalf("created_at = %v, ingin %v", body.Data.CreatedAt, f.now)
	}
	if stored.Body != "tolong dicek" || stored.AuthorID != 7 || stored.TicketID != 5 {
		t.Fatalf("pesan tersimpan tidak sesuai: %+v", stored)
	}
	if len(stored.Attachments) != 1 {
		t.Fatalf("jumlah attachment = %d, ingin 1", len(stored.Attachments))
	}
	attachment := stored.Attachments[0]
	if attachment.Filename != "bukti.png" || attachment.URL != "https://example.invalid/bukti.png" ||
		attachment.MIMEType != "image/png" || attachment.Size != 123 {
		t.Fatalf("attachment tidak di-trim/valid: %+v", attachment)
	}
}

func TestCreateMessageAssigneeBoleh(t *testing.T) {
	f := newMessageFixture(t)
	f.user = model.AuthUser{UserID: 4, Role: model.RoleAgen}
	f.messages.createFn = func(_ context.Context, message model.TicketMessage) (model.TicketMessage, error) {
		message.ID = testMessageID
		return message, nil
	}

	resp := f.request(t, http.MethodPost, "/tickets/5/messages", `{"body":"sedang dicek"}`)
	f.expectStatus(resp, http.StatusCreated)
}

func TestCreateMessageValidasiDanAkses(t *testing.T) {
	cases := []struct {
		name   string
		user   model.AuthUser
		ticket string
		body   string
		want   int
	}{
		{
			name: "body kosong", user: model.AuthUser{UserID: 7, Role: model.RoleMahasiswa},
			ticket: "5", body: `{"body":"   "}`, want: http.StatusUnprocessableEntity,
		},
		{
			name: "attachment lebih dari 10", user: model.AuthUser{UserID: 7, Role: model.RoleMahasiswa},
			ticket: "5",
			body: `{"body":"halo","attachments":[
				{"filename":"a","url":"https://a.invalid/1"},{"filename":"b","url":"https://a.invalid/2"},
				{"filename":"c","url":"https://a.invalid/3"},{"filename":"d","url":"https://a.invalid/4"},
				{"filename":"e","url":"https://a.invalid/5"},{"filename":"f","url":"https://a.invalid/6"},
				{"filename":"g","url":"https://a.invalid/7"},{"filename":"h","url":"https://a.invalid/8"},
				{"filename":"i","url":"https://a.invalid/9"},{"filename":"j","url":"https://a.invalid/10"},
				{"filename":"k","url":"https://a.invalid/11"}]}`,
			want: http.StatusUnprocessableEntity,
		},
		{
			name: "url attachment tidak valid", user: model.AuthUser{UserID: 7, Role: model.RoleMahasiswa},
			ticket: "5", body: `{"body":"halo","attachments":[{"filename":"a","url":"bukan-url"}]}`,
			want: http.StatusUnprocessableEntity,
		},
		{
			name: "bukan peserta", user: model.AuthUser{UserID: 99, Role: model.RoleMahasiswa},
			ticket: "5", body: `{"body":"halo"}`, want: http.StatusNotFound,
		},
		{
			name: "tiket tidak ada", user: model.AuthUser{UserID: 7, Role: model.RoleMahasiswa},
			ticket: "6", body: `{"body":"halo"}`, want: http.StatusNotFound,
		},
		{
			name: "body JSON rusak", user: model.AuthUser{UserID: 7, Role: model.RoleMahasiswa},
			ticket: "5", body: `{"body":`, want: http.StatusBadRequest,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newMessageFixture(t)
			f.user = tc.user
			called := false
			f.messages.createFn = func(_ context.Context, message model.TicketMessage) (model.TicketMessage, error) {
				called = true
				message.ID = testMessageID
				return message, nil
			}
			resp := f.request(t, http.MethodPost, "/tickets/"+tc.ticket+"/messages", tc.body)
			f.expectStatus(resp, tc.want)
			if tc.want != http.StatusCreated && called {
				t.Fatal("repository tidak boleh dipanggil saat request ditolak")
			}
		})
	}
}
