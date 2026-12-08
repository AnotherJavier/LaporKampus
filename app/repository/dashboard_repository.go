package repository

import (
	"context"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vyerru/lapor-kampus/app/model"
)

// DashboardRepository mengagregasi laporan dari PostgreSQL. Batas filter
// sudah dinormalisasi service ke UTC. Implementasi tidak boleh memakai
// time.Now(); waktu acuan diterima sebagai parameter agar laporan dapat diuji.
type DashboardRepository interface {
	Summary(ctx context.Context, filter model.DashboardFilter, now time.Time) (model.DashboardSummary, error)
	Agents(ctx context.Context, filter model.DashboardFilter) ([]model.AgentPerformance, error)
}

type postgresDashboardRepository struct {
	pool *pgxpool.Pool
}

// NewDashboardRepository membuat implementasi PostgreSQL untuk DashboardRepository.
func NewDashboardRepository(pool *pgxpool.Pool) *postgresDashboardRepository {
	return &postgresDashboardRepository{pool: pool}
}

func (r *postgresDashboardRepository) Summary(
	ctx context.Context, filter model.DashboardFilter, now time.Time,
) (model.DashboardSummary, error) {
	from := filter.From.UTC()
	to := filter.To.UTC()
	refNow := now.UTC()

	var priority *string
	if filter.Priority != nil {
		p := string(*filter.Priority)
		priority = &p
	}

	const query = `
		SELECT
			COUNT(*) FILTER (WHERE created_at >= $1 AND created_at <= $2) AS total,
			COUNT(*) FILTER (WHERE created_at >= $1 AND created_at <= $2 AND status = 'OPEN') AS open_count,
			COUNT(*) FILTER (WHERE created_at >= $1 AND created_at <= $2 AND status = 'ASSIGNED') AS assigned_count,
			COUNT(*) FILTER (WHERE created_at >= $1 AND created_at <= $2 AND status = 'IN_PROGRESS') AS in_progress_count,
			COUNT(*) FILTER (WHERE created_at >= $1 AND created_at <= $2 AND status = 'WAITING_USER') AS waiting_user_count,
			COUNT(*) FILTER (WHERE created_at >= $1 AND created_at <= $2 AND status = 'RESOLVED') AS resolved_status_count,
			COUNT(*) FILTER (WHERE created_at >= $1 AND created_at <= $2 AND status = 'CLOSED') AS closed_count,
			COUNT(*) FILTER (WHERE status NOT IN ('RESOLVED', 'CLOSED') AND due_at < $3) AS overdue_count,
			COUNT(*) FILTER (WHERE resolved_at IS NOT NULL AND resolved_at >= $1 AND resolved_at <= $2) AS sla_resolved,
			COUNT(*) FILTER (WHERE resolved_at IS NOT NULL AND resolved_at >= $1 AND resolved_at <= $2 AND resolved_at <= due_at) AS sla_on_time
		FROM tickets
		WHERE ($4::text IS NULL OR priority = $4)
		  AND ($5::int IS NULL OR category_id = $5)
	`

	var (
		tickets     model.TicketStatusCounts
		slaResolved int
		slaOnTime   int
	)
	err := r.pool.QueryRow(ctx, query, from, to, refNow, priority, filter.CategoryID).Scan(
		&tickets.Total,
		&tickets.Open,
		&tickets.Assigned,
		&tickets.InProgress,
		&tickets.WaitingUser,
		&tickets.Resolved,
		&tickets.Closed,
		&tickets.Overdue,
		&slaResolved,
		&slaOnTime,
	)
	if err != nil {
		return model.DashboardSummary{}, fmt.Errorf("aggregate dashboard summary: %w", err)
	}

	slaBreached := slaResolved - slaOnTime
	compliancePct := 0.0
	if slaResolved > 0 {
		compliancePct = round2((float64(slaOnTime) / float64(slaResolved)) * 100)
	}

	return model.DashboardSummary{
		Tickets: tickets,
		SLA: model.SLAStats{
			Resolved:      slaResolved,
			OnTime:        slaOnTime,
			Breached:      slaBreached,
			CompliancePct: compliancePct,
		},
	}, nil
}

// Agents menghitung kinerja per agen/supervisor pada rentang laporan.
//
// Asumsi skema v1: database belum memiliki tabel riwayat assignment terpisah,
// sehingga kolom `assigned` dihitung berdasarkan `tickets.assignee_id` saat ini
// untuk tiket dengan `created_at` berada dalam rentang [From, To], sedangkan
// metrik kepatuhan SLA (`resolved`, `on_time`, `breached`, `compliance_pct`,
// `avg_resolution_hours`) memakai denominator `resolved_at` dalam rentang [From, To].
func (r *postgresDashboardRepository) Agents(
	ctx context.Context, filter model.DashboardFilter,
) ([]model.AgentPerformance, error) {
	from := filter.From.UTC()
	to := filter.To.UTC()

	var priority *string
	if filter.Priority != nil {
		p := string(*filter.Priority)
		priority = &p
	}

	const query = `
		SELECT
			u.id,
			u.username,
			COUNT(t.id) FILTER (WHERE t.created_at >= $1 AND t.created_at <= $2) AS assigned_count,
			COUNT(t.id) FILTER (WHERE t.resolved_at IS NOT NULL AND t.resolved_at >= $1 AND t.resolved_at <= $2) AS resolved_count,
			COUNT(t.id) FILTER (WHERE t.resolved_at IS NOT NULL AND t.resolved_at >= $1 AND t.resolved_at <= $2 AND t.resolved_at <= t.due_at) AS on_time_count,
			COALESCE(
				AVG(EXTRACT(EPOCH FROM (t.resolved_at - t.created_at)) / 3600.0)
				FILTER (WHERE t.resolved_at IS NOT NULL AND t.resolved_at >= $1 AND t.resolved_at <= $2),
				0
			) AS avg_resolution_hours
		FROM users u
		JOIN tickets t
			ON t.assignee_id = u.id
		   AND ($3::text IS NULL OR t.priority = $3)
		   AND ($4::int IS NULL OR t.category_id = $4)
		WHERE u.role IN ('agen', 'supervisor')
		GROUP BY u.id, u.username
		HAVING
			COUNT(t.id) FILTER (WHERE t.created_at >= $1 AND t.created_at <= $2) > 0
			OR COUNT(t.id) FILTER (WHERE t.resolved_at IS NOT NULL AND t.resolved_at >= $1 AND t.resolved_at <= $2) > 0
	`

	rows, err := r.pool.Query(ctx, query, from, to, priority, filter.CategoryID)
	if err != nil {
		return nil, fmt.Errorf("aggregate dashboard agents: %w", err)
	}
	defer rows.Close()

	agents := make([]model.AgentPerformance, 0)
	for rows.Next() {
		var (
			item          model.AgentPerformance
			avgResolution float64
		)
		if err := rows.Scan(
			&item.AgentID,
			&item.Username,
			&item.Assigned,
			&item.Resolved,
			&item.OnTime,
			&avgResolution,
		); err != nil {
			return nil, fmt.Errorf("scan dashboard agent: %w", err)
		}

		item.Breached = item.Resolved - item.OnTime
		if item.Resolved > 0 {
			item.CompliancePct = round2((float64(item.OnTime) / float64(item.Resolved)) * 100)
			item.AvgResolutionHours = round2(avgResolution)
		}
		agents = append(agents, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate dashboard agents: %w", err)
	}

	sort.Slice(agents, func(i, j int) bool {
		if agents[i].CompliancePct != agents[j].CompliancePct {
			return agents[i].CompliancePct > agents[j].CompliancePct
		}
		if agents[i].Resolved != agents[j].Resolved {
			return agents[i].Resolved > agents[j].Resolved
		}
		return agents[i].Username < agents[j].Username
	})

	return agents, nil
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
