package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/hibiken/asynq"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/app/repository"
)

// NotificationSender adalah handler task `notification:send`. Satu task
// menulis satu notifikasi untuk satu penerima; idempotensi dijaga unique
// (outbox_id, user_id) di database, bukan di worker.
type NotificationSender struct {
	notifications repository.NotificationRepository
	now           func() time.Time
	logger        *slog.Logger
}

// NewNotificationSender merakit handler worker notifikasi.
func NewNotificationSender(
	notifications repository.NotificationRepository,
	logger *slog.Logger,
) *NotificationSender {
	return &NotificationSender{
		notifications: notifications,
		now:           time.Now,
		logger:        logger,
	}
}

// HandleSend menangani satu task `notification:send`.
func (s *NotificationSender) HandleSend(ctx context.Context, task *asynq.Task) error {
	var job model.NotificationJob
	if err := json.Unmarshal(task.Payload(), &job); err != nil {
		// Payload rusak tidak akan membaik bila diulang: tandai SkipRetry agar
		// Asynq tidak membuang lima percobaan untuk kegagalan yang permanen.
		s.logger.Error("notification_payload_rusak", slog.String("error", err.Error()))
		return fmt.Errorf("payload notifikasi tidak valid: %w: %w", err, asynq.SkipRetry)
	}

	var payload model.OutboxPayload
	if err := json.Unmarshal(job.Payload, &payload); err != nil {
		s.logger.Error("notification_outbox_rusak",
			slog.Int64("outbox_id", job.OutboxID),
			slog.String("error", err.Error()))
		return fmt.Errorf("payload outbox tidak valid: %w: %w", err, asynq.SkipRetry)
	}

	title, body := composeNotification(job.EventType, payload)
	notification := model.Notification{
		OutboxID:  job.OutboxID,
		UserID:    job.RecipientID,
		Type:      job.EventType,
		Title:     title,
		Body:      body,
		CreatedAt: s.now().UTC(),
	}
	if payload.TicketID > 0 {
		ticketID := payload.TicketID
		notification.TicketID = &ticketID
	}

	created, err := s.notifications.Claim(ctx, notification)
	if err != nil {
		return err
	}
	if !created {
		// Duplikat dari retry: bukan kegagalan, cukup diabaikan.
		return nil
	}

	s.logger.Info("notification_created",
		slog.Int64("outbox_id", job.OutboxID),
		slog.Int("user_id", job.RecipientID),
		slog.String("type", job.EventType))
	return nil
}

// composeNotification menyusun judul dan isi dari jenis event + payload.
// Dipisah murni agar dapat diuji tanpa database.
func composeNotification(eventType string, payload model.OutboxPayload) (string, string) {
	ticketRef := payload.TicketCode
	if ticketRef == "" {
		ticketRef = fmt.Sprintf("#%d", payload.TicketID)
	}

	switch eventType {
	case model.EventTicketCreated:
		return "Tiket baru masuk",
			fmt.Sprintf("Tiket %s telah dibuat dan menunggu penanganan.", ticketRef)
	case model.EventTicketAssigned:
		return "Tiket ditugaskan kepada Anda",
			fmt.Sprintf("Tiket %s ditugaskan untuk Anda tangani.", ticketRef)
	case model.EventTicketStatusChanged:
		return "Status tiket berubah",
			fmt.Sprintf("Tiket %s sekarang berstatus %s.", ticketRef, payload.Status)
	case model.EventTicketMessage:
		return "Pesan baru pada tiket",
			fmt.Sprintf("Ada pesan baru pada tiket %s.", ticketRef)
	case model.EventTicketEscalated:
		return "Tiket dieskalasi",
			fmt.Sprintf("Tiket %s dieskalasi dari %s ke %s.", ticketRef, payload.FromPriority, payload.ToPriority)
	default:
		return "Pembaruan tiket",
			fmt.Sprintf("Ada pembaruan pada tiket %s.", ticketRef)
	}
}
