package model

import "time"

// TicketEscalation mencatat satu eskalasi manual atau otomatis. EscalatedBy
// nil berarti sistem (pemantau SLA). AssigneeID menyimpan supervisor yang
// menjadi tujuan eskalasi saat baris dibuat.
type TicketEscalation struct {
	ID           int64          `json:"id"`
	TicketID     int            `json:"ticket_id"`
	EscalatedBy  *int           `json:"escalated_by,omitempty"`
	Reason       string         `json:"reason"`
	FromPriority TicketPriority `json:"from_priority"`
	ToPriority   TicketPriority `json:"to_priority"`
	AssigneeID   *int           `json:"assignee_id,omitempty"`
	CreatedAt    time.Time      `json:"created_at"`
}

// EscalateTicketRequest meminta eskalasi manual. Priority opsional; bila
// kosong service menaikkan prioritas satu tingkat (maksimum URGENT).
type EscalateTicketRequest struct {
	Reason   string          `json:"reason" validate:"required,min=10,max=1000"`
	Priority *TicketPriority `json:"priority,omitempty" validate:"omitempty,oneof=LOW NORMAL HIGH URGENT"`
}

// EscalationResult adalah respons POST eskalasi: tiket terbaru + catatan
// eskalasi yang baru dibuat.
type EscalationResult struct {
	Ticket     Ticket           `json:"ticket"`
	Escalation TicketEscalation `json:"escalation"`
}
