package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/hibiken/asynq"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/app/repository"
)

// TaskEnqueuer adalah bagian *asynq.Client yang dipakai relay. Interface
// sempit ini membuat relay dapat diuji tanpa Redis.
type TaskEnqueuer interface {
	Enqueue(task *asynq.Task, opts ...asynq.Option) (*asynq.TaskInfo, error)
}

const (
	outboxRelayInterval = 5 * time.Second
	outboxRelayBatch    = 50
	// 6 percobaan (5 retry) supaya seluruh nilai outboxBackoff terpakai
	// sebelum dead-letter, sesuai kontrak §1.
	outboxMaxAttempts   = 6
	recipientBatchLimit = 50
)

// outboxBackoff mengikuti kontrak §1: 30s, 2m, 10m, 1h, 6h.
var outboxBackoff = []time.Duration{
	30 * time.Second,
	2 * time.Minute,
	10 * time.Minute,
	time.Hour,
	6 * time.Hour,
}

// OutboxRelay memindahkan baris ticket_outbox ke task Asynq. Satu baris
// outbox di-fan-out menjadi satu task per penerima; tugas relay hanya
// enqueue, penulisan notifikasi dilakukan worker.
type OutboxRelay struct {
	outbox     repository.OutboxRelayRepository
	enqueuer   TaskEnqueuer
	batch      int
	interval   time.Duration
	maxAttempt int
	now        func() time.Time
	logger     *slog.Logger
}

// NewOutboxRelay merakit relay outbox.
func NewOutboxRelay(
	outbox repository.OutboxRelayRepository,
	enqueuer TaskEnqueuer,
	logger *slog.Logger,
) *OutboxRelay {
	return &OutboxRelay{
		outbox:     outbox,
		enqueuer:   enqueuer,
		batch:      outboxRelayBatch,
		interval:   outboxRelayInterval,
		maxAttempt: outboxMaxAttempts,
		now:        time.Now,
		logger:     logger,
	}
}

// Run menjalankan satu putaran relay setiap interval sampai ctx selesai.
// Error per putaran dicatat dan tidak menghentikan loop.
func (r *OutboxRelay) Run(ctx context.Context) {
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()

	for {
		if err := r.RunOnce(ctx); err != nil && ctx.Err() == nil {
			r.logger.Error("outbox_relay_gagal", slog.String("error", err.Error()))
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// RunOnce mengambil satu batch dan memprosesnya. Dipisah dari Run agar
// perilaku relay dapat diuji tanpa menunggu ticker.
func (r *OutboxRelay) RunOnce(ctx context.Context) error {
	events, err := r.outbox.FetchPending(ctx, r.batch, r.now().UTC())
	if err != nil {
		return err
	}

	processed := make([]int64, 0, len(events))
	for _, event := range events {
		if _, err := r.process(ctx, event); err != nil {
			r.logger.Warn("outbox_enqueue_gagal",
				slog.Int64("outbox_id", event.ID),
				slog.Int("attempt", event.Attempts+1),
				slog.String("error", err.Error()))
			if err := r.reschedule(ctx, event); err != nil {
				r.logger.Error("outbox_reschedule_gagal",
					slog.Int64("outbox_id", event.ID),
					slog.String("error", err.Error()))
			}
			continue
		}
		processed = append(processed, event.ID)
	}

	if err := r.outbox.MarkProcessed(ctx, processed); err != nil {
		return err
	}
	return nil
}

// process meng-enqueue satu task per penerima. Payload yang rusak langsung
// masuk dead-letter karena tidak akan menjadi valid bila diulang.
func (r *OutboxRelay) process(ctx context.Context, event model.OutboxEvent) (int, error) {
	var payload model.OutboxPayload
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		deadLetterAt := r.now().UTC()
		r.logger.Error("outbox_payload_rusak",
			slog.Int64("outbox_id", event.ID),
			slog.String("error", err.Error()))
		if err := r.outbox.Reschedule(ctx, event.ID, deadLetterAt, true); err != nil {
			return 0, err
		}
		return 0, nil
	}

	if len(payload.RecipientIDs) == 0 {
		return 0, nil
	}

	enqueued := 0
	for _, recipientID := range payload.RecipientIDs[:min(len(payload.RecipientIDs), recipientBatchLimit)] {
		job, err := json.Marshal(model.NotificationJob{
			OutboxID:    event.ID,
			EventType:   event.EventType,
			Payload:     event.Payload,
			RecipientID: recipientID,
		})
		if err != nil {
			return enqueued, fmt.Errorf("susun job notifikasi: %w", err)
		}

		task := asynq.NewTask(model.TaskSendNotification, job)
		if _, err := r.enqueuer.Enqueue(task,
			asynq.Queue(model.QueueNotifications),
			asynq.TaskID(fmt.Sprintf("notification:send:%d:%d", event.ID, recipientID)),
			asynq.MaxRetry(5),
		); err != nil {
			// TaskID yang sama sudah ada berarti percobaan sebelumnya berhasil
			// sebagian; anggap sukses agar relay tidak mengulang selamanya.
			if isTaskConflict(err) {
				enqueued++
				continue
			}
			return enqueued, fmt.Errorf("enqueue notifikasi user %d: %w", recipientID, err)
		}
		enqueued++
	}

	return enqueued, nil
}

// reschedule menjadwalkan ulang baris yang gagal di-enqueue. attempts pada
// event adalah nilai sebelum update, jadi percobaan ke-6 memicu dead-letter
// setelah seluruh selang backoff terpakai.
func (r *OutboxRelay) reschedule(ctx context.Context, event model.OutboxEvent) error {
	if event.Attempts+1 >= r.maxAttempt {
		r.logger.Error("outbox_dead_letter",
			slog.Int64("outbox_id", event.ID),
			slog.Int("attempts", event.Attempts+1))
		return r.outbox.Reschedule(ctx, event.ID, r.now().UTC(), true)
	}

	delay := outboxBackoff[min(event.Attempts, len(outboxBackoff)-1)]
	return r.outbox.Reschedule(ctx, event.ID, r.now().UTC().Add(delay), false)
}

func isTaskConflict(err error) bool {
	return errors.Is(err, asynq.ErrTaskIDConflict) || errors.Is(err, asynq.ErrDuplicateTask)
}
