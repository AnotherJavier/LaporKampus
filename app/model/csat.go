package model

import "time"

// CSATReview adalah satu review kepuasan per tiket. Review tidak dapat
// diubah setelah dibuat; uniqueness `ticket_id` dijamin repository + index.
type CSATReview struct {
	ID        string    `json:"id"`
	TicketID  int       `json:"ticket_id"`
	Score     int       `json:"score"`
	Comment   string    `json:"comment,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// CreateCSATRequest meminta review CSAT. ID + ticket + created_at server-side.
type CreateCSATRequest struct {
	Score   int    `json:"score" validate:"required,min=1,max=5"`
	Comment string `json:"comment,omitempty" validate:"omitempty,max=1000"`
}
