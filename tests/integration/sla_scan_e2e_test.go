//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/app/repository"
	"github.com/vyerru/lapor-kampus/app/service"
)

// TestSLAScanE2E_RantaiEskalasiOtomatisSampaiNotifikasi menyusur rantai
// produksi utuh tanpa Redis: task `sla:scan` (HandleScan) menulis eskalasi
// otomatis + outbox, relay mem-fan-out baris outbox menjadi task
// `notification:send` per penerima, dan handler notifikasi mencatatnya di
// tabel notifications. Rakitan service mengikuti worker.go.
func TestSLAScanE2E_RantaiEskalasiOtomatisSampaiNotifikasi(t *testing.T) {
	pool := setupEscalationPool(t)
	seedNotificationSchema(t, pool)
	ctx := context.Background()
	logger := slaScanLogger()

	// --- Skenario 1: seed empat peran + satu tiket ASSIGNED lewat SLA ---
	mahasiswa := seedTestUser(t, pool, "mhs.sla", model.RoleMahasiswa, true)
	agen := seedTestUser(t, pool, "agen.sla", model.RoleAgen, true)
	supervisor := seedTestUser(t, pool, "sup.sla", model.RoleSupervisor, true)
	admin := seedTestUser(t, pool, "adm.sla", model.RoleAdmin, true)
	category := seedTestCategory(t, pool, "SLA Scan")
	ticket := slaScanSeedTicketAssignedOverdue(t, pool, mahasiswa.ID, category.ID, agen.ID)

	// --- Rakitan service persis worker.go ---
	_, svc := slaScanService(pool, logger)
	fake := &slaScanFakeEnqueuer{}
	relay := service.NewOutboxRelay(repository.NewOutboxRelayRepository(pool), fake, logger)
	sender := service.NewNotificationSender(repository.NewNotificationRepository(pool), logger)

	// --- Skenario 2: HandleScan pertama memicu eskalasi otomatis ---
	if err := svc.HandleScan(ctx, asynq.NewTask(model.TaskScanSLA, nil)); err != nil {
		t.Fatalf("HandleScan pertama gagal: %v", err)
	}
	// Kontrak penerima: assignee SEBELUM reassignment (agen yang pekerjaannya
	// diambil alih) + seluruh supervisor + seluruh admin. Agen lama tetap
	// menerima notifikasi eskalasi meskipun assignee tiket sudah pindah.
	slaScanAssertAutoEscalation(t, pool, ticket.ID, supervisor.ID,
		[]int{agen.ID, supervisor.ID, admin.ID})

	// --- Skenario 3: relay mem-fan-out satu task per penerima ---
	if err := relay.RunOnce(ctx); err != nil {
		t.Fatalf("relay RunOnce gagal: %v", err)
	}
	outboxID := slaScanOutboxIDForTicket(t, pool, ticket.ID)
	slaScanAssertEnqueuedTasks(t, fake, outboxID, 3)

	// --- Skenario 4: HandleSend per task mencatat notifikasi ---
	for i, task := range fake.tasks {
		if err := sender.HandleSend(ctx, task); err != nil {
			t.Fatalf("HandleSend %s gagal: %v", slaScanTaskID(t, fake.optsIn[i]), err)
		}
	}
	slaScanAssertNotifications(t, pool, ticket.ID, outboxID,
		[]int{agen.ID, supervisor.ID, admin.ID})

	// --- Skenario 5: HandleSend ulang tetap idempoten ---
	for i, task := range fake.tasks {
		if err := sender.HandleSend(ctx, task); err != nil {
			t.Fatalf("HandleSend ulang %s gagal: %v", slaScanTaskID(t, fake.optsIn[i]), err)
		}
	}
	slaScanAssertNotificationCount(t, pool, 3)

	// --- Skenario 6: HandleScan kedua tidak menambah apa pun (cooldown) ---
	if err := svc.HandleScan(ctx, asynq.NewTask(model.TaskScanSLA, nil)); err != nil {
		t.Fatalf("HandleScan kedua gagal: %v", err)
	}
	slaScanAssertStillOneEscalation(t, pool, ticket.ID)

	// --- Skenario 7: tiket RESOLVED lewat SLA tidak ikut discan ---
	resolved := seedEscalationTicket(t, pool, mahasiswa.ID, category.ID,
		model.TicketStatusResolved, time.Now())
	if _, err := pool.Exec(ctx, `UPDATE tickets SET due_at = $2 WHERE id = $1`,
		resolved.ID, time.Now().Add(-2*time.Hour).UTC()); err != nil {
		t.Fatalf("memaksa due_at tiket selesai gagal: %v", err)
	}
	if err := svc.HandleScan(ctx, asynq.NewTask(model.TaskScanSLA, nil)); err != nil {
		t.Fatalf("HandleScan ketiga gagal: %v", err)
	}
	slaScanAssertNoEscalationFor(t, pool, resolved.ID)
}

// slaScanLogger mengembalikan logger pembuangan agar output test bersih.
func slaScanLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// slaScanService merakit TxManager + EscalationService persis rakitan
// worker.go sehingga jalur transaksi produksi ikut teruji.
func slaScanService(pool *pgxpool.Pool, logger *slog.Logger) (service.TicketTxRunner, *service.EscalationService) {
	txManager := repository.NewTxManager(pool)
	runTx := func(fnCtx context.Context, fn func(service.TicketTxRepos) error) error {
		return txManager.WithTx(fnCtx, func(tx pgx.Tx) error {
			return fn(service.TicketTxRepos{
				Tickets:     repository.NewTicketRepository(tx),
				Events:      repository.NewTicketEventRepository(tx),
				Outbox:      repository.NewTicketOutboxRepository(tx),
				Escalations: repository.NewEscalationRepository(tx),
			})
		})
	}
	svc := service.NewEscalationService(
		runTx,
		repository.NewEscalationRepository(pool),
		repository.NewRecipientRepository(pool),
		logger,
	)
	return runTx, svc
}

// slaScanFakeEnqueuer adalah TaskEnqueuer tanpa Redis: menangkap task hasil
// fan-out relay beserta Option-nya (TaskID, queue) untuk diperiksa test.
type slaScanFakeEnqueuer struct {
	tasks  []*asynq.Task
	optsIn [][]asynq.Option
}

func (f *slaScanFakeEnqueuer) Enqueue(task *asynq.Task, opts ...asynq.Option) (*asynq.TaskInfo, error) {
	f.tasks = append(f.tasks, task)
	f.optsIn = append(f.optsIn, opts)
	return &asynq.TaskInfo{}, nil
}

// slaScanTaskID mengekstrak TaskID dari Option yang diberikan relay
// (pola `notification:send:<outboxID>:<recipientID>`).
func slaScanTaskID(t *testing.T, opts []asynq.Option) string {
	t.Helper()
	for _, opt := range opts {
		if opt.Type() == asynq.TaskIDOpt {
			if id, ok := opt.Value().(string); ok {
				return id
			}
		}
	}
	t.Fatal("Option TaskID tidak ditemukan pada task relay")
	return ""
}

// slaScanSeedTicketAssignedOverdue membuat tiket ASSIGNED kepegemilikan agen
// dengan due_at dua jam silam, siap ditangkap pemantau SLA.
func slaScanSeedTicketAssignedOverdue(
	t *testing.T,
	pool *pgxpool.Pool,
	requesterID, categoryID, assigneeID int,
) model.Ticket {
	t.Helper()
	ticket := seedEscalationTicket(t, pool, requesterID, categoryID,
		model.TicketStatusAssigned, time.Now().Add(-2*time.Hour))
	if _, err := pool.Exec(context.Background(),
		`UPDATE tickets SET assignee_id = $2 WHERE id = $1`, ticket.ID, assigneeID); err != nil {
		t.Fatalf("menetapkan assignee tiket SLA gagal: %v", err)
	}
	return ticket
}

// slaScanOutboxIDForTicket membaca outbox_id event eskalasi satu tiket.
func slaScanOutboxIDForTicket(t *testing.T, pool *pgxpool.Pool, ticketID int) int64 {
	t.Helper()
	var id int64
	err := pool.QueryRow(context.Background(),
		`SELECT id FROM ticket_outbox WHERE ticket_id = $1 AND event = $2 ORDER BY id`,
		ticketID, model.EventTicketEscalated).Scan(&id)
	if err != nil {
		t.Fatalf("membaca outbox eskalasi tiket %d gagal: %v", ticketID, err)
	}
	return id
}

// slaScanAssertAutoEscalation memverifikasi seluruh efek HandleScan pertama:
// prioritas naik, assignee jadi supervisor, riwayat oleh sistem (tanpa
// user), satu baris outbox, dan payload berisi penerima yang diharapkan
// tanpa duplikat.
func slaScanAssertAutoEscalation(
	t *testing.T,
	pool *pgxpool.Pool,
	ticketID, supervisorID int,
	expectedRecipients []int,
) {
	t.Helper()
	ctx := context.Background()

	updated, err := repository.NewTicketRepository(pool).FindByID(ctx, ticketID)
	if err != nil {
		t.Fatalf("membaca tiket setelah scan gagal: %v", err)
	}
	if updated.Priority != model.PriorityHigh {
		t.Fatalf("prioritas = %s, ingin HIGH", updated.Priority)
	}
	if updated.AssigneeID == nil || *updated.AssigneeID != supervisorID {
		t.Fatalf("assignee = %v, ingin supervisor %d", updated.AssigneeID, supervisorID)
	}

	var (
		escalations int
		escalatedBy *int
		reason      string
	)
	err = pool.QueryRow(ctx, `
		SELECT COUNT(*), MAX(escalated_by), MAX(reason)
		FROM ticket_escalations WHERE ticket_id = $1`, ticketID).
		Scan(&escalations, &escalatedBy, &reason)
	if err != nil {
		t.Fatalf("membaca ticket_escalations gagal: %v", err)
	}
	if escalations != 1 {
		t.Fatalf("catatan eskalasi = %d, ingin 1", escalations)
	}
	if escalatedBy != nil {
		t.Fatalf("eskalasi otomatis harus tanpa user (escalated_by IS NULL), dapat %d", *escalatedBy)
	}
	if reason == "" {
		t.Fatal("reason eskalasi kosong, ingin pola 'SLA terlampaui...'")
	}

	var outboxCount int
	err = pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM ticket_outbox WHERE ticket_id = $1 AND event = $2`,
		ticketID, model.EventTicketEscalated).Scan(&outboxCount)
	if err != nil {
		t.Fatalf("menghitung outbox gagal: %v", err)
	}
	if outboxCount != 1 {
		t.Fatalf("outbox %s = %d, ingin 1", model.EventTicketEscalated, outboxCount)
	}

	var rawPayload []byte
	err = pool.QueryRow(ctx,
		`SELECT payload FROM ticket_outbox WHERE ticket_id = $1 AND event = $2`,
		ticketID, model.EventTicketEscalated).Scan(&rawPayload)
	if err != nil {
		t.Fatalf("membaca payload outbox gagal: %v", err)
	}
	var payload model.OutboxPayload
	if err := json.Unmarshal(rawPayload, &payload); err != nil {
		t.Fatalf("payload outbox bukan JSON: %v", err)
	}
	if payload.ActorID != 0 {
		t.Fatalf("actor outbox = %d, ingin 0 (sistem)", payload.ActorID)
	}
	if payload.TicketID != ticketID {
		t.Fatalf("ticket outbox = %d, ingin %d", payload.TicketID, ticketID)
	}
	got := append([]int{}, payload.RecipientIDs...)
	sort.Ints(got)
	want := append([]int{}, expectedRecipients...)
	sort.Ints(want)
	if len(got) != len(want) {
		t.Fatalf("recipient outbox = %v (total %d), ingin tepat %v",
			payload.RecipientIDs, len(got), want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("recipient outbox = %v, ingin %v", got, want)
		}
	}
}

// slaScanAssertEnqueuedTasks memastikan relay mem-fan-out tepat satu task
// per penerima dengan TaskID sesuai pola produksi
// `notification:send:<outboxID>:<recipientID>`.
func slaScanAssertEnqueuedTasks(t *testing.T, fake *slaScanFakeEnqueuer, outboxID int64, wantCount int) {
	t.Helper()

	if len(fake.tasks) != wantCount {
		t.Fatalf("task di-enqueue = %d, ingin %d", len(fake.tasks), wantCount)
	}

	seen := map[int]bool{}
	for i, task := range fake.tasks {
		if task.Type() != model.TaskSendNotification {
			t.Fatalf("jenis task = %q, ingin %q", task.Type(), model.TaskSendNotification)
		}
		taskID := slaScanTaskID(t, fake.optsIn[i])
		var job model.NotificationJob
		if err := json.Unmarshal(task.Payload(), &job); err != nil {
			t.Fatalf("payload task %s bukan job: %v", taskID, err)
		}
		if job.OutboxID != outboxID {
			t.Fatalf("outbox_id job = %d, ingin %d", job.OutboxID, outboxID)
		}
		wantTaskID := "notification:send:" + strconv.FormatInt(outboxID, 10) +
			":" + strconv.Itoa(job.RecipientID)
		if taskID != wantTaskID {
			t.Fatalf("TaskID = %q, ingin %q", taskID, wantTaskID)
		}
		if seen[job.RecipientID] {
			t.Fatalf("penerima %d muncul dua kali", job.RecipientID)
		}
		seen[job.RecipientID] = true
	}
}

// slaScanAssertNotifications memverifikasi tiap penerima mendapat satu
// notifikasi eskalasi dengan referensi outbox dan tiket yang benar.
func slaScanAssertNotifications(
	t *testing.T,
	pool *pgxpool.Pool,
	ticketID int,
	outboxID int64,
	recipientIDs []int,
) {
	t.Helper()
	ctx := context.Background()
	repo := repository.NewNotificationRepository(pool)

	for _, recipientID := range recipientIDs {
		items, _, err := repo.List(ctx, model.NotificationQuery{UserID: recipientID, Limit: 10})
		if err != nil {
			t.Fatalf("daftar notifikasi user %d gagal: %v", recipientID, err)
		}
		if len(items) != 1 {
			t.Fatalf("notifikasi user %d = %d baris, ingin 1", recipientID, len(items))
		}
		n := items[0]
		if n.OutboxID != outboxID {
			t.Fatalf("notifikasi user %d: outbox_id = %d, ingin %d", recipientID, n.OutboxID, outboxID)
		}
		if n.Type != model.EventTicketEscalated {
			t.Fatalf("notifikasi user %d: type = %q, ingin %q",
				recipientID, n.Type, model.EventTicketEscalated)
		}
		if n.TicketID == nil || *n.TicketID != ticketID {
			t.Fatalf("notifikasi user %d: ticket_id = %v, ingin %d",
				recipientID, n.TicketID, ticketID)
		}
	}
}

// slaScanAssertNotificationCount memastikan total baris notifications tidak
// bertambah setelah HandleSend dijalankan dua kali (idempoten).
func slaScanAssertNotificationCount(t *testing.T, pool *pgxpool.Pool, want int) {
	t.Helper()
	var count int
	if err := pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM notifications`).
		Scan(&count); err != nil {
		t.Fatalf("menghitung notifikasi gagal: %v", err)
	}
	if count != want {
		t.Fatalf("total notifikasi = %d, ingin %d", count, want)
	}
}

// slaScanAssertStillOneEscalation memverifikasi cooldown otomatis 24 jam:
// scan kedua tidak menambah riwayat, outbox, maupun mengubah prioritas.
func slaScanAssertStillOneEscalation(t *testing.T, pool *pgxpool.Pool, ticketID int) {
	t.Helper()
	ctx := context.Background()

	var escalations, outbox int
	err := pool.QueryRow(ctx, `
		SELECT
			(SELECT COUNT(*) FROM ticket_escalations WHERE ticket_id = $1),
			(SELECT COUNT(*) FROM ticket_outbox WHERE ticket_id = $1 AND event = $2)`,
		ticketID, model.EventTicketEscalated).Scan(&escalations, &outbox)
	if err != nil {
		t.Fatalf("menghitung ulang riwayat/outbox gagal: %v", err)
	}
	if escalations != 1 {
		t.Fatalf("riwayat eskalasi setelah scan kedua = %d, ingin tetap 1", escalations)
	}
	if outbox != 1 {
		t.Fatalf("outbox setelah scan kedua = %d, ingin tetap 1", outbox)
	}

	updated, err := repository.NewTicketRepository(pool).FindByID(ctx, ticketID)
	if err != nil {
		t.Fatalf("membaca tiket setelah scan kedua gagal: %v", err)
	}
	if updated.Priority != model.PriorityHigh {
		t.Fatalf("prioritas setelah scan kedua = %s, ingin tetap HIGH", updated.Priority)
	}
}

// slaScanAssertNoEscalationFor memastikan tiket RESOLVED lewat SLA tidak
// mendapat riwayat eskalasi maupun outbox eskalasi baru.
func slaScanAssertNoEscalationFor(t *testing.T, pool *pgxpool.Pool, ticketID int) {
	t.Helper()
	ctx := context.Background()

	var escalations, outbox int
	err := pool.QueryRow(ctx, `
		SELECT
			(SELECT COUNT(*) FROM ticket_escalations WHERE ticket_id = $1),
			(SELECT COUNT(*) FROM ticket_outbox WHERE ticket_id = $1 AND event = $2)`,
		ticketID, model.EventTicketEscalated).Scan(&escalations, &outbox)
	if err != nil {
		t.Fatalf("menghitung riwayat/outbox tiket selesai gagal: %v", err)
	}
	if escalations != 0 {
		t.Fatalf("tiket RESOLVED punya riwayat eskalasi %d, ingin 0", escalations)
	}
	if outbox != 0 {
		t.Fatalf("tiket RESOLVED punya outbox eskalasi %d, ingin 0", outbox)
	}
}
