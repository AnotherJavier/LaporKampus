package repository

import (
	"context"
	"time"

	"github.com/vyerru/lapor-kampus/app/model"
)

// EscalationRepository menyimpan catatan eskalasi dan menyediakan query yang
// dibutuhkan pemantau SLA. FindDue mengembalikan tiket aktif yang sudah lewat
// due_at; LastAutomaticAt dipakai untuk cooldown 24 jam.
type EscalationRepository interface {
	Create(ctx context.Context, escalation model.TicketEscalation) (model.TicketEscalation, error)
	FindDue(ctx context.Context, now time.Time, limit int) ([]model.Ticket, error)
	LastAutomaticAt(ctx context.Context, ticketID int) (*time.Time, error)
	// FindLeastLoadedSupervisor memilih supervisor aktif dengan tiket aktif
	// paling sedikit. Mengembalikan ErrNotFound bila tidak ada supervisor.
	FindLeastLoadedSupervisor(ctx context.Context) (int, error)
}
