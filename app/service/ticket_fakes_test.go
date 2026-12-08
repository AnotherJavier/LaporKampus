package service

import (
	"context"
	"encoding/json"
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

// fakeTicketRepo adalah repository tiket yang perilakunya diatur per kasus uji.
type fakeTicketRepo struct {
	createFn          func(context.Context, model.Ticket) (model.Ticket, error)
	findByIDFn        func(context.Context, int) (model.Ticket, error)
	findByForUpdateFn func(context.Context, int) (model.Ticket, error)
	listFn            func(context.Context, model.TicketFilter) ([]model.Ticket, bool, error)
	assignFn          func(context.Context, int, int, int) (model.Ticket, error)
	updateStatusFn    func(context.Context, int, model.TicketStatus, model.TicketStatus, *time.Time) (model.Ticket, error)
	escalateFn        func(context.Context, int, model.TicketPriority, model.TicketPriority, *int) (model.Ticket, error)
}

func (f *fakeTicketRepo) Create(ctx context.Context, ticket model.Ticket) (model.Ticket, error) {
	if f.createFn != nil {
		return f.createFn(ctx, ticket)
	}
	return ticket, nil
}

func (f *fakeTicketRepo) FindByID(ctx context.Context, id int) (model.Ticket, error) {
	if f.findByIDFn != nil {
		return f.findByIDFn(ctx, id)
	}
	return model.Ticket{}, repository.ErrNotFound
}

func (f *fakeTicketRepo) FindByForUpdate(ctx context.Context, id int) (model.Ticket, error) {
	if f.findByForUpdateFn != nil {
		return f.findByForUpdateFn(ctx, id)
	}
	if f.findByIDFn != nil {
		return f.findByIDFn(ctx, id)
	}
	return model.Ticket{}, repository.ErrNotFound
}

func (f *fakeTicketRepo) List(ctx context.Context, filter model.TicketFilter) ([]model.Ticket, bool, error) {
	if f.listFn != nil {
		return f.listFn(ctx, filter)
	}
	return nil, false, nil
}

func (f *fakeTicketRepo) AssignWithQuota(ctx context.Context, ticketID, assigneeID, maxActive int) (model.Ticket, error) {
	if f.assignFn != nil {
		return f.assignFn(ctx, ticketID, assigneeID, maxActive)
	}
	return model.Ticket{}, repository.ErrNotFound
}

func (f *fakeTicketRepo) UpdateStatus(
	ctx context.Context, ticketID int, from, to model.TicketStatus, resolvedAt *time.Time,
) (model.Ticket, error) {
	if f.updateStatusFn != nil {
		return f.updateStatusFn(ctx, ticketID, from, to, resolvedAt)
	}
	return model.Ticket{}, repository.ErrNotFound
}

func (f *fakeTicketRepo) UpdateOnEscalation(
	ctx context.Context, ticketID int, from, to model.TicketPriority, supervisorID *int,
) (model.Ticket, error) {
	if f.escalateFn != nil {
		return f.escalateFn(ctx, ticketID, from, to, supervisorID)
	}
	return model.Ticket{}, repository.ErrNotFound
}

// fakeCategoryRepo adalah repository kategori yang perilakunya diatur per kasus.
type fakeCategoryRepo struct {
	createFn    func(context.Context, model.Category) (model.Category, error)
	findByIDFn  func(context.Context, int) (model.Category, error)
	updateFn    func(context.Context, model.Category) (model.Category, error)
	setActiveFn func(context.Context, int, bool) (model.Category, error)
	listFn      func(context.Context, model.CursorQuery) ([]model.Category, bool, error)
}

func (f *fakeCategoryRepo) Create(ctx context.Context, category model.Category) (model.Category, error) {
	if f.createFn != nil {
		return f.createFn(ctx, category)
	}
	return category, nil
}

func (f *fakeCategoryRepo) FindByID(ctx context.Context, id int) (model.Category, error) {
	if f.findByIDFn != nil {
		return f.findByIDFn(ctx, id)
	}
	return model.Category{}, repository.ErrNotFound
}

func (f *fakeCategoryRepo) Update(ctx context.Context, category model.Category) (model.Category, error) {
	if f.updateFn != nil {
		return f.updateFn(ctx, category)
	}
	return category, nil
}

func (f *fakeCategoryRepo) SetActive(ctx context.Context, id int, isActive bool) (model.Category, error) {
	if f.setActiveFn != nil {
		return f.setActiveFn(ctx, id, isActive)
	}
	return model.Category{}, repository.ErrNotFound
}

func (f *fakeCategoryRepo) List(ctx context.Context, query model.CursorQuery) ([]model.Category, bool, error) {
	if f.listFn != nil {
		return f.listFn(ctx, query)
	}
	return nil, false, nil
}

// fakeEventRepo mencatat event audit yang ditulis service.
type fakeEventRepo struct {
	events []model.TicketEvent
	err    error
}

func (f *fakeEventRepo) Create(_ context.Context, event model.TicketEvent) error {
	if f.err != nil {
		return f.err
	}
	f.events = append(f.events, event)
	return nil
}

// fakeRecipientRepo menyediakan penerima notifikasi untuk producer. Bawaannya
// mengembalikan id yang diminta, meniru semua user sedang aktif.
type fakeRecipientRepo struct {
	roles  []int
	byRole map[string][]int
	active []int
	err    error
}

func (f *fakeRecipientRepo) ActiveByRoles(_ context.Context, roles ...string) ([]int, error) {
	if f.err != nil {
		return nil, f.err
	}
	if f.byRole != nil {
		var ids []int
		for _, role := range roles {
			ids = append(ids, f.byRole[role]...)
		}
		return ids, nil
	}
	if f.roles == nil {
		return []int{}, nil
	}
	return f.roles, nil
}

func (f *fakeRecipientRepo) ActiveByIDs(_ context.Context, ids []int) ([]int, error) {
	if f.err != nil {
		return nil, f.err
	}
	if f.active != nil {
		return f.active, nil
	}
	return ids, nil
}

// fakeEscalationRepo mengatur perilaku repository eskalasi per kasus uji.
// Bawaannya tidak ada eskalasi sebelumnya dan tidak ada supervisor, sehingga
// eskalasi tetap tercatat tanpa penggantian assignee.
type fakeEscalationRepo struct {
	createFn         func(context.Context, model.TicketEscalation) (model.TicketEscalation, error)
	findDueFn        func(context.Context, time.Time, time.Time, int) ([]model.Ticket, error)
	lastEscalationFn func(context.Context, int) (*time.Time, error)
	supervisorFn     func(context.Context) (int, error)
	isSupervisorFn   func(context.Context, int) (bool, error)
	created          []model.TicketEscalation
}

func (f *fakeEscalationRepo) Create(
	ctx context.Context, escalation model.TicketEscalation,
) (model.TicketEscalation, error) {
	if f.createFn != nil {
		return f.createFn(ctx, escalation)
	}
	f.created = append(f.created, escalation)
	return escalation, nil
}

func (f *fakeEscalationRepo) FindDue(
	ctx context.Context, now, since time.Time, limit int,
) ([]model.Ticket, error) {
	if f.findDueFn != nil {
		return f.findDueFn(ctx, now, since, limit)
	}
	return nil, nil
}

func (f *fakeEscalationRepo) LastEscalationAt(
	ctx context.Context, ticketID int,
) (*time.Time, error) {
	if f.lastEscalationFn != nil {
		return f.lastEscalationFn(ctx, ticketID)
	}
	return nil, nil
}

func (f *fakeEscalationRepo) FindLeastLoadedSupervisor(ctx context.Context) (int, error) {
	if f.supervisorFn != nil {
		return f.supervisorFn(ctx)
	}
	return 0, repository.ErrNotFound
}

func (f *fakeEscalationRepo) IsSupervisor(ctx context.Context, userID int) (bool, error) {
	if f.isSupervisorFn != nil {
		return f.isSupervisorFn(ctx, userID)
	}
	return false, nil
}

type outboxEntry struct {
	ticketID int
	event    string
	payload  []byte
}

// fakeOutboxRepo mencatat pesan outbox yang ditulis service.
type fakeOutboxRepo struct {
	entries []outboxEntry
	err     error
}

func (f *fakeOutboxRepo) Create(_ context.Context, ticketID int, event string, payload []byte) error {
	if f.err != nil {
		return f.err
	}
	f.entries = append(f.entries, outboxEntry{ticketID: ticketID, event: event, payload: payload})
	return nil
}

// ticketFixture merakit service dengan repository fake dan aplikasi Fiber
// minimal, sehingga handler dapat diuji tanpa database.
type ticketFixture struct {
	t             *testing.T
	app           *fiber.App
	tickets       *fakeTicketRepo
	categories    *fakeCategoryRepo
	events        *fakeEventRepo
	outbox        *fakeOutboxRepo
	recipients    *fakeRecipientRepo
	escalations   *fakeEscalationRepo
	user          model.AuthUser
	authenticated bool
	now           time.Time
	txErr         error
	runTxCalls    int
}

func newTicketFixture(t *testing.T) *ticketFixture {
	t.Helper()

	f := &ticketFixture{
		t:             t,
		tickets:       &fakeTicketRepo{},
		categories:    &fakeCategoryRepo{},
		events:        &fakeEventRepo{},
		outbox:        &fakeOutboxRepo{},
		recipients:    &fakeRecipientRepo{},
		escalations:   &fakeEscalationRepo{},
		authenticated: true,
		user:          model.AuthUser{UserID: 1, Username: "uji", Role: model.RoleMahasiswa},
		now:           time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC),
	}

	runTx := func(_ context.Context, fn func(TicketTxRepos) error) error {
		f.runTxCalls++
		if f.txErr != nil {
			return f.txErr
		}
		return fn(TicketTxRepos{
			Tickets: f.tickets, Events: f.events, Outbox: f.outbox,
			Escalations: f.escalations,
		})
	}

	ticketSvc := NewTicketService(runTx, f.categories, f.tickets, f.recipients, 10)
	ticketSvc.now = func() time.Time { return f.now }
	categorySvc := NewCategoryService(f.categories)

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	app := config.NewApp(logger, route.Dependencies{})

	auth := func(c *fiber.Ctx) error {
		if f.authenticated {
			c.Locals(helper.LocalsAuthUser, f.user)
		}
		return c.Next()
	}

	app.Post("/tickets", auth, ticketSvc.Create)
	app.Get("/tickets", auth, ticketSvc.List)
	app.Get("/tickets/:id", auth, ticketSvc.Detail)
	app.Post("/tickets/:id/assign", auth, ticketSvc.Assign)
	app.Patch("/tickets/:id/status", auth, ticketSvc.UpdateStatus)

	app.Get("/categories", auth, categorySvc.List)
	app.Post("/categories", auth, categorySvc.Create)
	app.Put("/categories/:id", auth, categorySvc.Update)
	app.Patch("/categories/:id", auth, categorySvc.Patch)
	app.Delete("/categories/:id", auth, categorySvc.Delete)

	f.app = app
	return f
}

// apiResponse adalah respons Fiber yang sudah dibaca penuh, sehingga test
// tidak perlu mengurus penutupan body HTTP dan bebas dari temuan bodyclose.
type apiResponse struct {
	StatusCode int
	Header     http.Header
	Body       []byte
}

func (f *ticketFixture) request(method, path, body string) *apiResponse {
	f.t.Helper()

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

func decodeBody[T any](t *testing.T, resp *apiResponse) T {
	t.Helper()

	var body T
	if err := json.Unmarshal(resp.Body, &body); err != nil {
		t.Fatalf("body bukan JSON: %v", err)
	}
	return body
}

type ticketSuccess[T any] struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    T      `json:"data"`
}

func (f *ticketFixture) expectStatus(resp *apiResponse, want int) {
	f.t.Helper()
	if resp.StatusCode != want {
		f.t.Fatalf("status = %d, ingin %d, body: %s", resp.StatusCode, want, resp.Body)
	}
}

func isStatus(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}
