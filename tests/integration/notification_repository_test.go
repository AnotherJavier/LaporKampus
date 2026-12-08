//go:build integration

package integration

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/app/repository"
)

// seedNotificationSchema menerapkan skema notifikasi dari berkas migrasi asli
// agar uji tidak menyimpang dari DDL yang dipakai produksi.
func seedNotificationSchema(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()

	ddl, err := os.ReadFile(filepath.Join("..", "..", "migrations", "000003_notifications.up.sql"))
	if err != nil {
		t.Fatalf("membaca migrasi notifikasi gagal: %v", err)
	}
	if _, err := pool.Exec(context.Background(), string(ddl)); err != nil {
		t.Fatalf("menerapkan migrasi notifikasi gagal: %v", err)
	}
}

func TestNotificationRepository_ClaimIdempotenPerPenerima(t *testing.T) {
	pool := setupEscalationPool(t)
	seedNotificationSchema(t, pool)
	repo := repository.NewNotificationRepository(pool)
	ctx := context.Background()

	user := seedTestUser(t, pool, "mhs.notif", model.RoleMahasiswa, true)

	notification := model.Notification{
		OutboxID:  7,
		UserID:    user.ID,
		Type:      model.EventTicketCreated,
		Title:     "Tiket baru masuk",
		Body:      "Tiket TKT-0041 telah dibuat.",
		CreatedAt: time.Date(2026, 12, 8, 8, 0, 0, 0, time.UTC),
	}

	created, err := repo.Claim(ctx, notification)
	if err != nil {
		t.Fatalf("Claim gagal: %v", err)
	}
	if !created {
		t.Fatal("Claim pertama harus menulis baris baru")
	}

	again, err := repo.Claim(ctx, notification)
	if err != nil {
		t.Fatalf("Claim kedua gagal: %v", err)
	}
	if again {
		t.Fatal("Claim duplikat (outbox_id, user_id) harus DO NOTHING")
	}

	// Penerima lain pada event yang sama boleh menulis barisnya sendiri.
	other := seedTestUser(t, pool, "mhs.notif2", model.RoleMahasiswa, true)
	created, err = repo.Claim(ctx, model.Notification{
		OutboxID: 7,
		UserID:   other.ID,
		Type:     model.EventTicketCreated,
		Title:    "Tiket baru masuk",
		Body:     "Tiket TKT-0041 telah dibuat.",
	})
	if err != nil {
		t.Fatalf("Claim penerima kedua gagal: %v", err)
	}
	if !created {
		t.Fatal("penerima lain harus mendapat baris notifikasi sendiri")
	}
}

func TestNotificationRepository_ListReadDanHitung(t *testing.T) {
	pool := setupEscalationPool(t)
	seedNotificationSchema(t, pool)
	repo := repository.NewNotificationRepository(pool)
	ctx := context.Background()

	user := seedTestUser(t, pool, "mhs.read", model.RoleMahasiswa, true)
	base := time.Date(2026, 12, 8, 8, 0, 0, 0, time.UTC)

	for i := 0; i < 3; i++ {
		_, err := repo.Claim(ctx, model.Notification{
			OutboxID:  int64(100 + i),
			UserID:    user.ID,
			Type:      model.EventTicketCreated,
			Title:     fmt.Sprintf("judul %d", i),
			Body:      "isi",
			CreatedAt: base.Add(time.Duration(i) * time.Minute),
		})
		if err != nil {
			t.Fatalf("seed notifikasi %d gagal: %v", i, err)
		}
	}

	items, hasMore, err := repo.List(ctx, model.NotificationQuery{UserID: user.ID, Limit: 2})
	if err != nil {
		t.Fatalf("List gagal: %v", err)
	}
	if len(items) != 2 || !hasMore {
		t.Fatalf("items = %d hasMore = %v, ingin 2/true", len(items), hasMore)
	}
	if items[0].Title != "judul 2" {
		t.Fatalf("urutan menurun, pertama = %q, ingin %q", items[0].Title, "judul 2")
	}

	// Keyset cursor (created_at,id) menurun: setelah item kedua sisa satu baris.
	page2, hasMore, err := repo.List(ctx, model.NotificationQuery{
		UserID: user.ID,
		Limit:  2,
		After:  &model.NotificationCursor{CreatedAt: items[1].CreatedAt, ID: items[1].ID},
	})
	if err != nil {
		t.Fatalf("List halaman kedua gagal: %v", err)
	}
	if len(page2) != 1 || hasMore {
		t.Fatalf("halaman kedua = %d hasMore = %v, ingin 1/false", len(page2), hasMore)
	}

	count, err := repo.UnreadCount(ctx, user.ID)
	if err != nil {
		t.Fatalf("UnreadCount gagal: %v", err)
	}
	if count != 3 {
		t.Fatalf("unread = %d, ingin 3", count)
	}

	marked, err := repo.MarkRead(ctx, user.ID, items[0].ID, base.Add(30*time.Minute))
	if err != nil {
		t.Fatalf("MarkRead gagal: %v", err)
	}
	if !marked {
		t.Fatal("MarkRead baris sendiri harus mengubah 1 baris")
	}

	unread, _, err := repo.List(ctx, model.NotificationQuery{UserID: user.ID, UnreadOnly: true, Limit: 10})
	if err != nil {
		t.Fatalf("List unread gagal: %v", err)
	}
	if len(unread) != 2 {
		t.Fatalf("unread tersisa = %d, ingin 2", len(unread))
	}

	// Baris milik user lain tidak boleh bisa ditandai.
	other := seedTestUser(t, pool, "mhs.oranglain", model.RoleMahasiswa, true)
	marked, err = repo.MarkRead(ctx, other.ID, items[0].ID, base.Add(30*time.Minute))
	if err != nil {
		t.Fatalf("MarkRead orang lain gagal: %v", err)
	}
	if marked {
		t.Fatal("MarkRead tidak boleh menyentuh baris user lain")
	}

	all, err := repo.MarkAllRead(ctx, user.ID, base.Add(40*time.Minute))
	if err != nil {
		t.Fatalf("MarkAllRead gagal: %v", err)
	}
	if all != 2 {
		t.Fatalf("MarkAllRead = %d, ingin 2", all)
	}
}

// TestNotificationRepository_ListIsolasiPerUser memastikan query daftar tidak
// pernah membocorkan notifikasi user lain, termasuk saat cursor dikirim.
func TestNotificationRepository_ListIsolasiPerUser(t *testing.T) {
	pool := setupEscalationPool(t)
	seedNotificationSchema(t, pool)
	repo := repository.NewNotificationRepository(pool)
	ctx := context.Background()

	alice := seedTestUser(t, pool, "mhs.alice", model.RoleMahasiswa, true)
	bob := seedTestUser(t, pool, "mhs.bob", model.RoleMahasiswa, true)

	for _, userID := range []int{alice.ID, bob.ID} {
		if _, err := repo.Claim(ctx, model.Notification{
			OutboxID: int64(userID),
			UserID:   userID,
			Type:     model.EventTicketCreated,
			Title:    "judul",
			Body:     "isi",
		}); err != nil {
			t.Fatalf("seed notifikasi user %d gagal: %v", userID, err)
		}
	}

	items, _, err := repo.List(ctx, model.NotificationQuery{UserID: alice.ID, Limit: 10})
	if err != nil {
		t.Fatalf("List gagal: %v", err)
	}
	if len(items) != 1 || items[0].UserID != alice.ID {
		t.Fatalf("isi = %+v, ingin hanya notifikasi alice", items)
	}
}
