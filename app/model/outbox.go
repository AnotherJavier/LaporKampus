package model

import (
	"encoding/json"
	"time"
)

// OutboxEvent adalah satu baris ticket_outbox yang belum diproses relay.
// Payload tetap JSON mentah agar relay tidak bergantung pada bentuk event.
type OutboxEvent struct {
	ID          int64           `json:"id"`
	TicketID    int             `json:"ticket_id"`
	EventType   string          `json:"event_type"`
	Payload     json.RawMessage `json:"payload"`
	Attempts    int             `json:"attempts"`
	AvailableAt time.Time       `json:"available_at"`
	CreatedAt   time.Time       `json:"created_at"`
}
