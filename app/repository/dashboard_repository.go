package repository

import (
	"context"
	"time"

	"github.com/vyerru/lapor-kampus/app/model"
)

// DashboardRepository mengagregasi laporan dari PostgreSQL. Batas filter
// sudah dinormalisasi service ke UTC. Implementasi tidak boleh memakai
// time.Now(); waktu acuan diterima sebagai parameter agar laporan dapat diuji.
type DashboardRepository interface {
	Summary(ctx context.Context, filter model.DashboardFilter, now time.Time) (model.DashboardSummary, error)
	Agents(ctx context.Context, filter model.DashboardFilter) ([]model.AgentPerformance, error)
}
