package service

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/config"
	"github.com/vyerru/lapor-kampus/helper"
	"github.com/vyerru/lapor-kampus/route"
)

// fakeNotificationRepo mencatat query dan perilaku yang diminta kasus uji.
type fakeNotificationRepo struct {
	listFn        func(context.Context, model.NotificationQuery) ([]model.Notification, bool, error)
	markReadFn    func(context.Context, int, int64, time.Time) (bool, error)
	markAllReadFn func(context.Context, int, time.Time) (int64, error)
	unreadCountFn func(context.Context, int) (int, error)

	lastListQuery model.NotificationQuery
	lastMarkRead  struct {
		userID int
		id     int64
		at     time.Time
	}
	lastMarkAllUser int
	lastUnreadUser  int
}

func (f *fakeNotificationRepo) Claim(context.Context, model.Notification) (bool, error) {
	return true, nil
}

func (f *fakeNotificationRepo) List(
	ctx context.Context, query model.NotificationQuery,
) ([]model.Notification, bool, error) {
	f.lastListQuery = query
	if f.listFn != nil {
		return f.listFn(ctx, query)
	}
	return nil, false, nil
}

func (f *fakeNotificationRepo) MarkRead(
	ctx context.Context, userID int, id int64, readAt time.Time,
) (bool, error) {
	f.lastMarkRead = struct {
		userID int
		id     int64
		at     time.Time
	}{userID, id, readAt}
	if f.markReadFn != nil {
		return f.markReadFn(ctx, userID, id, readAt)
	}
	return true, nil
}

func (f *fakeNotificationRepo) MarkAllRead(
	ctx context.Context, userID int, readAt time.Time,
) (int64, error) {
	f.lastMarkAllUser = userID
	if f.markAllReadFn != nil {
		return f.markAllReadFn(ctx, userID, readAt)
	}
	return 0, nil
}

func (f *fakeNotificationRepo) UnreadCount(ctx context.Context, userID int) (int, error) {
	f.lastUnreadUser = userID
	if f.unreadCountFn != nil {
		return f.unreadCountFn(ctx, userID)
	}
	return 0, nil
}

type notificationFixture struct {
	t             *testing.T
	app           *fiber.App
	repo          *fakeNotificationRepo
	user          model.AuthUser
	authenticated bool
	now           time.Time
}

func newNotificationFixture(t *testing.T) *notificationFixture {
	t.Helper()

	f := &notificationFixture{
		t:             t,
		repo:          &fakeNotificationRepo{},
		user:          model.AuthUser{UserID: 7, Username: "budi", Role: model.RoleMahasiswa},
		authenticated: true,
		now:           time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC),
	}

	svc := NewNotificationService(f.repo)
	svc.now = func() time.Time { return f.now }

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	app := config.NewApp(logger, runDependencies(t))

	auth := func(c *fiber.Ctx) error {
		if f.authenticated {
			c.Locals(helper.LocalsAuthUser, f.user)
		}
		return c.Next()
	}

	app.Get("/notifications", auth, svc.List)
	app.Get("/notifications/unread-count", auth, svc.UnreadCount)
	app.Post("/notifications/read-all", auth, svc.MarkAllRead)
	app.Post("/notifications/:id/read", auth, svc.MarkRead)

	f.app = app
	return f
}

func (f *notificationFixture) do(method, path string) *apiResponse {
	f.t.Helper()

	req := httptest.NewRequestWithContext(context.Background(), method, path, nil)
	resp, err := f.app.Test(req, -1)
	if err != nil {
		f.t.Fatalf("request gagal: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		f.t.Fatalf("membaca body gagal: %v", err)
	}
	return &apiResponse{StatusCode: resp.StatusCode, Header: resp.Header, Body: body}
}

func (f *notificationFixture) expectStatus(resp *apiResponse, want int) {
	f.t.Helper()
	if resp.StatusCode != want {
		f.t.Fatalf("status = %d, ingin %d, body: %s", resp.StatusCode, want, resp.Body)
	}
}

type notificationListBody struct {
	Success bool                 `json:"success"`
	Data    []model.Notification `json:"data"`
	Meta    model.CursorMeta     `json:"meta"`
}

func TestNotificationListMemakaiPaginasiDanUserToken(t *testing.T) {
	f := newNotificationFixture(t)
	first := time.Date(2026, 12, 8, 9, 30, 0, 0, time.UTC)
	f.repo.listFn = func(_ context.Context, query model.NotificationQuery) ([]model.Notification, bool, error) {
		return []model.Notification{
			{ID: 100, UserID: 7, Type: model.EventTicketCreated, Title: "a", CreatedAt: first},
			{ID: 99, UserID: 7, Type: model.EventTicketCreated, Title: "b", CreatedAt: first.Add(-time.Minute)},
		}, true, nil
	}

	resp := f.do(http.MethodGet, "/notifications?limit=2&unread=true")
	f.expectStatus(resp, http.StatusOK)

	body := decodeBody[notificationListBody](f.t, resp)
	if len(body.Data) != 2 || !body.Meta.HasMore {
		t.Fatalf("respons tidak sesuai: %+v", body)
	}

	query := f.repo.lastListQuery
	if query.UserID != 7 {
		t.Fatalf("user_id = %d, ingin 7 (dari token)", query.UserID)
	}
	if query.Limit != 2 || !query.UnreadOnly || query.After != nil {
		t.Fatalf("query = %+v", query)
	}

	wantCursor := helper.EncodeNotificationCursor(body.Data[1].CreatedAt, body.Data[1].ID)
	if body.Meta.NextCursor != wantCursor {
		t.Fatalf("next_cursor = %q, ingin %q", body.Meta.NextCursor, wantCursor)
	}
}

func TestNotificationListCursorDiteruskan(t *testing.T) {
	f := newNotificationFixture(t)
	at := time.Date(2026, 12, 7, 8, 0, 0, 0, time.UTC)
	raw := helper.EncodeNotificationCursor(at, 42)

	resp := f.do(http.MethodGet, "/notifications?cursor="+raw)
	f.expectStatus(resp, http.StatusOK)

	after := f.repo.lastListQuery.After
	if after == nil || after.ID != 42 || !after.CreatedAt.Equal(at) {
		t.Fatalf("cursor tidak diteruskan: %+v", after)
	}
}

func TestNotificationListMenolakParameterTidakValid(t *testing.T) {
	cases := []string{
		"/notifications?limit=0",
		"/notifications?limit=101",
		"/notifications?limit=abc",
		"/notifications?unread=mungkin",
		"/notifications?cursor=bukan-cursor",
	}

	for _, path := range cases {
		t.Run(path, func(t *testing.T) {
			f := newNotificationFixture(t)
			resp := f.do(http.MethodGet, path)
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("status = %d, ingin 400, body: %s", resp.StatusCode, resp.Body)
			}
		})
	}
}

func TestNotificationListTanpaAutentikasi(t *testing.T) {
	f := newNotificationFixture(t)
	f.authenticated = false

	resp := f.do(http.MethodGet, "/notifications")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, ingin 401", resp.StatusCode)
	}
}

func TestNotificationUnreadCount(t *testing.T) {
	f := newNotificationFixture(t)
	f.repo.unreadCountFn = func(_ context.Context, userID int) (int, error) {
		if userID != 7 {
			t.Fatalf("user_id = %d, ingin 7", userID)
		}
		return 3, nil
	}

	resp := f.do(http.MethodGet, "/notifications/unread-count")
	f.expectStatus(resp, http.StatusOK)

	body := decodeBody[ticketSuccess[struct {
		Count int `json:"count"`
	}]](f.t, resp)
	if body.Data.Count != 3 {
		t.Fatalf("count = %d, ingin 3", body.Data.Count)
	}
}

func TestNotificationMarkReadIdempoten(t *testing.T) {
	f := newNotificationFixture(t)

	resp := f.do(http.MethodPost, "/notifications/15/read")
	f.expectStatus(resp, http.StatusOK)

	got := f.repo.lastMarkRead
	if got.userID != 7 || got.id != 15 || !got.at.Equal(f.now) {
		t.Fatalf("panggilan MarkRead tidak sesuai: %+v", got)
	}
}

func TestNotificationMarkReadMilikUserLain404(t *testing.T) {
	f := newNotificationFixture(t)
	f.repo.markReadFn = func(context.Context, int, int64, time.Time) (bool, error) {
		return false, nil
	}

	resp := f.do(http.MethodPost, "/notifications/15/read")
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, ingin 404, body: %s", resp.StatusCode, resp.Body)
	}
}

func TestNotificationMarkReadIDTidakValid404(t *testing.T) {
	f := newNotificationFixture(t)

	for _, path := range []string{"/notifications/abc/read", "/notifications/0/read"} {
		resp := f.do(http.MethodPost, path)
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("%s: status = %d, ingin 404", path, resp.StatusCode)
		}
	}
}

func TestNotificationMarkAllRead(t *testing.T) {
	f := newNotificationFixture(t)
	f.repo.markAllReadFn = func(_ context.Context, userID int, readAt time.Time) (int64, error) {
		if userID != 7 || !readAt.Equal(f.now) {
			t.Fatalf("argumen tidak sesuai: user=%d at=%v", userID, readAt)
		}
		return 4, nil
	}

	resp := f.do(http.MethodPost, "/notifications/read-all")
	f.expectStatus(resp, http.StatusOK)

	body := decodeBody[ticketSuccess[struct {
		Updated int64 `json:"updated"`
	}]](f.t, resp)
	if body.Data.Updated != 4 {
		t.Fatalf("updated = %d, ingin 4", body.Data.Updated)
	}
}

// runDependencies memberi app kosong yang tidak memasang route bawaan, supaya
// endpoint di test ini hanya yang didaftarkan fixture.
func runDependencies(t *testing.T) route.Dependencies {
	t.Helper()
	return route.Dependencies{}
}
