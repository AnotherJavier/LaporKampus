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

// OutboxPayload adalah bentuk isi ticket_outbox.payload. Producer (service)
// dan consumer (relay, worker) memakai tipe yang sama supaya kunci JSON tidak
// menyimpang, terutama recipient_ids yang menentukan fan-out notifikasi.
type OutboxPayload struct {
	Event        string         `json:"event"`
	TicketID     int            `json:"ticket_id"`
	TicketCode   string         `json:"ticket_code"`
	ActorID      int            `json:"actor_id"`
	RecipientIDs []int          `json:"recipient_ids"`
	OccurredAt   time.Time      `json:"occurred_at"`
	Status       TicketStatus   `json:"status,omitempty"`
	Subject      string         `json:"subject,omitempty"`
	FromPriority TicketPriority `json:"from_priority,omitempty"`
	ToPriority   TicketPriority `json:"to_priority,omitempty"`
}
