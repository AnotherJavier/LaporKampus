package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/app/repository"
	"github.com/vyerru/lapor-kampus/config"
	"github.com/vyerru/lapor-kampus/helper"
	"github.com/vyerru/lapor-kampus/route"
)

type fakeDashboardRepo struct {
	summaryFn func(ctx context.Context, filter model.DashboardFilter, now time.Time) (model.DashboardSummary, error)
	agentsFn  func(ctx context.Context, filter model.DashboardFilter) ([]model.AgentPerformance, error)
}

func (f *fakeDashboardRepo) Summary(
	ctx context.Context, filter model.DashboardFilter, now time.Time,
) (model.DashboardSummary, error) {
	if f.summaryFn != nil {
		return f.summaryFn(ctx, filter, now)
	}
	return model.DashboardSummary{}, nil
}

func (f *fakeDashboardRepo) Agents(
	ctx context.Context, filter model.DashboardFilter,
) ([]model.AgentPerformance, error) {
	if f.agentsFn != nil {
		return f.agentsFn(ctx, filter)
	}
	return nil, nil
}

type fakeDashboardCSAT struct {
	statsFn func(ctx context.Context, from, to time.Time) (model.CSATStats, error)
}

func (f *fakeDashboardCSAT) EnsureIndexes(context.Context) error { return nil }

func (f *fakeDashboardCSAT) Create(context.Context, model.CSATReview) (model.CSATReview, error) {
	return model.CSATReview{}, nil
}

func (f *fakeDashboardCSAT) FindByTicketID(context.Context, int) (model.CSATReview, error) {
	return model.CSATReview{}, repository.ErrNotFound
}

func (f *fakeDashboardCSAT) Stats(ctx context.Context, from, to time.Time) (model.CSATStats, error) {
	if f.statsFn != nil {
		return f.statsFn(ctx, from, to)
	}
	return model.CSATStats{}, nil
}

type dashboardFixture struct {
	t         *testing.T
	app       *fiber.App
	dashboard *fakeDashboardRepo
	csat      *fakeDashboardCSAT
	now       time.Time
}

func newDashboardFixture(t *testing.T, tz string) *dashboardFixture {
	t.Helper()

	loc, err := LoadDashboardTimezone(tz)
	if err != nil {
		t.Fatalf("LoadDashboardTimezone(%q) gagal: %v", tz, err)
	}

	f := &dashboardFixture{
		t:         t,
		dashboard: &fakeDashboardRepo{},
		csat:      &fakeDashboardCSAT{},
		// 2026-12-08 07:30:00 UTC = 2026-12-08 14:30:00 Asia/Jakarta (WIB)
		now: time.Date(2026, 12, 8, 7, 30, 0, 0, time.UTC),
	}

	svc := NewDashboardService(f.dashboard, f.csat, loc)
	svc.now = func() time.Time { return f.now }

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	app := config.NewApp(logger, route.Dependencies{})
	app.Get("/dashboard/summary", svc.Summary)
	app.Get("/dashboard/agents", svc.Agents)
	f.app = app

	return f
}

func (f *dashboardFixture) get(path string) *apiResponse {
	f.t.Helper()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, nil)
	resp, err := f.app.Test(req, -1)
	if err != nil {
		f.t.Fatalf("GET %s gagal: %v", path, err)
	}
	defer func() { _ = resp.Body.Close() }()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		f.t.Fatalf("membaca body GET %s gagal: %v", path, err)
	}
	return &apiResponse{
		StatusCode: resp.StatusCode,
		Header:     resp.Header,
		Body:       raw,
	}
}

func TestLoadDashboardTimezone(t *testing.T) {
	locDefault, err := LoadDashboardTimezone("")
	if err != nil || locDefault.String() != DefaultDashboardTimezone {
		t.Fatalf("default tz = (%v, %v), ingin %s", locDefault, err, DefaultDashboardTimezone)
	}

	locMakassar, err := LoadDashboardTimezone("Asia/Makassar")
	if err != nil || locMakassar.String() != "Asia/Makassar" {
		t.Fatalf("Asia/Makassar = (%v, %v), gagal", locMakassar, err)
	}

	if _, err := LoadDashboardTimezone("Invalid/Timezone_Name"); err == nil {
		t.Fatal("zona waktu tidak valid harus mengembalikan error saat startup")
	}
}

func TestDashboardSummary_DefaultRangeTimezoneAndMergeCSAT(t *testing.T) {
	f := newDashboardFixture(t, "Asia/Jakarta")

	// 2026-12-08 14:30 WIB -> 30 hari terakhir = [2026-11-09 00:00 WIB, 2026-12-08 23:59:59.999999 WIB]
	wantFrom := time.Date(2026, 11, 8, 17, 0, 0, 0, time.UTC)
	wantTo := time.Date(2026, 12, 8, 16, 59, 59, int(999999*time.Microsecond), time.UTC)
	wantCSATTo := time.Date(2026, 12, 8, 17, 0, 0, 0, time.UTC)

	var gotFilter model.DashboardFilter
	var gotNow time.Time
	var gotCSATFrom, gotCSATTo time.Time

	f.dashboard.summaryFn = func(_ context.Context, filter model.DashboardFilter, now time.Time) (model.DashboardSummary, error) {
		gotFilter = filter
		gotNow = now
		return model.DashboardSummary{
			Tickets: model.TicketStatusCounts{
				Total: 15, Open: 2, Assigned: 3, InProgress: 2, WaitingUser: 1, Resolved: 5, Closed: 2, Overdue: 1,
			},
			SLA: model.SLAStats{
				Resolved: 7, OnTime: 6, Breached: 1, CompliancePct: 85.71,
			},
		}, nil
	}
	f.csat.statsFn = func(_ context.Context, from, to time.Time) (model.CSATStats, error) {
		gotCSATFrom = from
		gotCSATTo = to
		return model.CSATStats{Reviews: 4, Average: 4.75}, nil
	}

	resp := f.get("/dashboard/summary")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, ingin 200, body: %s", resp.StatusCode, resp.Body)
	}

	if !gotNow.Equal(f.now) {
		t.Fatalf("now = %v, ingin %v", gotNow, f.now)
	}
	if !gotFilter.From.Equal(wantFrom) || !gotFilter.To.Equal(wantTo) {
		t.Fatalf("filter range = [%v, %v], ingin [%v, %v]", gotFilter.From, gotFilter.To, wantFrom, wantTo)
	}
	if !gotCSATFrom.Equal(wantFrom) || !gotCSATTo.Equal(wantCSATTo) {
		t.Fatalf("csat range = [%v, %v), ingin [%v, %v)", gotCSATFrom, gotCSATTo, wantFrom, wantCSATTo)
	}

	var parsed struct {
		Success bool                   `json:"success"`
		Data    model.DashboardSummary `json:"data"`
	}
	if err := json.Unmarshal(resp.Body, &parsed); err != nil {
		t.Fatalf("decode gagal: %v", err)
	}
	if !parsed.Success {
		t.Fatal("success harus true")
	}
	if parsed.Data.Range.Timezone != "Asia/Jakarta" {
		t.Fatalf("timezone = %q, ingin Asia/Jakarta", parsed.Data.Range.Timezone)
	}
	if parsed.Data.CSAT.Reviews != 4 || parsed.Data.CSAT.Average != 4.75 {
		t.Fatalf("csat merge = %+v, ingin {4, 4.75}", parsed.Data.CSAT)
	}
	if parsed.Data.SLA.CompliancePct != 85.71 || parsed.Data.Tickets.Overdue != 1 {
		t.Fatalf("summary = %+v, tidak sesuai", parsed.Data)
	}
}

func TestDashboardSummary_DateParsingTimezoneAndFilters(t *testing.T) {
	f := newDashboardFixture(t, "Asia/Makassar") // UTC+8

	// 2026-12-01 00:00:00 +08:00 -> 2026-11-30 16:00:00 UTC
	wantFrom := time.Date(2026, 11, 30, 16, 0, 0, 0, time.UTC)
	// 2026-12-05 23:59:59.999999 +08:00 -> 2026-12-05 15:59:59.999999 UTC
	wantTo := time.Date(2026, 12, 5, 15, 59, 59, int(999999*time.Microsecond), time.UTC)
	// Batas atas eksklusif CSAT: 2026-12-06 00:00:00 +08:00 -> 2026-12-05 16:00:00 UTC
	wantCSATTo := time.Date(2026, 12, 5, 16, 0, 0, 0, time.UTC)

	var gotFilter model.DashboardFilter
	var gotCSATTo time.Time
	f.dashboard.summaryFn = func(_ context.Context, filter model.DashboardFilter, _ time.Time) (model.DashboardSummary, error) {
		gotFilter = filter
		return model.DashboardSummary{}, nil
	}
	f.csat.statsFn = func(_ context.Context, _, to time.Time) (model.CSATStats, error) {
		gotCSATTo = to
		return model.CSATStats{}, nil
	}

	resp := f.get("/dashboard/summary?from=2026-12-01&to=2026-12-05&priority=urgent&category_id=7")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, ingin 200, body: %s", resp.StatusCode, resp.Body)
	}
	if !gotFilter.From.Equal(wantFrom) || !gotFilter.To.Equal(wantTo) {
		t.Fatalf("range = [%v, %v], ingin [%v, %v]", gotFilter.From, gotFilter.To, wantFrom, wantTo)
	}
	if !gotCSATTo.Equal(wantCSATTo) {
		t.Fatalf("csatTo = %v, ingin %v", gotCSATTo, wantCSATTo)
	}
	if gotFilter.Priority == nil || *gotFilter.Priority != model.PriorityUrgent {
		t.Fatalf("priority = %v, ingin URGENT", gotFilter.Priority)
	}
	if gotFilter.CategoryID == nil || *gotFilter.CategoryID != 7 {
		t.Fatalf("category_id = %v, ingin 7", gotFilter.CategoryID)
	}
}

func TestDashboardSummary_RFC3339ExactInstant(t *testing.T) {
	f := newDashboardFixture(t, "Asia/Jakarta")

	fromStr := "2026-12-01T08:15:30Z"
	wantFrom := time.Date(2026, 12, 1, 8, 15, 30, 0, time.UTC)
	wantTo := time.Date(2026, 12, 2, 3, 45, 0, 0, time.UTC)

	var gotFilter model.DashboardFilter
	f.dashboard.summaryFn = func(_ context.Context, filter model.DashboardFilter, _ time.Time) (model.DashboardSummary, error) {
		gotFilter = filter
		return model.DashboardSummary{}, nil
	}

	resp := f.get("/dashboard/summary?from=" + fromStr + "&to=2026-12-02T10:45:00%2B07:00")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, ingin 200, body: %s", resp.StatusCode, resp.Body)
	}
	if !gotFilter.From.Equal(wantFrom) || !gotFilter.To.Equal(wantTo) {
		t.Fatalf("RFC3339 range = [%v, %v], ingin [%v, %v]", gotFilter.From, gotFilter.To, wantFrom, wantTo)
	}
}

func TestDashboard_RangeAndFilterValidation(t *testing.T) {
	f := newDashboardFixture(t, "Asia/Jakarta")

	cases := []struct {
		name       string
		path       string
		wantStatus int
		wantCode   string
	}{
		{
			name:       "from > to ditolak 422",
			path:       "/dashboard/summary?from=2026-12-10&to=2026-12-05",
			wantStatus: http.StatusUnprocessableEntity,
			wantCode:   "VALIDATION_ERROR",
		},
		{
			name:       "rentang melebihi 366 hari ditolak 422",
			path:       "/dashboard/summary?from=2025-01-01&to=2026-01-03",
			wantStatus: http.StatusUnprocessableEntity,
			wantCode:   "VALIDATION_ERROR",
		},
		{
			name:       "rentang tepat 366 hari (tahun kabisat) diterima 200",
			path:       "/dashboard/summary?from=2024-01-01&to=2024-12-31",
			wantStatus: http.StatusOK,
		},
		{
			name:       "format from tidak valid ditolak 400",
			path:       "/dashboard/agents?from=08-12-2026",
			wantStatus: http.StatusBadRequest,
			wantCode:   helper.CodeBadRequest,
		},
		{
			name:       "format to tidak valid ditolak 400",
			path:       "/dashboard/agents?to=bukan-tanggal",
			wantStatus: http.StatusBadRequest,
			wantCode:   helper.CodeBadRequest,
		},
		{
			name:       "priority tidak valid ditolak 400",
			path:       "/dashboard/summary?priority=CRITICAL",
			wantStatus: http.StatusBadRequest,
			wantCode:   helper.CodeBadRequest,
		},
		{
			name:       "category_id nol ditolak 400",
			path:       "/dashboard/summary?category_id=0",
			wantStatus: http.StatusBadRequest,
			wantCode:   helper.CodeBadRequest,
		},
		{
			name:       "category_id bukan angka ditolak 400",
			path:       "/dashboard/agents?category_id=abc",
			wantStatus: http.StatusBadRequest,
			wantCode:   helper.CodeBadRequest,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := f.get(tc.path)
			if resp.StatusCode != tc.wantStatus {
				t.Fatalf("status = %d, ingin %d, body: %s", resp.StatusCode, tc.wantStatus, resp.Body)
			}
			if tc.wantCode != "" {
				var errBody model.ErrorResponse
				if err := json.Unmarshal(resp.Body, &errBody); err != nil {
					t.Fatalf("decode error body gagal: %v", err)
				}
				if errBody.Code != tc.wantCode {
					t.Fatalf("code = %q, ingin %q", errBody.Code, tc.wantCode)
				}
			}
		})
	}
}

func TestDashboardAgents_OrderingEmptyAndErrors(t *testing.T) {
	f := newDashboardFixture(t, "Asia/Jakarta")

	// Empty slice -> JSON array kosong [] (bukan null)
	respEmpty := f.get("/dashboard/agents")
	if respEmpty.StatusCode != http.StatusOK {
		t.Fatalf("status empty = %d, ingin 200", respEmpty.StatusCode)
	}
	var emptyParsed struct {
		Data []model.AgentPerformance `json:"data"`
	}
	if err := json.Unmarshal(respEmpty.Body, &emptyParsed); err != nil || emptyParsed.Data == nil || len(emptyParsed.Data) != 0 {
		t.Fatalf("empty agents data = %#v, ingin slice kosong non-nil", emptyParsed.Data)
	}

	// Propagasi daftar agen beserta filter
	wantAgents := []model.AgentPerformance{
		{AgentID: 2, Username: "agen.budi", Assigned: 5, Resolved: 5, OnTime: 5, Breached: 0, CompliancePct: 100, AvgResolutionHours: 4.25},
		{AgentID: 1, Username: "agen.andi", Assigned: 6, Resolved: 4, OnTime: 3, Breached: 1, CompliancePct: 75, AvgResolutionHours: 8.5},
	}
	f.dashboard.agentsFn = func(_ context.Context, filter model.DashboardFilter) ([]model.AgentPerformance, error) {
		if filter.Priority == nil || *filter.Priority != model.PriorityHigh {
			t.Fatalf("filter priority tidak diteruskan: %v", filter.Priority)
		}
		return wantAgents, nil
	}

	resp := f.get("/dashboard/agents?priority=HIGH")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, ingin 200", resp.StatusCode)
	}
	var parsed struct {
		Data []model.AgentPerformance `json:"data"`
	}
	if err := json.Unmarshal(resp.Body, &parsed); err != nil {
		t.Fatalf("decode gagal: %v", err)
	}
	if len(parsed.Data) != 2 || parsed.Data[0].Username != "agen.budi" || parsed.Data[1].Username != "agen.andi" {
		t.Fatalf("agents = %+v, ingin %+v", parsed.Data, wantAgents)
	}

	// Error dari repository -> 500
	f.dashboard.agentsFn = func(context.Context, model.DashboardFilter) ([]model.AgentPerformance, error) {
		return nil, errors.New("db down")
	}
	respErr := f.get("/dashboard/agents")
	if respErr.StatusCode != http.StatusInternalServerError {
		t.Fatalf("status error = %d, ingin 500", respErr.StatusCode)
	}
}

func TestDashboardSummary_RepoAndCSATErrors(t *testing.T) {
	f := newDashboardFixture(t, "Asia/Jakarta")

	f.dashboard.summaryFn = func(context.Context, model.DashboardFilter, time.Time) (model.DashboardSummary, error) {
		return model.DashboardSummary{}, errors.New("postgres error")
	}
	if resp := f.get("/dashboard/summary"); resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("summary repo error status = %d, ingin 500", resp.StatusCode)
	}

	f.dashboard.summaryFn = func(context.Context, model.DashboardFilter, time.Time) (model.DashboardSummary, error) {
		return model.DashboardSummary{}, nil
	}
	f.csat.statsFn = func(context.Context, time.Time, time.Time) (model.CSATStats, error) {
		return model.CSATStats{}, errors.New("mongo error")
	}
	if resp := f.get("/dashboard/summary"); resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("csat repo error status = %d, ingin 500", resp.StatusCode)
	}
}
