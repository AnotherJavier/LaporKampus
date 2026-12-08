package service

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/app/repository"
	"github.com/vyerru/lapor-kampus/config"
	"github.com/vyerru/lapor-kampus/helper"
	"github.com/vyerru/lapor-kampus/route"
)

var _ route.CSATHandler = (*CSATService)(nil)

type fakeCSATRepo struct {
	mu      sync.Mutex
	reviews map[int]model.CSATReview
	err     error
}

func newFakeCSATRepo() *fakeCSATRepo {
	return &fakeCSATRepo{
		reviews: make(map[int]model.CSATReview),
	}
}

func (f *fakeCSATRepo) EnsureIndexes(_ context.Context) error { return nil }

func (f *fakeCSATRepo) Create(_ context.Context, review model.CSATReview) (model.CSATReview, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.err != nil {
		return model.CSATReview{}, f.err
	}
	if _, exists := f.reviews[review.TicketID]; exists {
		return model.CSATReview{}, repository.ErrDuplicate
	}
	review.ID = "675500000000000000000001"
	if review.CreatedAt.IsZero() {
		review.CreatedAt = time.Now().UTC()
	}
	f.reviews[review.TicketID] = review
	return review, nil
}

func (f *fakeCSATRepo) FindByTicketID(_ context.Context, ticketID int) (model.CSATReview, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	rev, ok := f.reviews[ticketID]
	if !ok {
		return model.CSATReview{}, repository.ErrNotFound
	}
	return rev, nil
}

func (f *fakeCSATRepo) Stats(_ context.Context, _, _ time.Time) (model.CSATStats, error) {
	return model.CSATStats{}, nil
}

type csatFixture struct {
	t             *testing.T
	app           *fiber.App
	tickets       *fakeTicketRepo
	csat          *fakeCSATRepo
	user          model.AuthUser
	authenticated bool
	now           time.Time
}

func newCSATFixture(t *testing.T) *csatFixture {
	t.Helper()

	f := &csatFixture{
		t:             t,
		tickets:       &fakeTicketRepo{},
		csat:          newFakeCSATRepo(),
		authenticated: true,
		user:          model.AuthUser{UserID: 10, Username: "mhs.pemilik", Role: model.RoleMahasiswa},
		now:           time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC),
	}

	svc := NewCSATService(f.tickets, f.csat)
	svc.now = func() time.Time { return f.now }

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	app := config.NewApp(logger, route.Dependencies{})

	auth := func(c *fiber.Ctx) error {
		if f.authenticated {
			c.Locals(helper.LocalsAuthUser, f.user)
		}
		return c.Next()
	}

	app.Post("/tickets/:id/csat", auth, middlewareJSONPass, svc.Create)
	f.app = app
	return f
}

func middlewareJSONPass(c *fiber.Ctx) error {
	if c.Get("Content-Type") == "" {
		c.Request().Header.Set("Content-Type", "application/json")
	}
	return c.Next()
}

func (f *csatFixture) post(path, body string) *apiResponse {
	f.t.Helper()

	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	resp, err := f.app.Test(req, -1)
	if err != nil {
		f.t.Fatalf("request gagal: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	payload, err := io.ReadAll(resp.Body)
	if err != nil {
		f.t.Fatalf("membaca body gagal: %v", err)
	}
	return &apiResponse{
		StatusCode: resp.StatusCode,
		Header:     resp.Header,
		Body:       payload,
	}
}

func TestCSATService_SuccessResolvedAndClosed(t *testing.T) {
	for _, status := range []model.TicketStatus{model.TicketStatusResolved, model.TicketStatusClosed} {
		t.Run(string(status), func(t *testing.T) {
			f := newCSATFixture(t)
			f.tickets.findByIDFn = func(_ context.Context, id int) (model.Ticket, error) {
				return model.Ticket{
					ID:          id,
					RequesterID: f.user.UserID,
					Status:      status,
				}, nil
			}

			resp := f.post("/tickets/42/csat", `{"score":5,"comment":"  Respon cepat dan sangat membantu!  "}`)
			if resp.StatusCode != http.StatusCreated {
				t.Fatalf("status = %d, ingin 201, body: %s", resp.StatusCode, resp.Body)
			}
			if loc := resp.Header.Get("Location"); loc != "/api/v1/tickets/42/csat" {
				t.Fatalf("Location = %q, ingin /api/v1/tickets/42/csat", loc)
			}

			body := decodeBody[ticketSuccess[model.CSATReview]](t, resp)
			if !body.Success {
				t.Fatal("success harus true")
			}
			if body.Data.TicketID != 42 || body.Data.Score != 5 {
				t.Fatalf("data review tidak sesuai: %+v", body.Data)
			}
			if body.Data.Comment != "Respon cepat dan sangat membantu!" {
				t.Fatalf("comment belum di-trim: %q", body.Data.Comment)
			}
			if !body.Data.CreatedAt.Equal(f.now) {
				t.Fatalf("created_at = %v, ingin %v", body.Data.CreatedAt, f.now)
			}
		})
	}
}

func TestCSATService_ValidationAndAuth(t *testing.T) {
	longComment := strings.Repeat("a", 1001)

	cases := []struct {
		name       string
		auth       bool
		path       string
		body       string
		wantStatus int
		wantCode   string
	}{
		{
			name:       "belum login -> 401",
			auth:       false,
			path:       "/tickets/1/csat",
			body:       `{"score":5}`,
			wantStatus: http.StatusUnauthorized,
			wantCode:   helper.CodeUnauthorized,
		},
		{
			name:       "id tidak valid -> 404",
			auth:       true,
			path:       "/tickets/bukan-angka/csat",
			body:       `{"score":5}`,
			wantStatus: http.StatusNotFound,
			wantCode:   helper.CodeNotFound,
		},
		{
			name:       "JSON rusak -> 400",
			auth:       true,
			path:       "/tickets/1/csat",
			body:       `{"score":`,
			wantStatus: http.StatusBadRequest,
			wantCode:   helper.CodeBadRequest,
		},
		{
			name:       "score 0 -> 422",
			auth:       true,
			path:       "/tickets/1/csat",
			body:       `{"score":0}`,
			wantStatus: http.StatusUnprocessableEntity,
			wantCode:   helper.CodeValidation,
		},
		{
			name:       "score 6 -> 422",
			auth:       true,
			path:       "/tickets/1/csat",
			body:       `{"score":6}`,
			wantStatus: http.StatusUnprocessableEntity,
			wantCode:   helper.CodeValidation,
		},
		{
			name:       "comment > 1000 -> 422",
			auth:       true,
			path:       "/tickets/1/csat",
			body:       `{"score":4,"comment":"` + longComment + `"}`,
			wantStatus: http.StatusUnprocessableEntity,
			wantCode:   helper.CodeValidation,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newCSATFixture(t)
			f.authenticated = tc.auth

			resp := f.post(tc.path, tc.body)
			if resp.StatusCode != tc.wantStatus {
				t.Fatalf("status = %d, ingin %d, body: %s", resp.StatusCode, tc.wantStatus, resp.Body)
			}
			errBody := decodeBody[model.ErrorResponse](t, resp)
			if errBody.Code != tc.wantCode {
				t.Fatalf("code = %q, ingin %q", errBody.Code, tc.wantCode)
			}
		})
	}
}

func TestCSATService_OwnershipAntiLeakAndStatus(t *testing.T) {
	t.Run("tiket tidak ditemukan -> 404", func(t *testing.T) {
		f := newCSATFixture(t)
		resp := f.post("/tickets/999/csat", `{"score":5}`)
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("status = %d, ingin 404", resp.StatusCode)
		}
	})

	t.Run("mahasiswa bukan pemilik -> 404 anti-leak", func(t *testing.T) {
		f := newCSATFixture(t)
		f.user = model.AuthUser{UserID: 20, Username: "mhs.lain", Role: model.RoleMahasiswa}
		f.tickets.findByIDFn = func(_ context.Context, id int) (model.Ticket, error) {
			return model.Ticket{ID: id, RequesterID: 10, Status: model.TicketStatusResolved}, nil
		}

		resp := f.post("/tickets/15/csat", `{"score":4}`)
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("status = %d, ingin 404 anti-leak, body: %s", resp.StatusCode, resp.Body)
		}
	})

	for _, role := range []string{model.RoleAgen, model.RoleSupervisor, model.RoleAdmin} {
		t.Run("staf bukan pemilik ("+role+") -> 403", func(t *testing.T) {
			f := newCSATFixture(t)
			f.user = model.AuthUser{UserID: 99, Username: "staf", Role: role}
			f.tickets.findByIDFn = func(_ context.Context, id int) (model.Ticket, error) {
				return model.Ticket{ID: id, RequesterID: 10, Status: model.TicketStatusResolved}, nil
			}

			resp := f.post("/tickets/15/csat", `{"score":4}`)
			if resp.StatusCode != http.StatusForbidden {
				t.Fatalf("status = %d, ingin 403, body: %s", resp.StatusCode, resp.Body)
			}
		})
	}

	for _, st := range []model.TicketStatus{
		model.TicketStatusOpen,
		model.TicketStatusAssigned,
		model.TicketStatusInProgress,
		model.TicketStatusWaiting,
	} {
		t.Run("status tidak valid ("+string(st)+") -> 422", func(t *testing.T) {
			f := newCSATFixture(t)
			f.tickets.findByIDFn = func(_ context.Context, id int) (model.Ticket, error) {
				return model.Ticket{ID: id, RequesterID: f.user.UserID, Status: st}, nil
			}

			resp := f.post("/tickets/15/csat", `{"score":5}`)
			if resp.StatusCode != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, ingin 422, body: %s", resp.StatusCode, resp.Body)
			}
		})
	}
}

func TestCSATService_DuplicateAndConcurrent(t *testing.T) {
	f := newCSATFixture(t)
	f.tickets.findByIDFn = func(_ context.Context, id int) (model.Ticket, error) {
		return model.Ticket{ID: id, RequesterID: f.user.UserID, Status: model.TicketStatusResolved}, nil
	}

	var (
		wg            sync.WaitGroup
		start         = make(chan struct{})
		createdCount  atomic.Int32
		conflictCount atomic.Int32
		errCh         = make(chan string, 2)
	)

	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start

			resp := f.post("/tickets/77/csat", `{"score":5,"comment":"mantap"}`)
			switch resp.StatusCode {
			case http.StatusCreated:
				createdCount.Add(1)
			case http.StatusConflict:
				errBody := decodeBody[model.ErrorResponse](t, resp)
				if errBody.Code != codeCSATAlreadySubmitted {
					errCh <- "code 409 bukan CSAT_ALREADY_SUBMITTED: " + errBody.Code
					return
				}
				conflictCount.Add(1)
			default:
				errCh <- "status tak terduga: " + string(resp.Body)
			}
		}()
	}

	close(start)
	wg.Wait()
	close(errCh)

	for msg := range errCh {
		t.Fatal(msg)
	}
	if createdCount.Load() != 1 || conflictCount.Load() != 1 {
		t.Fatalf("hasil paralel: created=%d, conflict=%d; ingin tepat 1 dan 1",
			createdCount.Load(), conflictCount.Load())
	}
}
