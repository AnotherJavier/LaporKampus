package repository

import (
	"context"
	"fmt"

	"github.com/vyerru/lapor-kampus/app/model"
)

type ticketEventRepository struct {
	db DBTX
}

// NewTicketEventRepository membuat implementasi PostgreSQL untuk TicketEventRepository.
func NewTicketEventRepository(db DBTX) *ticketEventRepository {
	return &ticketEventRepository{db: db}
}

func (r *ticketEventRepository) Create(ctx context.Context, event model.TicketEvent) error {
	const query = `
		INSERT INTO ticket_events (ticket_id, actor_id, from_status, to_status)
		VALUES ($1, $2, $3, $4)
	`

	if _, err := r.db.Exec(ctx, query,
		event.TicketID,
		event.ActorID,
		event.FromStatus,
		event.ToStatus,
	); err != nil {
		return fmt.Errorf("create ticket event: %w", err)
	}

	return nil
}
