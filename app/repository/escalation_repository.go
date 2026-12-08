package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vyerru/lapor-kampus/app/model"
)

// defaultDueLimit adalah batas batch bila pemanggil tidak menyebut angka yang
// masuk akal; nilai sebenarnya ditentukan service (kontrak N1 §2: 100).
const defaultDueLimit = 100

// EscalationRepository menyimpan catatan eskalasi dan menyediakan query yang
// dibutuhkan pemantau SLA. FindDue mengembalikan tiket aktif yang sudah lewat
// due_at; LastEscalationAt dipakai untuk cooldown otomatis 24 jam dan manual
// 1 jam.
//
// Cooldown menghitung eskalasi APA PUN, bukan hanya yang berasal dari sistem:
// prioritas sudah dinaikkan oleh eskalasi sebelumnya, sehingga eskalasi
// berikutnya dalam jendela waktu hanya akan menambah catatan tanpa manfaat.
type EscalationRepository interface {
	Create(ctx context.Context, escalation model.TicketEscalation) (model.TicketEscalation, error)
	// FindDue mengembalikan tiket aktif dengan due_at < now yang belum
	// dieskalasi sejak since, terurut due_at terlama.
	FindDue(ctx context.Context, now, since time.Time, limit int) ([]model.Ticket, error)
	// LastEscalationAt mengembalikan created_at eskalasi terakhir tiket, atau
	// nil bila tiket belum pernah dieskalasi.
	LastEscalationAt(ctx context.Context, ticketID int) (*time.Time, error)
	// FindLeastLoadedSupervisor memilih supervisor aktif dengan tiket aktif
	// paling sedikit. Mengembalikan ErrNotFound bila tidak ada supervisor.
	FindLeastLoadedSupervisor(ctx context.Context) (int, error)
	// IsSupervisor melaporkan apakah user berperan supervisor. Dipakai untuk
	// memutuskan apakah assignee boleh diganti saat eskalasi (kontrak §2
	// butir 3: agen tetap pemilik pekerjaan sampai supervisor mengambil alih).
	IsSupervisor(ctx context.Context, userID int) (bool, error)
}

type escalationRepository struct {
	db DBTX
}

// NewEscalationRepository membuat implementasi PostgreSQL untuk EscalationRepository.
func NewEscalationRepository(db DBTX) *escalationRepository {
	return &escalationRepository{db: db}
}

func (r *escalationRepository) Create(
	ctx context.Context,
	escalation model.TicketEscalation,
) (model.TicketEscalation, error) {
	const query = `
		INSERT INTO ticket_escalations
			(ticket_id, escalated_by, reason, from_priority, to_priority, assignee_id, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, COALESCE($7, NOW()))
		RETURNING id, ticket_id, escalated_by, reason, from_priority, to_priority, assignee_id, created_at
	`

	created, err := scanEscalation(r.db.QueryRow(ctx, query,
		escalation.TicketID,
		escalation.EscalatedBy,
		escalation.Reason,
		escalation.FromPriority,
		escalation.ToPriority,
		escalation.AssigneeID,
		nullTime(escalation.CreatedAt),
	))
	if err != nil {
		return model.TicketEscalation{}, fmt.Errorf("create ticket escalation: %w", err)
	}

	return created, nil
}

// dueTicketColumns sama dengan ticketColumns tetapi berprefiks alias, karena
// FindDue menggabungkan tabel tickets dengan subquery escalations.
const dueTicketColumns = `t.id, t.code, t.category_id, t.requester_id, t.assignee_id, t.priority, t.status, t.subject, t.description, t.due_at, t.created_at, t.updated_at, t.resolved_at`

func (r *escalationRepository) FindDue(
	ctx context.Context,
	now, since time.Time,
	limit int,
) ([]model.Ticket, error) {
	if limit < 1 {
		limit = defaultDueLimit
	}

	// Filter cooldown ikut di kueri, bukan hanya di service, agar batch berisi
	// tiket yang benar-benar perlu dieskalasi dan tidak habis oleh tiket yang
	// baru saja dieskalasi.
	const query = `
		SELECT ` + dueTicketColumns + `
		FROM tickets AS t
		WHERE t.status IN ('OPEN', 'ASSIGNED', 'IN_PROGRESS', 'WAITING_USER')
		  AND t.due_at < $1
		  AND NOT EXISTS (
		      SELECT 1
		      FROM ticket_escalations AS e
		      WHERE e.ticket_id = t.id
		        AND e.created_at > $2
		  )
		ORDER BY t.due_at, t.id
		LIMIT $3
	`

	rows, err := r.db.Query(ctx, query, now.UTC(), since.UTC(), limit)
	if err != nil {
		return nil, fmt.Errorf("find due tickets: %w", err)
	}
	defer rows.Close()

	tickets := make([]model.Ticket, 0, limit)
	for rows.Next() {
		ticket, err := scanTicket(rows)
		if err != nil {
			return nil, fmt.Errorf("scan ticket terlambat: %w", err)
		}
		tickets = append(tickets, ticket)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate ticket terlambat: %w", err)
	}

	return tickets, nil
}

func (r *escalationRepository) LastEscalationAt(
	ctx context.Context,
	ticketID int,
) (*time.Time, error) {
	// MAX mengembalikan NULL bila tidak ada baris; pgx memindainya ke *time.Time nil.
	const query = `SELECT MAX(created_at) FROM ticket_escalations WHERE ticket_id = $1`

	var last *time.Time
	if err := r.db.QueryRow(ctx, query, ticketID).Scan(&last); err != nil {
		return nil, fmt.Errorf("last escalation at: %w", err)
	}

	return last, nil
}

func (r *escalationRepository) IsSupervisor(ctx context.Context, userID int) (bool, error) {
	const query = `SELECT role = 'supervisor' FROM users WHERE id = $1`

	var isSupervisor bool
	if err := r.db.QueryRow(ctx, query, userID).Scan(&isSupervisor); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, ErrNotFound
		}
		return false, fmt.Errorf("cek peran supervisor: %w", err)
	}

	return isSupervisor, nil
}

func (r *escalationRepository) FindLeastLoadedSupervisor(ctx context.Context) (int, error) {
	// LEFT JOIN + COUNT(t.id): supervisor tanpa tiket aktif tetap dihitung
	// dengan beban 0. ORDER BY id menetapkan tie-break kontrak §2 butir 2.
	const query = `
		SELECT u.id
		FROM users AS u
		LEFT JOIN tickets AS t
		       ON t.assignee_id = u.id
		      AND t.status NOT IN ('RESOLVED', 'CLOSED')
		WHERE u.role = 'supervisor' AND u.is_active
		GROUP BY u.id
		ORDER BY COUNT(t.id), u.id
		LIMIT 1
	`

	var id int
	if err := r.db.QueryRow(ctx, query).Scan(&id); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, ErrNotFound
		}
		return 0, fmt.Errorf("find least loaded supervisor: %w", err)
	}

	return id, nil
}

// scanEscalation memakai ticketScanner karena bentuk barisnya sama: satu row.
func scanEscalation(row ticketScanner) (model.TicketEscalation, error) {
	var e model.TicketEscalation
	err := row.Scan(
		&e.ID,
		&e.TicketID,
		&e.EscalatedBy,
		&e.Reason,
		&e.FromPriority,
		&e.ToPriority,
		&e.AssigneeID,
		&e.CreatedAt,
	)
	return e, err
}
