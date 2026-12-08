package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/vyerru/lapor-kampus/app/model"
)

// OutboxRelayRepository adalah sisi relay dari ticket_outbox. Dipisahkan dari
// TicketOutboxRepository agar service tiket (dan fake-nya) tidak ikut berubah.
type OutboxRelayRepository interface {
	// FetchPending mengklaim baris siap kirim dan langsung menyewanya dengan
	// available_at = now + 1 menit, sehingga dua instance relay tidak pernah
	// memproses baris yang sama. AvailableAt pada hasil adalah akhir lease.
	FetchPending(ctx context.Context, limit int, now time.Time) ([]model.OutboxEvent, error)
	MarkProcessed(ctx context.Context, ids []int64) error
	// Reschedule menaikkan attempts dan menjadwalkan ulang. deadLetter=true
	// mengisi processed_at agar baris tidak pernah diambil lagi.
	Reschedule(ctx context.Context, id int64, availableAt time.Time, deadLetter bool) error
}

type outboxRelayRepository struct {
	db DBTX
}

// NewOutboxRelayRepository membuat implementasi PostgreSQL untuk OutboxRelayRepository.
func NewOutboxRelayRepository(db DBTX) *outboxRelayRepository {
	return &outboxRelayRepository{db: db}
}

// FetchPending memakai satu pernyataan: subquery mengunci baris siap kirim
// dengan FOR UPDATE SKIP LOCKED, lalu UPDATE yang sama menulis lease
// available_at = now + 1 menit. Karena keduanya satu pernyataan, kunci dan
// lease jatuh bersamaan sehingga dua instance relay tidak mengambil baris sama.
func (r *outboxRelayRepository) FetchPending(
	ctx context.Context,
	limit int,
	now time.Time,
) ([]model.OutboxEvent, error) {
	const query = `
		UPDATE ticket_outbox o
		SET available_at = $3
		WHERE o.id IN (
			SELECT id
			FROM ticket_outbox
			WHERE processed_at IS NULL AND available_at <= $1
			ORDER BY available_at, id
			LIMIT $2
			FOR UPDATE SKIP LOCKED
		)
		RETURNING o.id, o.ticket_id, o.event, o.payload, o.attempts, o.created_at
	`

	rows, err := r.db.Query(ctx, query, now, limit, now.Add(time.Minute))
	if err != nil {
		return nil, fmt.Errorf("ambil outbox pending: %w", err)
	}
	defer rows.Close()

	events := make([]model.OutboxEvent, 0, limit)
	for rows.Next() {
		var event model.OutboxEvent
		if err := rows.Scan(
			&event.ID,
			&event.TicketID,
			&event.EventType,
			&event.Payload,
			&event.Attempts,
			&event.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan outbox: %w", err)
		}
		// AvailableAt adalah akhir lease yang baru saja ditulis; relay tidak
		// membutuhkannya, tetapi model memuatnya untuk pemakaian lain.
		event.AvailableAt = now.Add(time.Minute)
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterasi outbox: %w", err)
	}

	return events, nil
}

func (r *outboxRelayRepository) MarkProcessed(ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}

	const query = `UPDATE ticket_outbox SET processed_at = NOW() WHERE id = ANY($1)`

	if _, err := r.db.Exec(ctx, query, ids); err != nil {
		return fmt.Errorf("tandai outbox terproses: %w", err)
	}
	return nil
}

func (r *outboxRelayRepository) Reschedule(
	ctx context.Context,
	id int64,
	availableAt time.Time,
	deadLetter bool,
) error {
	const query = `
		UPDATE ticket_outbox
		SET attempts = attempts + 1,
		    available_at = $2,
		    processed_at = CASE WHEN $3 THEN NOW() ELSE processed_at END
		WHERE id = $1
	`

	if _, err := r.db.Exec(ctx, query, id, availableAt, deadLetter); err != nil {
		return fmt.Errorf("jadwalkan ulang outbox: %w", err)
	}
	return nil
}
