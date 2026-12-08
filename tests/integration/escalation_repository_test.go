//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/app/repository"
	"github.com/vyerru/lapor-kampus/config"
	"github.com/vyerru/lapor-kampus/database"
)

func setupEscalationPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	_ = godotenv.Load(filepath.Join("..", "..", ".env"))
	config.LoadEnv()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	pool, err := database.NewPool(ctx)
	if err != nil {
		t.Fatalf("gagal terhubung ke PostgreSQL untuk integration test: %v", err)
	}
	t.Cleanup(pool.Close)

	for _, file := range []string{
		"000001_init.up.sql",
		"000002_ticket_events.up.sql",
		"000004_ticket_escalations.up.sql",
		"000006_user_token_version.up.sql",
	} {
		ddl, err := os.ReadFile(filepath.Join("..", "..", "migrations", file))
		if err != nil {
			t.Fatalf("gagal membaca migrasi %s: %v", file, err)
		}
		if _, err := pool.Exec(ctx, string(ddl)); err != nil {
			t.Fatalf("gagal menerapkan migrasi %s: %v", file, err)
		}
	}

	resetEscalationTables(t, pool)
	t.Cleanup(func() { resetEscalationTables(t, pool) })

	return pool
}

func resetEscalationTables(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	const sqlReset = `
		TRUNCATE TABLE ticket_escalations, ticket_outbox, ticket_events, tickets,
		               categories, refresh_tokens, users
		RESTART IDENTITY CASCADE;
		ALTER SEQUENCE ticket_code_seq RESTART WITH 1;
	`
	if _, err := pool.Exec(ctx, sqlReset); err != nil {
		t.Fatalf("gagal membersihkan tabel eskalasi: %v", err)
	}
}

// seedEscalationTicket membuat tiket satu baris dengan nilai yang menentukan
// kelayakan eskalasi (status, due_at) sekaligus basis waktu.
func seedEscalationTicket(
	t *testing.T,
	pool *pgxpool.Pool,
	requesterID, categoryID int,
	status model.TicketStatus,
	dueAt time.Time,
) model.Ticket {
	t.Helper()
	ticketRepo := repository.NewTicketRepository(pool)
	ticket, err := ticketRepo.Create(context.Background(), model.Ticket{
		CategoryID:  categoryID,
		RequesterID: requesterID,
		Priority:    model.PriorityNormal,
		Status:      status,
		Subject:     "Kendala layanan",
		Description: "Tiket uji eskalasi",
		DueAt:       dueAt.UTC(),
	})
	if err != nil {
		t.Fatalf("seed tiket gagal: %v", err)
	}
	return ticket
}

func seedEscalation(t *testing.T, pool *pgxpool.Pool, ticketID int, createdAt time.Time) {
	t.Helper()
	repo := repository.NewEscalationRepository(pool)
	_, err := repo.Create(context.Background(), model.TicketEscalation{
		TicketID:     ticketID,
		Reason:       "seed riwayat eskalasi",
		FromPriority: model.PriorityNormal,
		ToPriority:   model.PriorityHigh,
		CreatedAt:    createdAt.UTC(),
	})
	if err != nil {
		t.Fatalf("seed eskalasi gagal: %v", err)
	}
}

func TestEscalationRepository_FindDueFiltersCooldownStatusAndLimit(t *testing.T) {
	pool := setupEscalationPool(t)
	repo := repository.NewEscalationRepository(pool)
	ctx := context.Background()

	requester := seedTestUser(t, pool, "mhs.due", model.RoleMahasiswa, true)
	category := seedTestCategory(t, pool, "Jaringan")
	now := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)

	// t1: terlambat satu jam, belum pernah dieskalasi -> layak.
	t1 := seedEscalationTicket(t, pool, requester.ID, category.ID, model.TicketStatusOpen, now.Add(-time.Hour))
	// t2: paling lama terlambat, eskalasi terakhir 25 jam lalu -> cooldown lewat.
	t2 := seedEscalationTicket(t, pool, requester.ID, category.ID, model.TicketStatusAssigned, now.Add(-2*time.Hour))
	seedEscalation(t, pool, t2.ID, now.Add(-25*time.Hour))
	// t3: terlambat, tetapi baru dieskalasi 2 jam lalu -> tertahan cooldown.
	t3 := seedEscalationTicket(t, pool, requester.ID, category.ID, model.TicketStatusInProgress, now.Add(-3*time.Hour))
	seedEscalation(t, pool, t3.ID, now.Add(-2*time.Hour))
	// t4: sudah selesai -> tidak pernah masuk pemindaian.
	seedEscalationTicket(t, pool, requester.ID, category.ID, model.TicketStatusResolved, now.Add(-4*time.Hour))
	// t5: belum lewat due_at.
	seedEscalationTicket(t, pool, requester.ID, category.ID, model.TicketStatusWaiting, now.Add(30*time.Minute))

	due, err := repo.FindDue(ctx, now, now.Add(-24*time.Hour), 100)
	if err != nil {
		t.Fatalf("FindDue gagal: %v", err)
	}
	if len(due) != 2 {
		t.Fatalf("tiket due = %d, ingin 2: %+v", len(due), due)
	}
	if due[0].ID != t2.ID || due[1].ID != t1.ID {
		t.Fatalf("urutan due = [%d %d], ingin [%d %d] (due_at terlama dulu)",
			due[0].ID, due[1].ID, t2.ID, t1.ID)
	}

	limited, err := repo.FindDue(ctx, now, now.Add(-24*time.Hour), 1)
	if err != nil {
		t.Fatalf("FindDue limit gagal: %v", err)
	}
	if len(limited) != 1 || limited[0].ID != t2.ID {
		t.Fatalf("FindDue limit = %+v, ingin hanya tiket %d", limited, t2.ID)
	}

	// lastEscalation tidak boleh mengotori tiket yang belum pernah dieskalasi.
	last, err := repo.LastEscalationAt(ctx, t1.ID)
	if err != nil {
		t.Fatalf("LastEscalationAt t1 gagal: %v", err)
	}
	if last != nil {
		t.Fatalf("LastEscalationAt tiket tanpa riwayat = %v, ingin nil", last)
	}
}

func TestEscalationRepository_LastEscalationAtMengambilYangTerakhir(t *testing.T) {
	pool := setupEscalationPool(t)
	repo := repository.NewEscalationRepository(pool)
	ctx := context.Background()

	requester := seedTestUser(t, pool, "mhs.last", model.RoleMahasiswa, true)
	category := seedTestCategory(t, pool, "Akademik")
	now := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	ticket := seedEscalationTicket(t, pool, requester.ID, category.ID, model.TicketStatusOpen, now)

	seedEscalation(t, pool, ticket.ID, now.Add(-48*time.Hour))
	newest := now.Add(-3 * time.Hour)
	seedEscalation(t, pool, ticket.ID, newest)

	last, err := repo.LastEscalationAt(ctx, ticket.ID)
	if err != nil {
		t.Fatalf("LastEscalationAt gagal: %v", err)
	}
	if last == nil || !last.Equal(newest) {
		t.Fatalf("LastEscalationAt = %v, ingin %v", last, newest)
	}

	missing, err := repo.LastEscalationAt(ctx, 999999)
	if err != nil {
		t.Fatalf("LastEscalationAt tiket tidak ada harus nil, dapat error: %v", err)
	}
	if missing != nil {
		t.Fatalf("LastEscalationAt tiket tidak ada = %v, ingin nil", missing)
	}
}

func TestEscalationRepository_FindLeastLoadedSupervisorTieBreakDanAktif(t *testing.T) {
	pool := setupEscalationPool(t)
	repo := repository.NewEscalationRepository(pool)
	ctx := context.Background()

	// Tidak ada supervisor sama sekali -> ErrNotFound.
	if _, err := repo.FindLeastLoadedSupervisor(ctx); !errors.Is(err, repository.ErrNotFound) {
		t.Fatalf("tanpa supervisor error = %v, ingin ErrNotFound", err)
	}

	requester := seedTestUser(t, pool, "mhs.load", model.RoleMahasiswa, true)
	category := seedTestCategory(t, pool, "Fasilitas")
	supLow := seedTestUser(t, pool, "sup.lowid", model.RoleSupervisor, true)
	supHigh := seedTestUser(t, pool, "sup.highid", model.RoleSupervisor, true)
	supBusy := seedTestUser(t, pool, "sup.busy", model.RoleSupervisor, true)
	seedTestUser(t, pool, "sup.inactive", model.RoleSupervisor, false)

	// Beban 0 untuk supLow dan supHigh -> tie-break id terkecil, yaitu supLow.
	// supBusy memegang dua tiket aktif, supHigh satu tiket agar tetap kalah
	// dari supLow pada hitungan pertama.
	ticketRepo := repository.NewTicketRepository(pool)
	dueAt := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC).Add(48 * time.Hour)
	for i, assignee := range []int{supBusy.ID, supBusy.ID, supHigh.ID} {
		_, err := ticketRepo.Create(ctx, model.Ticket{
			CategoryID:  category.ID,
			RequesterID: requester.ID,
			AssigneeID:  &assignee,
			Priority:    model.PriorityNormal,
			Status:      model.TicketStatusAssigned,
			Subject:     fmt.Sprintf("Tiket beban %d", i),
			Description: "Mengisi beban supervisor",
			DueAt:       dueAt,
		})
		if err != nil {
			t.Fatalf("seed tiket beban gagal: %v", err)
		}
	}

	chosen, err := repo.FindLeastLoadedSupervisor(ctx)
	if err != nil {
		t.Fatalf("FindLeastLoadedSupervisor gagal: %v", err)
	}
	if chosen != supLow.ID {
		t.Fatalf("supervisor terpilih = %d, ingin %d (id terkecil pada beban 0)", chosen, supLow.ID)
	}

	// Bila supLow dinonaktifkan, supHigh (beban 1) harus menang atas supBusy (2).
	userRepo := repository.NewUserRepository(pool)
	if _, err := userRepo.SetActive(ctx, supLow.ID, false); err != nil {
		t.Fatalf("menonaktifkan supervisor gagal: %v", err)
	}
	chosen, err = repo.FindLeastLoadedSupervisor(ctx)
	if err != nil {
		t.Fatalf("FindLeastLoadedSupervisor setelah nonaktif gagal: %v", err)
	}
	if chosen != supHigh.ID {
		t.Fatalf("supervisor terpilih = %d, ingin %d (beban paling sedikit)", chosen, supHigh.ID)
	}
}

func TestEscalationRepository_UpdateOnEscalationGuardPrioritasDanStatus(t *testing.T) {
	pool := setupEscalationPool(t)
	ticketRepo := repository.NewTicketRepository(pool)
	ctx := context.Background()

	requester := seedTestUser(t, pool, "mhs.guard", model.RoleMahasiswa, true)
	category := seedTestCategory(t, pool, "Perpustakaan")
	now := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)

	ticket := seedEscalationTicket(t, pool, requester.ID, category.ID, model.TicketStatusAssigned, now)

	// `from` yang tidak cocok dengan baris -> ErrStateConflict, bukan sukses palsu.
	_, err := ticketRepo.UpdateOnEscalation(ctx, ticket.ID, model.PriorityLow, model.PriorityUrgent, nil)
	if !errors.Is(err, repository.ErrStateConflict) {
		t.Fatalf("from yang salah error = %v, ingin ErrStateConflict", err)
	}

	updated, err := ticketRepo.UpdateOnEscalation(ctx, ticket.ID, model.PriorityNormal, model.PriorityHigh, nil)
	if err != nil {
		t.Fatalf("UpdateOnEscalation gagal: %v", err)
	}
	if updated.Priority != model.PriorityHigh {
		t.Fatalf("prioritas = %s, ingin HIGH", updated.Priority)
	}
	if !updated.DueAt.Equal(ticket.DueAt) {
		t.Fatalf("due_at = %v, ingin tak berubah %v", updated.DueAt, ticket.DueAt)
	}

	// Tiket selesai tidak boleh berubah walau `from` cocok.
	resolved := seedEscalationTicket(t, pool, requester.ID, category.ID, model.TicketStatusResolved, now)
	_, err = ticketRepo.UpdateOnEscalation(ctx, resolved.ID, model.PriorityNormal, model.PriorityHigh, nil)
	if !errors.Is(err, repository.ErrStateConflict) {
		t.Fatalf("tiket RESOLVED error = %v, ingin ErrStateConflict", err)
	}
}

func TestEscalationRepository_UpdateOnEscalationKepemilikanAssignee(t *testing.T) {
	pool := setupEscalationPool(t)
	ticketRepo := repository.NewTicketRepository(pool)
	ctx := context.Background()

	requester := seedTestUser(t, pool, "mhs.assign", model.RoleMahasiswa, true)
	category := seedTestCategory(t, pool, "Kemahasiswaan")
	agent := seedTestUser(t, pool, "agen.pemegang", model.RoleAgen, true)
	holdingSup := seedTestUser(t, pool, "sup.pemegang", model.RoleSupervisor, true)
	target := seedTestUser(t, pool, "sup.tujuan", model.RoleSupervisor, true)
	now := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)

	// Agen memegang tiket -> supervisor tujuan mengambil alih.
	agentTicket, err := ticketRepo.Create(ctx, model.Ticket{
		CategoryID:  category.ID,
		RequesterID: requester.ID,
		AssigneeID:  &agent.ID,
		Priority:    model.PriorityNormal,
		Status:      model.TicketStatusAssigned,
		Subject:     "Ditangani agen",
		Description: "Assignee bukan supervisor",
		DueAt:       now.Add(48 * time.Hour),
	})
	if err != nil {
		t.Fatalf("seed tiket agen gagal: %v", err)
	}
	updated, err := ticketRepo.UpdateOnEscalation(ctx, agentTicket.ID, model.PriorityNormal, model.PriorityHigh, &target.ID)
	if err != nil {
		t.Fatalf("UpdateOnEscalation tiket agen gagal: %v", err)
	}
	if updated.AssigneeID == nil || *updated.AssigneeID != target.ID {
		t.Fatalf("assignee = %v, ingin supervisor tujuan %d", updated.AssigneeID, target.ID)
	}

	// Supervisor sudah memegang tiket -> assignee tidak diganti.
	supTicket, err := ticketRepo.Create(ctx, model.Ticket{
		CategoryID:  category.ID,
		RequesterID: requester.ID,
		AssigneeID:  &holdingSup.ID,
		Priority:    model.PriorityNormal,
		Status:      model.TicketStatusAssigned,
		Subject:     "Ditangani supervisor",
		Description: "Assignee supervisor",
		DueAt:       now.Add(48 * time.Hour),
	})
	if err != nil {
		t.Fatalf("seed tiket supervisor gagal: %v", err)
	}
	updated, err = ticketRepo.UpdateOnEscalation(ctx, supTicket.ID, model.PriorityNormal, model.PriorityHigh, &target.ID)
	if err != nil {
		t.Fatalf("UpdateOnEscalation tiket supervisor gagal: %v", err)
	}
	if updated.AssigneeID == nil || *updated.AssigneeID != holdingSup.ID {
		t.Fatalf("assignee = %v, ingin tetap supervisor pemegang %d", updated.AssigneeID, holdingSup.ID)
	}
}
