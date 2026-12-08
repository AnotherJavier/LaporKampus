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

// fakeOutboxRelayRepo mencatat pemanggilan relay ke repository tanpa database.
type fakeOutboxRelayRepo struct {
	events []model.OutboxEvent
	fetch  error
	mark   error
	resnow error

	fetchLimit  int
	fetchNow    time.Time
	processed   []int64
	reschedules []rescheduleCall
}

type rescheduleCall struct {
	id          int64
	availableAt time.Time
	deadLetter  bool
}

func (f *fakeOutboxRelayRepo) FetchPending(
	_ context.Context, limit int, now time.Time,
) ([]model.OutboxEvent, error) {
	f.fetchLimit = limit
	f.fetchNow = now
	if f.fetch != nil {
		return nil, f.fetch
	}
	return f.events, nil
}

func (f *fakeOutboxRelayRepo) MarkProcessed(_ context.Context, ids []int64) error {
	f.processed = append(f.processed, ids...)
	return f.mark
}

func (f *fakeOutboxRelayRepo) Reschedule(
	_ context.Context, id int64, availableAt time.Time, deadLetter bool,
) error {
	f.reschedules = append(f.reschedules, rescheduleCall{id, availableAt, deadLetter})
	return f.resnow
}

// enqueuedTask adalah satu task yang diterima fake enqueuer.
type enqueuedTask struct {
	kind   string
	queue  string
	taskID string
	job    model.NotificationJob
}

// fakeEnqueuer mencatat task dan dapat gagal pada penerima tertentu.
type fakeEnqueuer struct {
	tasks   []enqueuedTask
	failFor map[int]error
	failAll error
}

func (f *fakeEnqueuer) Enqueue(task *asynq.Task, opts ...asynq.Option) (*asynq.TaskInfo, error) {
	var job model.NotificationJob
	if err := json.Unmarshal(task.Payload(), &job); err != nil {
		return nil, err
	}

	// Relay melewatkan seluruh opsi lewat parameter variadic, jadi fake cukup
	// membacanya di sini; queue dan TaskID tidak bisa diakses lewat eksport
	// publik *asynq.Task.
	entry := enqueuedTask{kind: task.Type(), job: job}
	for _, opt := range opts {
		switch opt.Type() {
		case asynq.QueueOpt:
			entry.queue = opt.Value().(string)
		case asynq.TaskIDOpt:
			entry.taskID = opt.Value().(string)
		}
	}

	if f.failAll != nil {
		return nil, f.failAll
	}
	if err, ok := f.failFor[job.RecipientID]; ok {
		return nil, err
	}

	f.tasks = append(f.tasks, entry)
	return &asynq.TaskInfo{ID: entry.taskID}, nil
}

type relayFixture struct {
	repo     *fakeOutboxRelayRepo
	enqueuer *fakeEnqueuer
	relay    *OutboxRelay
	now      time.Time
}

func newRelayFixture(t *testing.T) *relayFixture {
	t.Helper()

	f := &relayFixture{
		repo:     &fakeOutboxRelayRepo{},
		enqueuer: &fakeEnqueuer{},
		now:      time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC),
	}
	f.relay = NewOutboxRelay(f.repo, f.enqueuer, slog.New(slog.NewTextHandler(io.Discard, nil)))
	f.relay.now = func() time.Time { return f.now }
	return f
}

func outboxEvent(t *testing.T, id int64, attempts int, recipients ...int) model.OutboxEvent {
	t.Helper()

	payload, err := json.Marshal(model.OutboxPayload{
		Event:        model.EventTicketCreated,
		TicketID:     int(id),
		TicketCode:   "TKT-0001",
		ActorID:      1,
		RecipientIDs: recipients,
		OccurredAt:   time.Date(2026, 12, 8, 8, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	return model.OutboxEvent{
		ID:        id,
		TicketID:  int(id),
		EventType: model.EventTicketCreated,
		Payload:   payload,
		Attempts:  attempts,
		CreatedAt: time.Date(2026, 12, 8, 8, 0, 0, 0, time.UTC),
	}
}

func TestOutboxRelayRunOnceMemprosesBatchDanMenandaiSelesai(t *testing.T) {
	f := newRelayFixture(t)
	f.repo.events = []model.OutboxEvent{outboxEvent(t, 1, 0, 10, 11)}

	if err := f.relay.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce gagal: %v", err)
	}

	if f.repo.fetchLimit != outboxRelayBatch {
		t.Fatalf("limit = %d, ingin %d", f.repo.fetchLimit, outboxRelayBatch)
	}
	if !f.repo.fetchNow.Equal(f.now) {
		t.Fatalf("now = %v, ingin %v", f.repo.fetchNow, f.now)
	}
	if len(f.repo.processed) != 1 || f.repo.processed[0] != 1 {
		t.Fatalf("processed = %v, ingin [1]", f.repo.processed)
	}
	if len(f.repo.reschedules) != 0 {
		t.Fatalf("tidak boleh ada reschedule, dapat %+v", f.repo.reschedules)
	}
	if len(f.enqueuer.tasks) != 2 {
		t.Fatalf("task = %d, ingin 2 (satu per penerima)", len(f.enqueuer.tasks))
	}
	for i, want := range []int{10, 11} {
		if f.enqueuer.tasks[i].job.RecipientID != want {
			t.Fatalf("penerima task %d = %d, ingin %d", i, f.enqueuer.tasks[i].job.RecipientID, want)
		}
	}
}

func TestOutboxRelayTaskIdempotenPerPenerima(t *testing.T) {
	f := newRelayFixture(t)
	f.repo.events = []model.OutboxEvent{outboxEvent(t, 42, 0, 10, 11)}

	if err := f.relay.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce gagal: %v", err)
	}

	want := []string{
		"notification:send:42:10",
		"notification:send:42:11",
	}
	seen := map[string]bool{}
	for i, task := range f.enqueuer.tasks {
		if task.kind != model.TaskSendNotification {
			t.Fatalf("jenis task = %q, ingin %q", task.kind, model.TaskSendNotification)
		}
		if task.queue != model.QueueNotifications {
			t.Fatalf("queue = %q, ingin %q", task.queue, model.QueueNotifications)
		}
		if task.taskID != want[i] {
			t.Fatalf("task id = %q, ingin %q", task.taskID, want[i])
		}
		if seen[task.taskID] {
			t.Fatalf("task id duplikat: %q", task.taskID)
		}
		seen[task.taskID] = true
	}
}

func TestOutboxRelayJobMeneruskanPayloadAsli(t *testing.T) {
	f := newRelayFixture(t)
	event := outboxEvent(t, 5, 0, 10)
	f.repo.events = []model.OutboxEvent{event}

	if err := f.relay.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce gagal: %v", err)
	}

	job := f.enqueuer.tasks[0].job
	if job.OutboxID != 5 || job.EventType != model.EventTicketCreated {
		t.Fatalf("job = %+v", job)
	}
	if string(job.Payload) != string(event.Payload) {
		t.Fatalf("payload worker tidak identik dengan outbox:\n%s\n%s", job.Payload, event.Payload)
	}
}

func TestOutboxRelayMembatasiPenerimaPadaBatchLimit(t *testing.T) {
	f := newRelayFixture(t)
	recipients := make([]int, recipientBatchLimit+10)
	for i := range recipients {
		recipients[i] = i + 1
	}
	f.repo.events = []model.OutboxEvent{outboxEvent(t, 9, 0, recipients...)}

	if err := f.relay.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce gagal: %v", err)
	}

	if len(f.enqueuer.tasks) != recipientBatchLimit {
		t.Fatalf("task = %d, ingin %d", len(f.enqueuer.tasks), recipientBatchLimit)
	}
	if len(f.repo.processed) != 1 {
		t.Fatalf("baris yang melebihi cap tetap harus ditandai selesai: %v", f.repo.processed)
	}
}

func TestOutboxRelayTanpaPenerimaLangsungSelesai(t *testing.T) {
	f := newRelayFixture(t)
	f.repo.events = []model.OutboxEvent{outboxEvent(t, 3, 0)}

	if err := f.relay.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce gagal: %v", err)
	}
	if len(f.enqueuer.tasks) != 0 {
		t.Fatalf("tidak boleh ada task tanpa penerima, dapat %d", len(f.enqueuer.tasks))
	}
	if len(f.repo.processed) != 1 {
		t.Fatalf("processed = %v, ingin [3]", f.repo.processed)
	}
}

func TestOutboxRelayBackoffNaikSesuaiAttempts(t *testing.T) {
	// Percobaan ke-1..ke-5 memakai seluruh nilai backoff; percobaan ke-6
	// sudah dead-letter (uji terpisah), sehingga selang 6 jam terpakai.
	want := []time.Duration{
		30 * time.Second,
		2 * time.Minute,
		10 * time.Minute,
		time.Hour,
		6 * time.Hour,
	}

	for attempt, delay := range want {
		t.Run(delay.String(), func(t *testing.T) {
			f := newRelayFixture(t)
			f.enqueuer.failAll = errors.New("redis mati")
			f.repo.events = []model.OutboxEvent{outboxEvent(t, 1, attempt, 10)}

			if err := f.relay.RunOnce(context.Background()); err != nil {
				t.Fatalf("RunOnce gagal: %v", err)
			}

			if len(f.repo.reschedules) != 1 {
				t.Fatalf("reschedule = %+v, ingin satu", f.repo.reschedules)
			}
			got := f.repo.reschedules[0]
			if got.deadLetter {
				t.Fatal("percobaan belum habis, bukan dead-letter")
			}
			if !got.availableAt.Equal(f.now.Add(delay)) {
				t.Fatalf("available_at = %v, ingin %v", got.availableAt, f.now.Add(delay))
			}
			if len(f.repo.processed) != 0 {
				t.Fatalf("baris gagal tidak boleh ditandai selesai: %v", f.repo.processed)
			}
		})
	}
}

func TestOutboxRelayPercobaanTerakhirMenjadiDeadLetter(t *testing.T) {
	f := newRelayFixture(t)
	f.enqueuer.failAll = errors.New("redis mati")
	// Attempts dari database adalah jumlah percobaan sebelumnya; 5 berarti ini
	// percobaan ke-6 dan seluruh backoff sudah terpakai, jadi dead-letter.
	f.repo.events = []model.OutboxEvent{outboxEvent(t, 7, outboxMaxAttempts-1, 10)}

	if err := f.relay.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce gagal: %v", err)
	}

	if len(f.repo.reschedules) != 1 {
		t.Fatalf("reschedule = %+v, ingin satu", f.repo.reschedules)
	}
	got := f.repo.reschedules[0]
	if !got.deadLetter {
		t.Fatal("percobaan terakhir harus dead-letter")
	}
	if !got.availableAt.Equal(f.now) {
		t.Fatalf("dead-letter available_at = %v, ingin %v (sekarang)", got.availableAt, f.now)
	}
}

func TestOutboxRelayKegagalanSebagianHanyaMenandaiYangSukses(t *testing.T) {
	f := newRelayFixture(t)
	f.enqueuer.failFor = map[int]error{11: errors.New("redis timeout")}
	f.repo.events = []model.OutboxEvent{
		outboxEvent(t, 1, 0, 10, 11),
		outboxEvent(t, 2, 0, 20),
	}

	if err := f.relay.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce gagal: %v", err)
	}

	if len(f.repo.processed) != 1 || f.repo.processed[0] != 2 {
		t.Fatalf("processed = %v, ingin hanya [2] (baris 1 masih punya penerima gagal)", f.repo.processed)
	}
	if len(f.repo.reschedules) != 1 || f.repo.reschedules[0].id != 1 {
		t.Fatalf("reschedule = %+v, ingin hanya baris 1", f.repo.reschedules)
	}
	// Penerima 10 yang sudah sukses tidak dikirim ulang: job berikutnya hanya 11.
	for _, task := range f.enqueuer.tasks {
		if task.job.RecipientID == 11 {
			t.Fatal("penerima gagal tidak boleh tercatat sukses")
		}
	}
}

func TestOutboxRelayKonflikTaskIDDianggapSukses(t *testing.T) {
	for name, conflict := range map[string]error{
		"task id":   asynq.ErrTaskIDConflict,
		"duplikat":  asynq.ErrDuplicateTask,
		"dibungkus": &wrappedError{asynq.ErrTaskIDConflict},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRelayFixture(t)
			f.enqueuer.failAll = conflict
			f.repo.events = []model.OutboxEvent{outboxEvent(t, 1, 0, 10)}

			if err := f.relay.RunOnce(context.Background()); err != nil {
				t.Fatalf("RunOnce gagal: %v", err)
			}
			if len(f.repo.processed) != 1 {
				t.Fatalf("konflik task id harus dianggap sukses: processed = %v", f.repo.processed)
			}
			if len(f.repo.reschedules) != 0 {
				t.Fatalf("konflik task id tidak boleh reschedule: %+v", f.repo.reschedules)
			}
		})
	}
}

type wrappedError struct{ inner error }

func (e *wrappedError) Error() string { return "bungkus: " + e.inner.Error() }
func (e *wrappedError) Unwrap() error { return e.inner }

func TestOutboxRelayPayloadRusakLangsungDeadLetter(t *testing.T) {
	f := newRelayFixture(t)
	f.repo.events = []model.OutboxEvent{{
		ID:        4,
		EventType: model.EventTicketCreated,
		Payload:   json.RawMessage(`{"recipient_ids": "bukan array"}`),
	}}

	if err := f.relay.RunOnce(context.Background()); err != nil {
		t.Fatalf("payload rusak bukan kegagalan putaran: %v", err)
	}

	if len(f.repo.reschedules) != 1 {
		t.Fatalf("reschedule = %+v, ingin satu", f.repo.reschedules)
	}
	if !f.repo.reschedules[0].deadLetter {
		t.Fatal("payload rusak tidak membaik saat diulang, harus dead-letter")
	}
	if len(f.enqueuer.tasks) != 0 {
		t.Fatalf("tidak boleh ada task dari payload rusak: %d", len(f.enqueuer.tasks))
	}
}

func TestOutboxRelayFetchErrorDikembalikan(t *testing.T) {
	f := newRelayFixture(t)
	f.repo.fetch = errors.New("database mati")

	if err := f.relay.RunOnce(context.Background()); err == nil {
		t.Fatal("error FetchPending harus diteruskan")
	}
}

func TestOutboxRelayMarkProcessedErrorDikembalikan(t *testing.T) {
	f := newRelayFixture(t)
	f.repo.events = []model.OutboxEvent{outboxEvent(t, 1, 0, 10)}
	f.repo.mark = errors.New("database mati")

	if err := f.relay.RunOnce(context.Background()); err == nil {
		t.Fatal("error MarkProcessed harus diteruskan")
	}
}

func TestOutboxRelayRescheduleGagalTidakMenghentikanBarisLain(t *testing.T) {
	f := newRelayFixture(t)
	f.enqueuer.failFor = map[int]error{10: errors.New("redis timeout")}
	f.repo.resnow = errors.New("database mati")
	f.repo.events = []model.OutboxEvent{
		outboxEvent(t, 1, 0, 10),
		outboxEvent(t, 2, 0, 20),
	}

	if err := f.relay.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce gagal: %v", err)
	}
	if len(f.repo.processed) != 1 || f.repo.processed[0] != 2 {
		t.Fatalf("baris 2 tetap harus diproses, processed = %v", f.repo.processed)
	}
}
