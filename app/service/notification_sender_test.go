package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/hibiken/asynq"

	"github.com/vyerru/lapor-kampus/app/model"
)

// fakeNotificationRepoClaim adalah NotificationRepository minimal untuk
// menguji NotificationSender: Claim dapat diprogram per kasus.
type fakeNotificationRepoClaim struct {
	claim   func(context.Context, model.Notification) (bool, error)
	claimed []model.Notification
}

func (f *fakeNotificationRepoClaim) Claim(ctx context.Context, n model.Notification) (bool, error) {
	if f.claim != nil {
		created, err := f.claim(ctx, n)
		f.claimed = append(f.claimed, n)
		return created, err
	}
	f.claimed = append(f.claimed, n)
	return true, nil
}

func (f *fakeNotificationRepoClaim) List(context.Context, model.NotificationQuery) ([]model.Notification, bool, error) {
	return nil, false, nil
}

func (f *fakeNotificationRepoClaim) MarkRead(context.Context, int, int64, time.Time) (bool, error) {
	return false, nil
}

func (f *fakeNotificationRepoClaim) MarkAllRead(context.Context, int, time.Time) (int64, error) {
	return 0, nil
}

func (f *fakeNotificationRepoClaim) UnreadCount(context.Context, int) (int, error) {
	return 0, nil
}

type notificationSenderFixture struct {
	repo   *fakeNotificationRepoClaim
	sender *NotificationSender
	now    time.Time
}

func newNotificationSenderFixture(t *testing.T) *notificationSenderFixture {
	t.Helper()

	f := &notificationSenderFixture{
		repo: &fakeNotificationRepoClaim{},
		now:  time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC),
	}
	f.sender = NewNotificationSender(f.repo, slog.New(slog.NewTextHandler(io.Discard, nil)))
	f.sender.now = func() time.Time { return f.now }
	return f
}

func notificationTask(t *testing.T, outboxID int64, recipient int, payload model.OutboxPayload) *asynq.Task {
	t.Helper()

	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal outbox payload: %v", err)
	}
	job, err := json.Marshal(model.NotificationJob{
		OutboxID:    outboxID,
		EventType:   payload.Event,
		Payload:     raw,
		RecipientID: recipient,
	})
	if err != nil {
		t.Fatalf("marshal job: %v", err)
	}
	return asynq.NewTask(model.TaskSendNotification, job)
}

func TestNotificationSenderTulisNotifikasiPerPenerima(t *testing.T) {
	f := newNotificationSenderFixture(t)
	task := notificationTask(t, 7, 12, model.OutboxPayload{
		Event:      model.EventTicketCreated,
		TicketID:   41,
		TicketCode: "TKT-0041",
	})

	if err := f.sender.HandleSend(context.Background(), task); err != nil {
		t.Fatalf("HandleSend gagal: %v", err)
	}
	if len(f.repo.claimed) != 1 {
		t.Fatalf("claim = %d, ingin 1", len(f.repo.claimed))
	}

	got := f.repo.claimed[0]
	if got.OutboxID != 7 || got.UserID != 12 {
		t.Fatalf("notifikasi = %+v", got)
	}
	if got.TicketID == nil || *got.TicketID != 41 {
		t.Fatalf("ticket_id = %v, ingin 41", got.TicketID)
	}
	if got.Title != "Tiket baru masuk" {
		t.Fatalf("judul = %q", got.Title)
	}
	if want := "Tiket TKT-0041 telah dibuat dan menunggu penanganan."; got.Body != want {
		t.Fatalf("isi = %q, ingin %q", got.Body, want)
	}
	if !got.CreatedAt.Equal(f.now) {
		t.Fatalf("created_at = %v, ingin %v", got.CreatedAt, f.now)
	}
}

func TestNotificationSenderDuplikatClaimTidakGagal(t *testing.T) {
	f := newNotificationSenderFixture(t)
	f.repo.claim = func(_ context.Context, _ model.Notification) (bool, error) {
		return false, nil
	}

	err := f.sender.HandleSend(context.Background(), notificationTask(t, 7, 12, model.OutboxPayload{
		Event:    model.EventTicketCreated,
		TicketID: 41,
	}))
	if err != nil {
		t.Fatalf("duplikat tidak boleh gagal: %v", err)
	}
}

func TestNotificationSenderClaimErrorDikembalikan(t *testing.T) {
	f := newNotificationSenderFixture(t)
	boom := errors.New("database mati")
	f.repo.claim = func(_ context.Context, _ model.Notification) (bool, error) {
		return false, boom
	}

	if err := f.sender.HandleSend(context.Background(), notificationTask(t, 7, 12, model.OutboxPayload{
		Event: model.EventTicketCreated,
	})); !errors.Is(err, boom) {
		t.Fatalf("error = %v, ingin %v", err, boom)
	}
}

func TestNotificationSenderPayloadJobRusakStopRetry(t *testing.T) {
	f := newNotificationSenderFixture(t)
	task := asynq.NewTask(model.TaskSendNotification, []byte(`{"bukan":"job"}`))

	err := f.sender.HandleSend(context.Background(), task)
	if err == nil || !errors.Is(err, asynq.SkipRetry) {
		t.Fatalf("error = %v, ingin mengandung SkipRetry", err)
	}
}

func TestNotificationSenderPayloadOutboxRusakStopRetry(t *testing.T) {
	f := newNotificationSenderFixture(t)
	// job valid, payload outbox tidak bisa diurai -> permanent failure.
	rawJob, _ := json.Marshal(model.NotificationJob{
		OutboxID:    7,
		EventType:   model.EventTicketCreated,
		Payload:     json.RawMessage(`{"recipient_ids": "bukan array"}`),
		RecipientID: 12,
	})
	task := asynq.NewTask(model.TaskSendNotification, rawJob)

	err := f.sender.HandleSend(context.Background(), task)
	if err == nil || !errors.Is(err, asynq.SkipRetry) {
		t.Fatalf("error = %v, ingin mengandung SkipRetry", err)
	}
}

func TestComposeNotificationSemuaJenisEvent(t *testing.T) {
	cases := []struct {
		event     string
		payload   model.OutboxPayload
		wantTitle string
		wantBody  string
	}{
		{
			event:     model.EventTicketAssigned,
			payload:   model.OutboxPayload{TicketID: 1, TicketCode: "TKT-0001"},
			wantTitle: "Tiket ditugaskan kepada Anda",
			wantBody:  "Tiket TKT-0001 ditugaskan untuk Anda tangani.",
		},
		{
			event:     model.EventTicketStatusChanged,
			payload:   model.OutboxPayload{TicketID: 1, TicketCode: "TKT-0001", Status: model.TicketStatusInProgress},
			wantTitle: "Status tiket berubah",
			wantBody:  "Tiket TKT-0001 sekarang berstatus " + string(model.TicketStatusInProgress) + ".",
		},
		{
			event:     model.EventTicketMessage,
			payload:   model.OutboxPayload{TicketID: 1, TicketCode: "TKT-0001"},
			wantTitle: "Pesan baru pada tiket",
			wantBody:  "Ada pesan baru pada tiket TKT-0001.",
		},
		{
			event:     model.EventTicketEscalated,
			payload:   model.OutboxPayload{TicketID: 1, TicketCode: "TKT-0001", FromPriority: model.PriorityNormal, ToPriority: model.PriorityHigh},
			wantTitle: "Tiket dieskalasi",
			wantBody:  "Tiket TKT-0001 dieskalasi dari " + string(model.PriorityNormal) + " ke " + string(model.PriorityHigh) + ".",
		},
		{
			// TicketCode kosong -> fallback ke nomor tiket.
			event:     model.EventTicketCreated,
			payload:   model.OutboxPayload{TicketID: 99},
			wantTitle: "Tiket baru masuk",
			wantBody:  "Tiket #99 telah dibuat dan menunggu penanganan.",
		},
		{
			// Event tak dikenal -> teks umum.
			event:     "ticket.whatever",
			payload:   model.OutboxPayload{TicketID: 9, TicketCode: "TKT-0009"},
			wantTitle: "Pembaruan tiket",
			wantBody:  "Ada pembaruan pada tiket TKT-0009.",
		},
	}

	for _, c := range cases {
		t.Run(c.event, func(t *testing.T) {
			title, body := composeNotification(c.event, c.payload)
			if title != c.wantTitle {
				t.Fatalf("judul = %q, ingin %q", title, c.wantTitle)
			}
			if body != c.wantBody {
				t.Fatalf("isi = %q, ingin %q", body, c.wantBody)
			}
		})
	}
}
