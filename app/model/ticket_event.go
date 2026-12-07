package model

import "time"

// TicketEvent mencatat satu perubahan status tiket untuk audit dan riwayat.
// FromStatus null berarti event pembuatan tiket.
type TicketEvent struct {
	ID         int64         `json:"id"`
	TicketID   int           `json:"ticket_id"`
	ActorID    int           `json:"actor_id"`
	FromStatus *TicketStatus `json:"from_status,omitempty"`
	ToStatus   TicketStatus  `json:"to_status"`
	CreatedAt  time.Time     `json:"created_at"`
}
