package service

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/vyerru/lapor-kampus/app/model"
)

func TestDashboard_CSATCursorMicrosecondBoundary(t *testing.T) {
	f := newDashboardFixture(t, "Asia/Jakarta")

	wantTo := time.Date(2026, 12, 2, 3, 45, 0, 0, time.UTC)
	wantCSATTo := wantTo.Add(time.Microsecond)

	var gotCSATTo time.Time
	f.csat.statsFn = func(_ context.Context, _, to time.Time) (model.CSATStats, error) {
		gotCSATTo = to
		return model.CSATStats{Reviews: 1, Average: 5}, nil
	}

	resp := f.get("/dashboard/summary?from=2026-12-01T08:15:30Z&to=2026-12-02T10:45:00%2B07:00")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, ingin 200, body: %s", resp.StatusCode, resp.Body)
	}
	if !gotCSATTo.Equal(wantCSATTo) {
		t.Fatalf("csatTo = %v, ingin %v (to + 1µs)", gotCSATTo, wantCSATTo)
	}
	if gotCSATTo.Sub(wantTo) != time.Microsecond {
		t.Fatalf("selisih batas atas CSAT = %v, ingin 1µs", gotCSATTo.Sub(wantTo))
	}
}

func TestDashboard_NilLocationFallbackAndOnlyToQuery(t *testing.T) {
	svc := NewDashboardService(&fakeDashboardRepo{}, &fakeDashboardCSAT{}, nil)
	if svc.loc.String() != DefaultDashboardTimezone {
		t.Fatalf("fallback loc = %q, ingin %q", svc.loc.String(), DefaultDashboardTimezone)
	}

	f := newDashboardFixture(t, "Asia/Jakarta")
	var gotFilter model.DashboardFilter
	f.dashboard.summaryFn = func(_ context.Context, filter model.DashboardFilter, _ time.Time) (model.DashboardSummary, error) {
		gotFilter = filter
		return model.DashboardSummary{}, nil
	}

	resp := f.get("/dashboard/summary?to=2026-12-10")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, ingin 200, body: %s", resp.StatusCode, resp.Body)
	}

	// to = 2026-12-10 WIB -> default 30 hari terakhir mulai 2026-11-11 00:00 WIB (2026-11-10 17:00 UTC)
	wantFrom := time.Date(2026, 11, 10, 17, 0, 0, 0, time.UTC)
	if !gotFilter.From.Equal(wantFrom) {
		t.Fatalf("from = %v, ingin %v", gotFilter.From, wantFrom)
	}

	var parsed struct {
		Success bool                   `json:"success"`
		Data    model.DashboardSummary `json:"data"`
	}
	if err := json.Unmarshal(resp.Body, &parsed); err != nil || !parsed.Success {
		t.Fatalf("decode gagal: %v", err)
	}
}
