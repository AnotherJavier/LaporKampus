package repository

import (
	"context"
	"encoding/json"
	"fmt"
)

type ticketOutboxRepository struct {
	db DBTX
}

// NewTicketOutboxRepository membuat implementasi PostgreSQL untuk TicketOutboxRepository.
func NewTicketOutboxRepository(db DBTX) *ticketOutboxRepository {
	return &ticketOutboxRepository{db: db}
}

func (r *ticketOutboxRepository) Create(ctx context.Context, ticketID int, event string, payload []byte) error {
	if !json.Valid(payload) {
		return fmt.Errorf("create ticket outbox: payload bukan JSON valid")
	}

	const query = `
		INSERT INTO ticket_outbox (ticket_id, event, payload)
		VALUES ($1, $2, $3::jsonb)
	`

	if _, err := r.db.Exec(ctx, query, ticketID, event, string(payload)); err != nil {
		return fmt.Errorf("create ticket outbox: %w", err)
	}

	return nil
}
