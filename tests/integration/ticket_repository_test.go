//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/app/repository"
	"github.com/vyerru/lapor-kampus/config"
	"github.com/vyerru/lapor-kampus/database"
)

func setupTicketTestPool(t *testing.T) *pgxpool.Pool {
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

	for _, file := range []string{"000001_init.up.sql", "000002_ticket_events.up.sql"} {
		migrationPath := filepath.Join("..", "..", "migrations", file)
		ddl, err := os.ReadFile(migrationPath)
		if err != nil {
			t.Fatalf("gagal membaca migrasi %s: %v", migrationPath, err)
		}
		if _, err := pool.Exec(ctx, string(ddl)); err != nil {
			t.Fatalf("gagal menerapkan migrasi %s: %v", file, err)
		}
	}

	resetTicketTables(t, pool)
	t.Cleanup(func() {
		resetTicketTables(t, pool)
	})

	return pool
}

func resetTicketTables(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	const sqlReset = `
		TRUNCATE TABLE ticket_outbox, ticket_events, tickets, categories, refresh_tokens, users
		RESTART IDENTITY CASCADE;
		ALTER SEQUENCE ticket_code_seq RESTART WITH 1;
	`
	if _, err := pool.Exec(ctx, sqlReset); err != nil {
		t.Fatalf("gagal membersihkan tabel tiket: %v", err)
	}
}

func seedTestUser(t *testing.T, pool *pgxpool.Pool, username, role string, isActive bool) model.User {
	t.Helper()
	userRepo := repository.NewUserRepository(pool)
	u, err := userRepo.Create(context.Background(), model.UserCredential{
		Username:     username,
		Email:        username + "@kampus.ac.id",
		PasswordHash: "$2a$12$hashedpasswordcontoh",
		Role:         role,
		IsActive:     isActive,
	})
	if err != nil {
		t.Fatalf("seed user %s gagal: %v", username, err)
	}
	return u
}

func seedTestCategory(t *testing.T, pool *pgxpool.Pool, name string) model.Category {
	t.Helper()
	catRepo := repository.NewCategoryRepository(pool)
	c, err := catRepo.Create(context.Background(), model.Category{
		Name:        name,
		Description: "Deskripsi " + name,
		SLAHours:    24,
		IsActive:    true,
	})
	if err != nil {
		t.Fatalf("seed category %s gagal: %v", name, err)
	}
	return c
}

// 1. Kategori CRUD + soft disable (is_active=false) + duplikat nama.
func TestCategoryRepository_CRUDSoftDisableAndDuplicate(t *testing.T) {
	pool := setupTicketTestPool(t)
	repo := repository.NewCategoryRepository(pool)
	ctx := context.Background()

	created, err := repo.Create(ctx, model.Category{
		Name:        "Jaringan & Wi-Fi",
		Description: "Kendala koneksi internet kampus",
		SLAHours:    12,
		IsActive:    true,
	})
	if err != nil {
		t.Fatalf("Create gagal: %v", err)
	}
	if created.ID < 1 || created.Name != "Jaringan & Wi-Fi" || created.SLAHours != 12 || !created.IsActive {
		t.Fatalf("kategori tersimpan tidak sesuai: %+v", created)
	}

	// Duplikat nama -> ErrDuplicate
	_, err = repo.Create(ctx, model.Category{
		Name:        "Jaringan & Wi-Fi",
		Description: "Duplikat",
		SLAHours:    24,
		IsActive:    true,
	})
	if !errors.Is(err, repository.ErrDuplicate) {
		t.Fatalf("duplikat nama error = %v, ingin ErrDuplicate", err)
	}

	// FindByID & tidak ditemukan
	found, err := repo.FindByID(ctx, created.ID)
	if err != nil || found.Name != created.Name {
		t.Fatalf("FindByID = (%+v, %v), ingin %s", found, err, created.Name)
	}
	if _, err := repo.FindByID(ctx, 99999); !errors.Is(err, repository.ErrNotFound) {
		t.Fatalf("FindByID missing = %v, ingin ErrNotFound", err)
	}

	// Update
	second := seedTestCategory(t, pool, "Fasilitas Kelas")
	updated, err := repo.Update(ctx, model.Category{
		ID:          created.ID,
		Name:        "Jaringan Kampus",
		Description: "Perbaikan akses Wi-Fi dan LAN",
		SLAHours:    8,
		IsActive:    true,
	})
	if err != nil {
		t.Fatalf("Update gagal: %v", err)
	}
	if updated.Name != "Jaringan Kampus" || updated.SLAHours != 8 {
		t.Fatalf("hasil Update tidak sesuai: %+v", updated)
	}

	// Update dengan nama duplikat -> ErrDuplicate
	_, err = repo.Update(ctx, model.Category{
		ID:       created.ID,
		Name:     second.Name,
		SLAHours: 8,
		IsActive: true,
	})
	if !errors.Is(err, repository.ErrDuplicate) {
		t.Fatalf("Update duplikat error = %v, ingin ErrDuplicate", err)
	}

	// Soft disable (is_active=false)
	disabled, err := repo.SetActive(ctx, created.ID, false)
	if err != nil {
		t.Fatalf("SetActive(false) gagal: %v", err)
	}
	if disabled.IsActive {
		t.Fatal("IsActive seharusnya false setelah SetActive(false)")
	}

	activeOnly := true
	activeList, hasMore, err := repo.List(ctx, model.CursorQuery{
		Limit:    10,
		IsActive: &activeOnly,
	})
	if err != nil {
		t.Fatalf("List activeOnly gagal: %v", err)
	}
	if hasMore || len(activeList) != 1 || activeList[0].ID != second.ID {
		t.Fatalf("List activeOnly = (%+v, hasMore=%v), ingin hanya %s", activeList, hasMore, second.Name)
	}
}

// 2 & 4. Create tiket: code berformat TKT-, due_at tersimpan; FindByID tidak ada -> ErrNotFound.
func TestTicketRepository_CreateAndFindByID(t *testing.T) {
	pool := setupTicketTestPool(t)
	repo := repository.NewTicketRepository(pool)
	ctx := context.Background()

	requester := seedTestUser(t, pool, "mhs.satu", model.RoleMahasiswa, true)
	cat := seedTestCategory(t, pool, "Akademik")

	dueAt := time.Now().Add(24 * time.Hour).UTC().Truncate(time.Microsecond)
	created, err := repo.Create(ctx, model.Ticket{
		CategoryID:  cat.ID,
		RequesterID: requester.ID,
		Priority:    model.PriorityHigh,
		Status:      model.TicketStatusOpen,
		Subject:     "Nilai mata kuliah belum muncul",
		Description: "Nilai semester lalu belum terinput di portal akademik",
		DueAt:       dueAt,
	})
	if err != nil {
		t.Fatalf("Create ticket gagal: %v", err)
	}
	if !strings.HasPrefix(created.Code, "TKT-") {
		t.Fatalf("Code = %q, harus diawali TKT-", created.Code)
	}
	if !created.DueAt.UTC().Equal(dueAt) {
		t.Fatalf("DueAt = %v, ingin %v", created.DueAt.UTC(), dueAt)
	}
	if created.Status != model.TicketStatusOpen || created.Priority != model.PriorityHigh {
		t.Fatalf("status/priority tidak sesuai: %+v", created)
	}

	found, err := repo.FindByID(ctx, created.ID)
	if err != nil || found.Code != created.Code {
		t.Fatalf("FindByID = (%+v, %v), ingin code %s", found, err, created.Code)
	}

	// FindByID tidak ada -> ErrNotFound
	if _, err := repo.FindByID(ctx, 999999); !errors.Is(err, repository.ErrNotFound) {
		t.Fatalf("FindByID missing = %v, ingin ErrNotFound", err)
	}
}

// 3. Pagination 3 halaman + tiap filter (status/kategori/assignee/requester/priority/search).
func TestTicketRepository_PaginationAndFilters(t *testing.T) {
	pool := setupTicketTestPool(t)
	repo := repository.NewTicketRepository(pool)
	ctx := context.Background()

	req1 := seedTestUser(t, pool, "mhs.alpha", model.RoleMahasiswa, true)
	req2 := seedTestUser(t, pool, "mhs.beta", model.RoleMahasiswa, true)
	agen1 := seedTestUser(t, pool, "agen.satu", model.RoleAgen, true)
	agen2 := seedTestUser(t, pool, "agen.dua", model.RoleAgen, true)
	cat1 := seedTestCategory(t, pool, "Infrastruktur")
	cat2 := seedTestCategory(t, pool, "Layanan IT")

	due := time.Now().Add(48 * time.Hour).UTC()
	specs := []model.Ticket{
		{CategoryID: cat1.ID, RequesterID: req1.ID, AssigneeID: nil, Priority: model.PriorityLow, Status: model.TicketStatusOpen, Subject: "Lampu koridor redup", Description: "Lantai 2 gedung A"},
		{CategoryID: cat1.ID, RequesterID: req2.ID, AssigneeID: &agen1.ID, Priority: model.PriorityNormal, Status: model.TicketStatusAssigned, Subject: "AC ruang baca bocor", Description: "Menetes di meja pojok"},
		{CategoryID: cat2.ID, RequesterID: req1.ID, AssigneeID: &agen1.ID, Priority: model.PriorityHigh, Status: model.TicketStatusInProgress, Subject: "Login SSO gagal 100%", Description: "Error saat autentikasi akun"},
		{CategoryID: cat2.ID, RequesterID: req2.ID, AssigneeID: &agen2.ID, Priority: model.PriorityUrgent, Status: model.TicketStatusWaiting, Subject: "Server_lab tidak merespons", Description: "Timeout port 8080"},
		{CategoryID: cat1.ID, RequesterID: req1.ID, AssigneeID: &agen2.ID, Priority: model.PriorityNormal, Status: model.TicketStatusResolved, Subject: "Pintu kelas macet", Description: "Kunci sulit diputar"},
		{CategoryID: cat2.ID, RequesterID: req2.ID, AssigneeID: &agen1.ID, Priority: model.PriorityLow, Status: model.TicketStatusClosed, Subject: "Reset kata sandi email", Description: "Sudah selesai dibantu"},
		{CategoryID: cat2.ID, RequesterID: req1.ID, AssigneeID: nil, Priority: model.PriorityUrgent, Status: model.TicketStatusOpen, Subject: "Proyektor ruang sidang mati", Description: "Kabel HDMI rusak"},
	}

	var createdIDs []int
	for _, spec := range specs {
		spec.DueAt = due
		tkt, err := repo.Create(ctx, spec)
		if err != nil {
			t.Fatalf("seed ticket %q gagal: %v", spec.Subject, err)
		}
		createdIDs = append(createdIDs, tkt.ID)
	}

	// Pagination 3 halaman (7 tiket, limit=3 -> 3, 3, 1)
	page1, hasMore1, err := repo.List(ctx, model.TicketFilter{Limit: 3})
	if err != nil || len(page1) != 3 || !hasMore1 {
		t.Fatalf("halaman 1 = (len=%d, hasMore=%v, err=%v), ingin (3, true, nil)", len(page1), hasMore1, err)
	}
	if page1[0].ID != createdIDs[len(createdIDs)-1] {
		t.Fatalf("urutan DESC halaman 1 item pertama = %d, ingin %d", page1[0].ID, createdIDs[len(createdIDs)-1])
	}

	lastP1 := page1[len(page1)-1]
	page2, hasMore2, err := repo.List(ctx, model.TicketFilter{
		Limit: 3,
		After: &model.Cursor{CreatedAt: lastP1.CreatedAt, ID: lastP1.ID},
	})
	if err != nil || len(page2) != 3 || !hasMore2 {
		t.Fatalf("halaman 2 = (len=%d, hasMore=%v, err=%v), ingin (3, true, nil)", len(page2), hasMore2, err)
	}

	lastP2 := page2[len(page2)-1]
	page3, hasMore3, err := repo.List(ctx, model.TicketFilter{
		Limit: 3,
		After: &model.Cursor{CreatedAt: lastP2.CreatedAt, ID: lastP2.ID},
	})
	if err != nil || len(page3) != 1 || hasMore3 {
		t.Fatalf("halaman 3 = (len=%d, hasMore=%v, err=%v), ingin (1, false, nil)", len(page3), hasMore3, err)
	}

	// Filter Status
	stOpen := model.TicketStatusOpen
	byStatus, _, err := repo.List(ctx, model.TicketFilter{Status: &stOpen, Limit: 20})
	if err != nil || len(byStatus) != 2 {
		t.Fatalf("filter Status OPEN = (len=%d, err=%v), ingin 2", len(byStatus), err)
	}

	// Filter CategoryID
	byCat, _, err := repo.List(ctx, model.TicketFilter{CategoryID: &cat1.ID, Limit: 20})
	if err != nil || len(byCat) != 3 {
		t.Fatalf("filter CategoryID = (len=%d, err=%v), ingin 3", len(byCat), err)
	}

	// Filter AssigneeID
	byAssignee, _, err := repo.List(ctx, model.TicketFilter{AssigneeID: &agen1.ID, Limit: 20})
	if err != nil || len(byAssignee) != 3 {
		t.Fatalf("filter AssigneeID = (len=%d, err=%v), ingin 3", len(byAssignee), err)
	}

	// Filter RequesterID
	byRequester, _, err := repo.List(ctx, model.TicketFilter{RequesterID: &req1.ID, Limit: 20})
	if err != nil || len(byRequester) != 4 {
		t.Fatalf("filter RequesterID = (len=%d, err=%v), ingin 4", len(byRequester), err)
	}

	// Filter Priority
	prioUrgent := model.PriorityUrgent
	byPrio, _, err := repo.List(ctx, model.TicketFilter{Priority: &prioUrgent, Limit: 20})
	if err != nil || len(byPrio) != 2 {
		t.Fatalf("filter Priority URGENT = (len=%d, err=%v), ingin 2", len(byPrio), err)
	}

	// Filter Search + escape karakter % dan _
	bySearchPercent, _, err := repo.List(ctx, model.TicketFilter{Search: "100%", Limit: 20})
	if err != nil || len(bySearchPercent) != 1 || !strings.Contains(bySearchPercent[0].Subject, "100%") {
		t.Fatalf("filter Search '100%%' = (%+v, err=%v), ingin tepat 1 tiket", bySearchPercent, err)
	}
	bySearchUnderscore, _, err := repo.List(ctx, model.TicketFilter{Search: "Server_lab", Limit: 20})
	if err != nil || len(bySearchUnderscore) != 1 || bySearchUnderscore[0].Subject != "Server_lab tidak merespons" {
		t.Fatalf("filter Search 'Server_lab' = (%+v, err=%v), ingin tepat 1 tiket", bySearchUnderscore, err)
	}
}

// 5 & 6. Status guard (ErrStateConflict) + pencatatan TicketEvent & TicketOutbox dalam TxManager.
func TestTicketRepository_StatusGuardEventAndOutbox(t *testing.T) {
	pool := setupTicketTestPool(t)
	txMgr := repository.NewTxManager(pool)
	ticketRepo := repository.NewTicketRepository(pool)
	eventRepo := repository.NewTicketEventRepository(pool)
	outboxRepo := repository.NewTicketOutboxRepository(pool)
	ctx := context.Background()

	mhs := seedTestUser(t, pool, "mhs.event", model.RoleMahasiswa, true)
	agen := seedTestUser(t, pool, "agen.event", model.RoleAgen, true)
	cat := seedTestCategory(t, pool, "Umum")

	ticket, err := ticketRepo.Create(ctx, model.Ticket{
		CategoryID:  cat.ID,
		RequesterID: mhs.ID,
		Priority:    model.PriorityNormal,
		Status:      model.TicketStatusOpen,
		Subject:     "Permintaan akses VPN",
		Description: "Butuh akses VPN laboratorium riset",
		DueAt:       time.Now().Add(24 * time.Hour).UTC(),
	})
	if err != nil {
		t.Fatalf("Create ticket gagal: %v", err)
	}

	// Status guard: from salah (IN_PROGRESS padahal masih OPEN) -> ErrStateConflict
	_, err = ticketRepo.UpdateStatus(ctx, ticket.ID, model.TicketStatusInProgress, model.TicketStatusResolved, nil)
	if !errors.Is(err, repository.ErrStateConflict) {
		t.Fatalf("UpdateStatus from salah = %v, ingin ErrStateConflict", err)
	}

	// Payload outbox tidak valid harus ditolak
	if err := outboxRepo.Create(ctx, ticket.ID, "ticket.created", []byte("{bukan-json")); err == nil {
		t.Fatal("TicketOutbox.Create seharusnya menolak JSON tidak valid")
	}

	// Transaksi atomik: UpdateStatus + TicketEvent + TicketOutbox
	resolvedAt := time.Now().UTC().Truncate(time.Microsecond)
	err = txMgr.WithTx(ctx, func(tx pgx.Tx) error {
		txTickets := repository.NewTicketRepository(tx)
		txEvents := repository.NewTicketEventRepository(tx)
		txOutbox := repository.NewTicketOutboxRepository(tx)

		updated, err := txTickets.UpdateStatus(ctx, ticket.ID, model.TicketStatusOpen, model.TicketStatusResolved, &resolvedAt)
		if err != nil {
			return err
		}
		if updated.Status != model.TicketStatusResolved || updated.ResolvedAt == nil {
			t.Fatalf("status/resolved_at belum terbarui: %+v", updated)
		}

		from := model.TicketStatusOpen
		if err := txEvents.Create(ctx, model.TicketEvent{
			TicketID:   ticket.ID,
			ActorID:    agen.ID,
			FromStatus: &from,
			ToStatus:   model.TicketStatusResolved,
		}); err != nil {
			return err
		}

		payload := []byte(fmt.Sprintf(`{"ticket_id":%d,"code":%q,"status":"RESOLVED"}`, ticket.ID, ticket.Code))
		return txOutbox.Create(ctx, ticket.ID, "ticket.resolved", payload)
	})
	if err != nil {
		t.Fatalf("WithTx gagal: %v", err)
	}

	var eventCount int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM ticket_events WHERE ticket_id = $1", ticket.ID).Scan(&eventCount); err != nil {
		t.Fatalf("query ticket_events gagal: %v", err)
	}
	if eventCount != 1 {
		t.Fatalf("eventCount = %d, ingin 1", eventCount)
	}

	var outboxCount int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM ticket_outbox WHERE ticket_id = $1 AND event = 'ticket.resolved'", ticket.ID).Scan(&outboxCount); err != nil {
		t.Fatalf("query ticket_outbox gagal: %v", err)
	}
	if outboxCount != 1 {
		t.Fatalf("outboxCount = %d, ingin 1", outboxCount)
	}

	_ = eventRepo
}

// 7. Kuota sekuensial: agen dengan maxActive=2, tiket ketiga -> ErrAgentCapacity.
func TestTicketRepository_AssignQuotaSequential(t *testing.T) {
	pool := setupTicketTestPool(t)
	txMgr := repository.NewTxManager(pool)
	ticketRepo := repository.NewTicketRepository(pool)
	ctx := context.Background()

	mhs := seedTestUser(t, pool, "mhs.seq", model.RoleMahasiswa, true)
	agen := seedTestUser(t, pool, "agen.seq", model.RoleAgen, true)
	cat := seedTestCategory(t, pool, "Jaringan")

	var tickets []model.Ticket
	for i := 1; i <= 3; i++ {
		tkt, err := ticketRepo.Create(ctx, model.Ticket{
			CategoryID:  cat.ID,
			RequesterID: mhs.ID,
			Priority:    model.PriorityNormal,
			Status:      model.TicketStatusOpen,
			Subject:     fmt.Sprintf("Tiket sekuensial %d", i),
			Description: "Pengujian batas kuota agen sekuensial",
			DueAt:       time.Now().Add(24 * time.Hour).UTC(),
		})
		if err != nil {
			t.Fatalf("Create tiket %d gagal: %v", i, err)
		}
		tickets = append(tickets, tkt)
	}

	const maxActive = 2
	for i := 0; i < 2; i++ {
		err := txMgr.WithTx(ctx, func(tx pgx.Tx) error {
			assigned, err := repository.NewTicketRepository(tx).AssignWithQuota(ctx, tickets[i].ID, agen.ID, maxActive)
			if err != nil {
				return err
			}
			if assigned.Status != model.TicketStatusAssigned || assigned.AssigneeID == nil || *assigned.AssigneeID != agen.ID {
				t.Fatalf("tiket ke-%d tidak ter-assign dengan benar: %+v", i+1, assigned)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("assign tiket ke-%d gagal: %v", i+1, err)
		}
	}

	// Tiket ketiga harus ditolak dengan ErrAgentCapacity
	errThird := txMgr.WithTx(ctx, func(tx pgx.Tx) error {
		_, err := repository.NewTicketRepository(tx).AssignWithQuota(ctx, tickets[2].ID, agen.ID, maxActive)
		return err
	})
	if !errors.Is(errThird, repository.ErrAgentCapacity) {
		t.Fatalf("assign tiket ke-3 error = %v, ingin ErrAgentCapacity", errThird)
	}
}

// 8. Kuota konkuren: maxActive=3, 10 goroutine menugaskan tiket berbeda ke agen yang sama -> tepat 3 sukses.
func TestTicketRepository_AssignQuotaConcurrent(t *testing.T) {
	pool := setupTicketTestPool(t)
	txMgr := repository.NewTxManager(pool)
	ticketRepo := repository.NewTicketRepository(pool)
	ctx := context.Background()

	mhs := seedTestUser(t, pool, "mhs.conc", model.RoleMahasiswa, true)
	agen := seedTestUser(t, pool, "agen.conc", model.RoleAgen, true)
	cat := seedTestCategory(t, pool, "Keamanan")

	const (
		totalWorkers = 10
		maxActive    = 3
	)

	ticketIDs := make([]int, totalWorkers)
	for i := 0; i < totalWorkers; i++ {
		tkt, err := ticketRepo.Create(ctx, model.Ticket{
			CategoryID:  cat.ID,
			RequesterID: mhs.ID,
			Priority:    model.PriorityHigh,
			Status:      model.TicketStatusOpen,
			Subject:     fmt.Sprintf("Tiket konkuren #%d", i+1),
			Description: "Pengujian race condition kuota agen",
			DueAt:       time.Now().Add(24 * time.Hour).UTC(),
		})
		if err != nil {
			t.Fatalf("Create tiket konkuren %d gagal: %v", i+1, err)
		}
		ticketIDs[i] = tkt.ID
	}

	var (
		wg            sync.WaitGroup
		startBarrier  = make(chan struct{})
		successCount  atomic.Int32
		capacityCount atomic.Int32
		errCh         = make(chan error, totalWorkers)
	)

	for i := 0; i < totalWorkers; i++ {
		wg.Add(1)
		go func(ticketID int) {
			defer wg.Done()
			<-startBarrier

			err := txMgr.WithTx(ctx, func(tx pgx.Tx) error {
				_, err := repository.NewTicketRepository(tx).AssignWithQuota(ctx, ticketID, agen.ID, maxActive)
				return err
			})
			switch {
			case err == nil:
				successCount.Add(1)
			case errors.Is(err, repository.ErrAgentCapacity):
				capacityCount.Add(1)
			default:
				errCh <- fmt.Errorf("ticket %d error tak terduga: %w", ticketID, err)
			}
		}(ticketIDs[i])
	}

	close(startBarrier)
	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Fatal(err)
	}

	t.Logf("hasil kompetisi %d goroutine (maxActive=%d): sukses=%d, ErrAgentCapacity=%d",
		totalWorkers, maxActive, successCount.Load(), capacityCount.Load())

	if got := successCount.Load(); got != maxActive {
		t.Fatalf("jumlah sukses = %d, ingin tepat %d", got, maxActive)
	}
	if got := capacityCount.Load(); got != totalWorkers-maxActive {
		t.Fatalf("jumlah ErrAgentCapacity = %d, ingin %d", got, totalWorkers-maxActive)
	}
}
