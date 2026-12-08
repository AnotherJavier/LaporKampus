package model

import (
	"encoding/json"
	"time"
)

const (
	// QueueDefault adalah nama queue Asynq untuk task umum.
	QueueDefault = "default"

	// QueueNotifications adalah queue khusus pengiriman notifikasi.
	QueueNotifications = "notifications"

	// TaskSendNotification adalah task Asynq untuk menulis satu notifikasi.
	TaskSendNotification = "notification:send"

	// TaskScanSLA adalah task Asynq berkala untuk memeriksa tiket lewat SLA.
	TaskScanSLA = "sla:scan"
)

// Nama event outbox. Nilainya stabil karena menjadi bagian payload dan
// dipakai untuk memilih penerima serta menyusun judul notifikasi.
const (
	EventTicketCreated       = "ticket.created"
	EventTicketAssigned      = "ticket.assigned"
	EventTicketStatusChanged = "ticket.status_changed"
	EventTicketMessage       = "ticket.message_created"
	EventTicketEscalated     = "ticket.escalated"
)

// Notification adalah notifikasi in-app yang sudah tercatat untuk satu user.
// OutboxID + UserID menjadi idempotency key: satu event hanya menghasilkan
// satu notifikasi per penerima, berapa kali pun task dijalankan.
type Notification struct {
	ID        int64      `json:"id"`
	OutboxID  int64      `json:"outbox_id"`
	TicketID  *int       `json:"ticket_id,omitempty"`
	UserID    int        `json:"user_id"`
	Type      string     `json:"type"`
	Title     string     `json:"title"`
	Body      string     `json:"body"`
	ReadAt    *time.Time `json:"read_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
}

// NotificationJob adalah payload task `notification:send`. Payload outbox
// diteruskan apa adanya supaya worker tidak perlu mengetahui bentuk setiap
// jenis event; RecipientID menentukan penerima task hasil fan-out.
type NotificationJob struct {
	OutboxID    int64           `json:"outbox_id"`
	EventType   string          `json:"event_type"`
	Payload     json.RawMessage `json:"payload"`
	RecipientID int             `json:"recipient_id"`
}

// NotificationCursor adalah keyset cursor `(created_at,id)` menurun.
type NotificationCursor struct {
	CreatedAt time.Time
	ID        int64
}

// NotificationQuery meminta halaman notifikasi milik satu user.
type NotificationQuery struct {
	UserID     int
	Limit      int
	UnreadOnly bool
	After      *NotificationCursor
}
