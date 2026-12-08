package repository

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vyerru/lapor-kampus/app/model"
)

const ticketColumns = `id, code, category_id, requester_id, assignee_id, priority, status, subject, description, due_at, created_at, updated_at, resolved_at`

type ticketRepository struct {
	db DBTX
}

// NewTicketRepository membuat implementasi PostgreSQL untuk TicketRepository.
func NewTicketRepository(db DBTX) *ticketRepository {
	return &ticketRepository{db: db}
}

func (r *ticketRepository) Create(ctx context.Context, ticket model.Ticket) (model.Ticket, error) {
	priority := ticket.Priority
	if priority == "" {
		priority = model.PriorityNormal
	}
	status := ticket.Status
	if status == "" {
		status = model.TicketStatusOpen
	}

	const query = `
		INSERT INTO tickets (category_id, requester_id, assignee_id, priority, status, subject, description, due_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING ` + ticketColumns

	created, err := scanTicket(r.db.QueryRow(ctx, query,
		ticket.CategoryID,
		ticket.RequesterID,
		ticket.AssigneeID,
		priority,
		status,
		ticket.Subject,
		ticket.Description,
		ticket.DueAt,
	))
	if err != nil {
		if isUniqueViolation(err) {
			return model.Ticket{}, ErrDuplicate
		}
		return model.Ticket{}, fmt.Errorf("create ticket: %w", err)
	}

	return created, nil
}

func (r *ticketRepository) FindByID(ctx context.Context, id int) (model.Ticket, error) {
	const query = `SELECT ` + ticketColumns + ` FROM tickets WHERE id = $1`

	ticket, err := scanTicket(r.db.QueryRow(ctx, query, id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return model.Ticket{}, ErrNotFound
		}
		return model.Ticket{}, fmt.Errorf("find ticket by id: %w", err)
	}

	return ticket, nil
}

func (r *ticketRepository) FindByForUpdate(ctx context.Context, id int) (model.Ticket, error) {
	// FOR UPDATE mengunci baris sampai transaksi selesai; kueri lain
	// (termasuk eskalasi paralel) di koneksi yang sama menunggu commit.
	const query = `SELECT ` + ticketColumns + ` FROM tickets WHERE id = $1 FOR UPDATE`

	ticket, err := scanTicket(r.db.QueryRow(ctx, query, id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return model.Ticket{}, ErrNotFound
		}
		return model.Ticket{}, fmt.Errorf("find ticket for update: %w", err)
	}

	return ticket, nil
}

func (r *ticketRepository) List(ctx context.Context, filter model.TicketFilter) ([]model.Ticket, bool, error) {
	limit := normalizeCursorLimit(filter.Limit)

	conditions := make([]string, 0, 7)
	args := make([]any, 0, 9)

	if filter.Status != nil {
		args = append(args, *filter.Status)
		conditions = append(conditions, "status = $"+strconv.Itoa(len(args)))
	}
	if filter.Priority != nil {
		args = append(args, *filter.Priority)
		conditions = append(conditions, "priority = $"+strconv.Itoa(len(args)))
	}
	if filter.CategoryID != nil {
		args = append(args, *filter.CategoryID)
		conditions = append(conditions, "category_id = $"+strconv.Itoa(len(args)))
	}
	if filter.RequesterID != nil {
		args = append(args, *filter.RequesterID)
		conditions = append(conditions, "requester_id = $"+strconv.Itoa(len(args)))
	}
	if filter.AssigneeID != nil {
		args = append(args, *filter.AssigneeID)
		conditions = append(conditions, "assignee_id = $"+strconv.Itoa(len(args)))
	}
	if search := strings.TrimSpace(filter.Search); search != "" {
		args = append(args, "%"+escapeLike(search)+"%")
		placeholder := "$" + strconv.Itoa(len(args))
		conditions = append(conditions, "(subject ILIKE "+placeholder+" ESCAPE '\\' OR description ILIKE "+placeholder+" ESCAPE '\\')")
	}
	if filter.After != nil {
		args = append(args, filter.After.CreatedAt, filter.After.ID)
		pCreated := "$" + strconv.Itoa(len(args)-1)
		pID := "$" + strconv.Itoa(len(args))
		conditions = append(conditions, "(created_at, id) < ("+pCreated+", "+pID+")")
	}

	var sb strings.Builder
	sb.WriteString("SELECT ")
	sb.WriteString(ticketColumns)
	sb.WriteString(" FROM tickets")
	if len(conditions) > 0 {
		sb.WriteString(" WHERE ")
		sb.WriteString(strings.Join(conditions, " AND "))
	}
	args = append(args, limit+1)
	sb.WriteString(" ORDER BY created_at DESC, id DESC LIMIT $")
	sb.WriteString(strconv.Itoa(len(args)))

	rows, err := r.db.Query(ctx, sb.String(), args...)
	if err != nil {
		return nil, false, fmt.Errorf("list tickets: %w", err)
	}
	defer rows.Close()

	tickets := make([]model.Ticket, 0, limit)
	for rows.Next() {
		ticket, err := scanTicket(rows)
		if err != nil {
			return nil, false, fmt.Errorf("scan ticket: %w", err)
		}
		tickets = append(tickets, ticket)
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("iterate tickets: %w", err)
	}

	hasMore := len(tickets) > limit
	if hasMore {
		tickets = tickets[:limit]
	}

	return tickets, hasMore, nil
}

func (r *ticketRepository) AssignWithQuota(ctx context.Context, ticketID, assigneeID, maxActive int) (model.Ticket, error) {
	const lockAgentQuery = `
		SELECT id
		FROM users
		WHERE id = $1 AND role = 'agen' AND is_active
		FOR UPDATE
	`
	var lockedID int
	if err := r.db.QueryRow(ctx, lockAgentQuery, assigneeID).Scan(&lockedID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return model.Ticket{}, ErrNotFound
		}
		return model.Ticket{}, fmt.Errorf("lock agent user: %w", err)
	}

	const countActiveQuery = `
		SELECT COUNT(*)
		FROM tickets
		WHERE assignee_id = $1
		  AND status NOT IN ('RESOLVED', 'CLOSED')
	`
	var activeCount int
	if err := r.db.QueryRow(ctx, countActiveQuery, assigneeID).Scan(&activeCount); err != nil {
		return model.Ticket{}, fmt.Errorf("count active tickets: %w", err)
	}
	if activeCount >= maxActive {
		return model.Ticket{}, ErrAgentCapacity
	}

	const assignQuery = `
		UPDATE tickets
		SET assignee_id = $1, status = 'ASSIGNED', updated_at = NOW()
		WHERE id = $2 AND status = 'OPEN'
		RETURNING ` + ticketColumns

	assigned, err := scanTicket(r.db.QueryRow(ctx, assignQuery, assigneeID, ticketID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return model.Ticket{}, ErrStateConflict
		}
		return model.Ticket{}, fmt.Errorf("assign ticket: %w", err)
	}

	return assigned, nil
}

func (r *ticketRepository) UpdateStatus(
	ctx context.Context,
	ticketID int,
	from, to model.TicketStatus,
	resolvedAt *time.Time,
) (model.Ticket, error) {
	const query = `
		UPDATE tickets
		SET status = $3,
		    resolved_at = $4,
		    updated_at = NOW()
		WHERE id = $1 AND status = $2
		RETURNING ` + ticketColumns

	updated, err := scanTicket(r.db.QueryRow(ctx, query, ticketID, from, to, resolvedAt))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return model.Ticket{}, ErrStateConflict
		}
		return model.Ticket{}, fmt.Errorf("update ticket status: %w", err)
	}

	return updated, nil
}

func (r *ticketRepository) UpdateOnEscalation(
	ctx context.Context,
	ticketID int,
	fromPriority, toPriority model.TicketPriority,
	supervisorID *int,
) (model.Ticket, error) {
	// Assignee hanya diganti bila tiket masih dipegang non-supervisor. Kondisi
	// ini dievaluasi di dalam UPDATE, bukan di service, agar keputusan memakai
	// keadaan baris yang sedang dikunci — bukan pembacaan sebelum transaksi.
	const query = `
		UPDATE tickets AS t
		SET priority = $3,
		    assignee_id = CASE
		        WHEN $4::integer IS NULL THEN t.assignee_id
		        WHEN EXISTS (
		            SELECT 1 FROM users AS u
		            WHERE u.id = t.assignee_id AND u.role = 'supervisor'
		        ) THEN t.assignee_id
		        ELSE $4::integer
		    END,
		    updated_at = NOW()
		WHERE t.id = $1
		  AND t.priority = $2
		  AND t.status IN ('OPEN', 'ASSIGNED', 'IN_PROGRESS', 'WAITING_USER')
		RETURNING ` + ticketColumns

	updated, err := scanTicket(r.db.QueryRow(ctx, query, ticketID, fromPriority, toPriority, supervisorID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return model.Ticket{}, ErrStateConflict
		}
		return model.Ticket{}, fmt.Errorf("update ticket on escalation: %w", err)
	}

	return updated, nil
}

type ticketScanner interface {
	Scan(dest ...any) error
}

func scanTicket(row ticketScanner) (model.Ticket, error) {
	var t model.Ticket
	err := row.Scan(
		&t.ID,
		&t.Code,
		&t.CategoryID,
		&t.RequesterID,
		&t.AssigneeID,
		&t.Priority,
		&t.Status,
		&t.Subject,
		&t.Description,
		&t.DueAt,
		&t.CreatedAt,
		&t.UpdatedAt,
		&t.ResolvedAt,
	)
	return t, err
}
