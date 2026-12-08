package repository

import (
	"context"
	"time"

	"github.com/vyerru/lapor-kampus/app/model"
)

// OutboxRelayRepository adalah sisi relay dari ticket_outbox. Dipisahkan dari
// TicketOutboxRepository agar service tiket (dan fake-nya) tidak ikut berubah.
// FetchPending WAJIB memakai FOR UPDATE SKIP LOCKED di dalam transaksi.
type OutboxRelayRepository interface {
	FetchPending(ctx context.Context, limit int, now time.Time) ([]model.OutboxEvent, error)
	MarkProcessed(ctx context.Context, ids []int64) error
	Reschedule(ctx context.Context, id int64, availableAt time.Time) error
}
