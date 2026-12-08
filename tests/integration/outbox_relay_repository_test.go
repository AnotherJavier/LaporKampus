//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/app/repository"
)

// seedOutboxRow menulis satu baris ticket_outbox milik tiket tertentu dan
// mengembalikan id-nya. availableAt nil berarti siap kirim sejak sekarang.
func seedOutboxRow(
	t *testing.T,
	pool *pgxpool.Pool,
	ticketID int,
	attempts int,
	availableAt *time.Time,
) int64 {
	t.Helper()

	payload, err := json.Marshal(model.OutboxPayload{
		Event:        model.EventTicketCreated,
		TicketID:     ticketID,
		RecipientIDs: []int{3},
	})
	if err != nil {
		t.Fatalf("marshal payload gagal: %v", err)
	}

	when := time.Now().UTC()
	if availableAt != nil {
		when = availableAt.UTC()
	}

	var id int64
	if err := pool.QueryRow(context.Background(), `
		INSERT INTO ticket_outbox (ticket_id, event, payload, attempts, available_at)
		VALUES ($1, $2, $3, $4, $5) RETURNING id
	`, ticketID, model.EventTicketCreated, payload, attempts, when).Scan(&id); err != nil {
		t.Fatalf("seed outbox gagal: %v", err)
	}
	return id
}

func TestOutboxRelayRepository_FetchPendingMenyewaLebihDariSatuKali(t *testing.T) {
	pool := setupEscalationPool(t)
	repo := repository.NewOutboxRelayRepository(pool)
	ctx := context.Background()

	requester := seedTestUser(t, pool, "mhs.outbox", model.RoleMahasiswa, true)
	category := seedTestCategory(t, pool, "Jaringan")
	ticket := seedEscalationTicket(t, pool, requester.ID, category.ID, model.TicketStatusOpen, time.Now().Add(24*time.Hour))

	seedOutboxRow(t, pool, ticket.ID, 0, nil)
	seedOutboxRow(t, pool, ticket.ID, 0, nil)
	// Masih berada di dalam sewa pemilik lain -> tidak boleh diambil.
	seedOutboxRow(t, pool, ticket.ID, 0, timePtr(time.Now().UTC().Add(time.Minute)))

	now := time.Now().UTC()
	events, err := repo.FetchPending(ctx, 10, now)
	if err != nil {
		t.Fatalf("FetchPending gagal: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("event = %d, ingin 2 (baris yang masih disewa tidak ikut)", len(events))
	}
	for _, event := range events {
		if !event.AvailableAt.Equal(now.Add(time.Minute)) {
			t.Fatalf("AvailableAt = %v, ingin akhir sewa %v", event.AvailableAt, now.Add(time.Minute))
		}
		if event.TicketID != ticket.ID {
			t.Fatalf("TicketID = %d, ingin %d", event.TicketID, ticket.ID)
		}
		if len(event.Payload) == 0 {
			t.Fatal("Payload kosong, ingin JSON asli dari baris")
		}
	}

	// Fetch kedua dengan now yang sama: baris yang baru saja diambil sudah
	// menyewa diri sendiri selama satu menit.
	again, err := repo.FetchPending(ctx, 10, now)
	if err != nil {
		t.Fatalf("FetchPending kedua gagal: %v", err)
	}
	if len(again) != 0 {
		t.Fatalf("pengambilan ulang = %d baris, ingin 0 (sewa mencegah dobel)", len(again))
	}
}

func TestOutboxRelayRepository_MarkProcessedMengakhiriBaris(t *testing.T) {
	pool := setupEscalationPool(t)
	repo := repository.NewOutboxRelayRepository(pool)
	ctx := context.Background()

	requester := seedTestUser(t, pool, "mhs.proses", model.RoleMahasiswa, true)
	category := seedTestCategory(t, pool, "Akademik")
	ticket := seedEscalationTicket(t, pool, requester.ID, category.ID, model.TicketStatusOpen, time.Now().Add(24*time.Hour))

	first := seedOutboxRow(t, pool, ticket.ID, 0, nil)
	second := seedOutboxRow(t, pool, ticket.ID, 0, nil)

	if err := repo.MarkProcessed(ctx, []int64{first, second}); err != nil {
		t.Fatalf("MarkProcessed gagal: %v", err)
	}

	// Sewa sudah lama habis, tetapi baris terproses tidak boleh muncul lagi.
	events, err := repo.FetchPending(ctx, 10, time.Now().UTC().Add(2*time.Hour))
	if err != nil {
		t.Fatalf("FetchPending gagal: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("baris terproses masih diambil: %d", len(events))
	}

	// Slice kosong adalah no-op, bukan error.
	if err := repo.MarkProcessed(ctx, nil); err != nil {
		t.Fatalf("MarkProcessed(nil) gagal: %v", err)
	}
}

func TestOutboxRelayRepository_RescheduleMenaikkanAttemptsDanDeadLetter(t *testing.T) {
	pool := setupEscalationPool(t)
	repo := repository.NewOutboxRelayRepository(pool)
	ctx := context.Background()

	requester := seedTestUser(t, pool, "mhs.jadwal", model.RoleMahasiswa, true)
	category := seedTestCategory(t, pool, "Umum")
	ticket := seedEscalationTicket(t, pool, requester.ID, category.ID, model.TicketStatusOpen, time.Now().Add(24*time.Hour))

	// Percobaan biasa: attempts naik, processed_at tetap NULL.
	retry := seedOutboxRow(t, pool, ticket.ID, 2, nil)
	backoffAt := time.Now().UTC().Add(10 * time.Minute)
	if err := repo.Reschedule(ctx, retry, backoffAt, false); err != nil {
		t.Fatalf("Reschedule gagal: %v", err)
	}

	var attempts int
	var availableAt time.Time
	var processedAt *time.Time
	if err := pool.QueryRow(ctx, `
		SELECT attempts, available_at, processed_at FROM ticket_outbox WHERE id = $1
	`, retry).Scan(&attempts, &availableAt, &processedAt); err != nil {
		t.Fatalf("baca baris retry gagal: %v", err)
	}
	if attempts != 3 {
		t.Fatalf("attempts = %d, ingin 3", attempts)
	}
	// pgx mengembalikan timestamptz di lokasi lokal pool dan PostgreSQL
	// menyimpan pecahan detik hanya sampai mikrodetik, jadi bandingkan
	// instannya dengan toleransi satu mikrodetik alih-alih kesetaraan ketat.
	if diff := availableAt.Sub(backoffAt); diff < -time.Microsecond || diff > time.Microsecond {
		t.Fatalf("available_at = %v, ingin %v (selisih %v)", availableAt, backoffAt, diff)
	}
	if processedAt != nil {
		t.Fatalf("processed_at = %v, ingin NULL untuk percobaan biasa", processedAt)
	}

	// Dead-letter: processed_at terisi sehingga baris tak pernah diambil lagi.
	dead := seedOutboxRow(t, pool, ticket.ID, 5, nil)
	if err := repo.Reschedule(ctx, dead, time.Now().UTC(), true); err != nil {
		t.Fatalf("Reschedule dead-letter gagal: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		SELECT attempts, processed_at FROM ticket_outbox WHERE id = $1
	`, dead).Scan(&attempts, &processedAt); err != nil {
		t.Fatalf("baca baris dead-letter gagal: %v", err)
	}
	if attempts != 6 {
		t.Fatalf("attempts = %d, ingin 6", attempts)
	}
	if processedAt == nil {
		t.Fatal("dead-letter harus mengisi processed_at")
	}

	events, err := repo.FetchPending(ctx, 10, time.Now().UTC().Add(24*time.Hour))
	if err != nil {
		t.Fatalf("FetchPending gagal: %v", err)
	}
	for _, event := range events {
		if event.ID == dead {
			t.Fatal("baris dead-letter tidak boleh diambil relay")
		}
	}
}

func timePtr(t time.Time) *time.Time { return &t }
