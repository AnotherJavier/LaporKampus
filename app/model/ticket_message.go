package model

import "time"

// Attachment memuat metadata lampiran pesan. Binary upload tidak termasuk
// kontrak FR-09; URL mengarah ke objek yang dikelola pihak lain.
type Attachment struct {
	Filename string `json:"filename" validate:"required,min=1,max=255"`
	URL      string `json:"url" validate:"required,url,max=2048"`
	MIMEType string `json:"mime_type,omitempty" validate:"omitempty,max=120"`
	Size     int64  `json:"size,omitempty" validate:"min=0"`
}

// TicketMessage adalah satu pesan dalam utas tiket.
type TicketMessage struct {
	ID          string       `json:"id"`
	TicketID    int          `json:"ticket_id"`
	AuthorID    int          `json:"author_id"`
	Body        string       `json:"body"`
	Attachments []Attachment `json:"attachments"`
	CreatedAt   time.Time    `json:"created_at"`
}

// CreateTicketMessageRequest meminta pesan baru. ID, ticket, author, dan
// timestamp diisi server, bukan client.
type CreateTicketMessageRequest struct {
	Body        string       `json:"body" validate:"required,min=1,max=5000"`
	Attachments []Attachment `json:"attachments,omitempty" validate:"omitempty,max=10,dive"`
}

// TicketMessageCursor adalah keyset cursor `(created_at,id)`.
type TicketMessageCursor struct {
	CreatedAt time.Time
	ID        string
}

// TicketMessageQuery meminta halaman pesan satu tiket.
type TicketMessageQuery struct {
	TicketID int
	Limit    int
	After    *TicketMessageCursor
}
