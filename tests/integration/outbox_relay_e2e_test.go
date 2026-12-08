//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/app/repository"
	"github.com/vyerru/lapor-kampus/app/service"
	"github.com/vyerru/lapor-kampus/config"
)

// TestOutboxRelayPipelineNotifikasiE2E memverifikasi pipa produksi utuh:
// baris ticket_outbox diambil relay, di-fan-out menjadi satu task Asynq per
// penerima, diproses server Asynq sungguhan, lalu tercatat di tabel
// notifications.
//
// Uji dilewati kecuali PostgreSQL dan Redis tersedia. Jalankan dengan
// REQUIRE_REDIS=1 di CI atau lokal (REDIS_ADDR/REDIS_DB diarahkan ke Redis
// yang sudah jalan).
func TestOutboxRelayPipelineNotifikasiE2E(t *testing.T) {
	if os.Getenv("REQUIRE_REDIS") == "" {
		t.Skip("butuh Redis: jalankan dengan REQUIRE_REDIS=1")
	}

	pool := setupEscalationPool(t)
	seedNotificationSchema(t, pool)
	ctx := context.Background()

	// Data uji: satu tiket, satu baris outbox bertiga penerima.
	requester := seedTestUser(t, pool, "mhs.e2e", model.RoleMahasiswa, true)
	supervisor := seedTestUser(t, pool, "sup.e2e", model.RoleSupervisor, true)
	agent := seedTestUser(t, pool, "agen.e2e", model.RoleAgen, true)
	category := seedTestCategory(t, pool, "E2E Notifikasi")
	dueAt := time.Now().UTC().Add(48 * time.Hour)
	ticket := seedEscalationTicket(t, pool, requester.ID, category.ID, model.TicketStatusOpen, dueAt)

	// One outbox row with three recipients
	payload, err := json.Marshal(model.OutboxPayload{
		Event:        model.EventTicketCreated,
		TicketID:     ticket.ID,
		TicketCode:   "TKT-E2E-TEST",
		ActorID:      requester.ID,
		RecipientIDs: []int{supervisor.ID, agent.ID, requester.ID},
	})
	if err != nil {
		t.Fatalf("marshal payload gagal: %v", err)
	}

	outboxID := seedOutboxRowWithPayload(t, pool, ticket.ID, payload, nil)

	// Hubungkan ke Redis.
	client := asynq.NewClient(config.RedisOpt())
	defer client.Close()

	// Pastikan Redis benar-benar hidup sebelum lanjut. Daftar queue boleh
	// kosong (queue dibuat saat dipakai pertama kali) dan tetap dianggap sukses.
	insp := asynq.NewInspector(config.RedisOpt())
	defer insp.Close()
	if _, err := insp.Queues(); err != nil {
		t.Fatalf("Redis tidak tersedia untuk uji E2E: %v", err)
	}

	// Server Asynq sungguhan, disusun seperti di worker.go.
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	notificationRepo := repository.NewNotificationRepository(pool)
	sender := service.NewNotificationSender(notificationRepo, logger)

	mux := asynq.NewServeMux()
	mux.HandleFunc(model.TaskSendNotification, sender.HandleSend)

	srv := asynq.NewServer(config.RedisOpt(), asynq.Config{
		Concurrency: 1,
		Queues: map[string]int{
			model.QueueNotifications: 1,
		},
		ShutdownTimeout: 10 * time.Second,
		LogLevel:        asynq.ErrorLevel,
	})
	if err := srv.Start(mux); err != nil {
		t.Fatalf("gagal menyalakan Asynq server: %v", err)
	}
	defer srv.Shutdown()

	// Beri waktu server menyala sebelum relay menitipkan task.
	time.Sleep(200 * time.Millisecond)

	// Relay dengan komponen nyata: repository Postgres + client Asynq.
	relay := service.NewOutboxRelay(
		repository.NewOutboxRelayRepository(pool),
		client,
		logger,
	)

	// Satu putaran relay melakukan fan-out baris outbox menjadi task.
	if err := relay.RunOnce(ctx); err != nil {
		t.Fatalf("relay RunOnce gagal: %v", err)
	}

	// Tunggu server Asynq memproses seluruh task.
	deadline := time.Now().Add(15 * time.Second)
	var items []model.Notification
	for {
		items, _, err = notificationRepo.List(ctx, model.NotificationQuery{UserID: requester.ID, Limit: 50})
		if err == nil && len(items) >= 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("tenggat waktu habis: tidak ada notifikasi yang tercatat setelah relay")
		}
		time.Sleep(500 * time.Millisecond)
	}

	// Setiap penerima harus mendapat tepat satu notifikasi.
	for _, expectedID := range []int{supervisor.ID, agent.ID, requester.ID} {
		for _, n := range items {
			if n.UserID == expectedID {
				if n.OutboxID != outboxID {
					t.Fatalf("notifikasi user %d: OutboxID = %d, ingin %d", expectedID, n.OutboxID, outboxID)
				}
				if n.Type != model.EventTicketCreated {
					t.Fatalf("notifikasi user %d: Type = %q, ingin %q", expectedID, n.Type, model.EventTicketCreated)
				}
				if n.TicketID == nil || *n.TicketID != ticket.ID {
					t.Fatalf("notifikasi user %d: TicketID = %v, ingin %d", expectedID, n.TicketID, ticket.ID)
				}
				break
			}
		}
		// Konfirmasi baris user ini benar-benar ada di tabel.
		notifItems, _, err := notificationRepo.List(ctx, model.NotificationQuery{UserID: expectedID, Limit: 10})
		if err != nil {
			t.Fatalf("List untuk user %d gagal: %v", expectedID, err)
		}
		found := false
		for _, n := range notifItems {
			if n.OutboxID == outboxID && n.Type == model.EventTicketCreated {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("user %d tidak mendapat notifikasi dari outbox %d", expectedID, outboxID)
		}
	}

	// Baris outbox harus sudah ditandai processed.
	var processed bool
	if err := pool.QueryRow(ctx, `SELECT processed_at IS NOT NULL FROM ticket_outbox WHERE id = $1`, outboxID).Scan(&processed); err != nil {
		t.Fatalf("query status outbox gagal: %v", err)
	}
	if !processed {
		t.Fatal("outbox belum ditandai processed setelah relay")
	}
}

// seedOutboxRowWithPayload seperti seedOutboxRow, tetapi menerima payload
// buatan uji sehingga daftar penerima dan kode tiket bisa diatur penuh.
func seedOutboxRowWithPayload(
	t *testing.T,
	pool *pgxpool.Pool,
	ticketID int,
	rawPayload []byte,
	availableAt *time.Time,
) int64 {
	t.Helper()

	when := time.Now().UTC()
	if availableAt != nil {
		when = availableAt.UTC()
	}

	var id int64
	if err := pool.QueryRow(context.Background(), `
		INSERT INTO ticket_outbox (ticket_id, event, payload, attempts, available_at)
		VALUES ($1, $2, $3, 0, $4) RETURNING id
	`, ticketID, model.EventTicketCreated, rawPayload, when).Scan(&id); err != nil {
		t.Fatalf("seed outbox gagal: %v", err)
	}
	return id
}
