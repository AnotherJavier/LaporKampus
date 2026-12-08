//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/app/repository"
	"github.com/vyerru/lapor-kampus/app/service"
	"github.com/vyerru/lapor-kampus/config"
	"github.com/vyerru/lapor-kampus/database"
	"github.com/vyerru/lapor-kampus/helper"
	"github.com/vyerru/lapor-kampus/route"
)

func setupCSATMongo(t *testing.T) (*mongo.Client, *mongo.Database) {
	t.Helper()
	_ = godotenv.Load(filepath.Join("..", "..", ".env"))
	config.LoadEnv()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	client, err := database.NewMongoClient(ctx)
	if err != nil {
		if os.Getenv("REQUIRE_MONGO") == "1" {
			t.Fatalf("gagal terhubung ke MongoDB untuk integration test: %v", err)
		}
		t.Skipf("MongoDB tidak tersedia (%v), melewati integration test CSAT", err)
	}
	t.Cleanup(func() {
		discCtx, discCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer discCancel()
		_ = client.Disconnect(discCtx)
	})

	dbName := config.GetEnv("MONGO_DATABASE", "lapor_kampus_test")
	db := client.Database(dbName)

	clean := func() {
		cCtx, cCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cCancel()
		_, _ = db.Collection("csat_reviews").DeleteMany(cCtx, bson.D{})
	}
	clean()
	t.Cleanup(clean)

	return client, db
}

func setupCSATPostgres(t *testing.T) *pgxpool.Pool {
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

	var usersTable *string
	if err := pool.QueryRow(ctx, `SELECT to_regclass('public.users')::text`).Scan(&usersTable); err != nil {
		t.Fatalf("gagal mengecek skema PostgreSQL: %v", err)
	}
	if usersTable == nil {
		for _, file := range []string{"000001_init.up.sql", "000002_ticket_events.up.sql"} {
			applyMigrationFile(t, ctx, pool, file)
		}
	}

	var hasTokenVer bool
	if err := pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM information_schema.columns
			WHERE table_schema = 'public' AND table_name = 'users' AND column_name = 'token_version'
		)`).Scan(&hasTokenVer); err != nil {
		t.Fatalf("gagal mengecek kolom token_version: %v", err)
	}
	if !hasTokenVer {
		applyMigrationFile(t, ctx, pool, "000006_user_token_version.up.sql")
	}

	resetCSATPostgres(t, pool)
	t.Cleanup(func() {
		resetCSATPostgres(t, pool)
	})

	return pool
}

func applyMigrationFile(t *testing.T, ctx context.Context, pool *pgxpool.Pool, file string) {
	t.Helper()
	migrationPath := filepath.Join("..", "..", "migrations", file)
	ddl, err := os.ReadFile(migrationPath)
	if err != nil {
		t.Fatalf("gagal membaca migrasi %s: %v", migrationPath, err)
	}
	if _, err := pool.Exec(ctx, string(ddl)); err != nil {
		t.Fatalf("gagal menerapkan migrasi %s: %v", file, err)
	}
}

func resetCSATPostgres(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	const sqlReset = `
		TRUNCATE TABLE ticket_outbox, ticket_events, tickets, categories, refresh_tokens, users
		RESTART IDENTITY CASCADE;
		ALTER SEQUENCE ticket_code_seq RESTART WITH 1;
	`
	if _, err := pool.Exec(ctx, sqlReset); err != nil {
		t.Fatalf("gagal membersihkan tabel PostgreSQL: %v", err)
	}
}

func TestCSATRepository_MongoUniqueStatsAndConcurrency(t *testing.T) {
	_, db := setupCSATMongo(t)
	repo := repository.NewCSATRepository(db)
	ctx := context.Background()

	// EnsureIndexes idempoten & memasang unique index ticket_id
	if err := repo.EnsureIndexes(ctx); err != nil {
		t.Fatalf("EnsureIndexes pertama gagal: %v", err)
	}
	if err := repo.EnsureIndexes(ctx); err != nil {
		t.Fatalf("EnsureIndexes kedua gagal: %v", err)
	}

	// FindByTicketID kosong -> ErrNotFound
	if _, err := repo.FindByTicketID(ctx, 100); !errors.Is(err, repository.ErrNotFound) {
		t.Fatalf("FindByTicketID missing = %v, ingin ErrNotFound", err)
	}

	// Insert pertama berhasil
	t1 := time.Date(2026, 12, 8, 8, 0, 0, 0, time.UTC)
	created, err := repo.Create(ctx, model.CSATReview{
		TicketID:  100,
		Score:     5,
		Comment:   "Layanan sangat memuaskan",
		CreatedAt: t1,
	})
	if err != nil {
		t.Fatalf("Create pertama gagal: %v", err)
	}
	if created.ID == "" || created.TicketID != 100 || created.Score != 5 {
		t.Fatalf("review tersimpan tidak sesuai: %+v", created)
	}

	found, err := repo.FindByTicketID(ctx, 100)
	if err != nil || found.ID != created.ID || found.Comment != "Layanan sangat memuaskan" {
		t.Fatalf("FindByTicketID = (%+v, %v), tidak sesuai", found, err)
	}

	// Insert duplikat ticket_id yang sama -> ErrDuplicate
	_, err = repo.Create(ctx, model.CSATReview{
		TicketID:  100,
		Score:     3,
		Comment:   "Duplikat",
		CreatedAt: t1.Add(time.Minute),
	})
	if !errors.Is(err, repository.ErrDuplicate) {
		t.Fatalf("duplikat ticket_id error = %v, ingin ErrDuplicate", err)
	}

	// Uji konkurensi MongoDB: 2 insert paralel untuk ticket_id=200 -> tepat satu menang
	var (
		wg       sync.WaitGroup
		start    = make(chan struct{})
		winCount atomic.Int32
		dupCount atomic.Int32
		errCh    = make(chan error, 2)
	)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start

			_, createErr := repo.Create(ctx, model.CSATReview{
				TicketID:  200,
				Score:     4 + (idx % 2),
				Comment:   fmt.Sprintf("paralel-%d", idx),
				CreatedAt: t1.Add(2 * time.Minute),
			})
			switch {
			case createErr == nil:
				winCount.Add(1)
			case errors.Is(createErr, repository.ErrDuplicate):
				dupCount.Add(1)
			default:
				errCh <- createErr
			}
		}(i)
	}
	close(start)
	wg.Wait()
	close(errCh)

	for e := range errCh {
		t.Fatalf("error tak terduga saat insert paralel: %v", e)
	}
	t.Logf("hasil insert paralel MongoDB (2 goroutine): menang=%d, ErrDuplicate=%d",
		winCount.Load(), dupCount.Load())
	if winCount.Load() != 1 || dupCount.Load() != 1 {
		t.Fatalf("hasil insert paralel: menang=%d, dup=%d; ingin tepat 1 dan 1",
			winCount.Load(), dupCount.Load())
	}

	// Uji Stats(from, to) dengan batas setengah terbuka [from, to)
	from := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	to := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)

	// Kosong pada [from, to) -> 0 & 0
	emptyStats, err := repo.Stats(ctx, from, to)
	if err != nil {
		t.Fatalf("Stats kosong gagal: %v", err)
	}
	if emptyStats.Reviews != 0 || emptyStats.Average != 0 {
		t.Fatalf("Stats kosong = %+v, ingin {0, 0}", emptyStats)
	}

	// Seed review tepat di from (masuk), di tengah (masuk), dan tepat di to (keluar)
	seedReviews := []model.CSATReview{
		{TicketID: 301, Score: 5, CreatedAt: from},
		{TicketID: 302, Score: 4, CreatedAt: from.Add(15 * time.Minute)},
		{TicketID: 303, Score: 4, CreatedAt: from.Add(45 * time.Minute)},
		{TicketID: 304, Score: 1, CreatedAt: to}, // batas atas eksklusif
	}
	for _, r := range seedReviews {
		if _, err := repo.Create(ctx, r); err != nil {
			t.Fatalf("seed Stats ticket %d gagal: %v", r.TicketID, err)
		}
	}

	stats, err := repo.Stats(ctx, from, to)
	if err != nil {
		t.Fatalf("Stats gagal: %v", err)
	}
	// (5 + 4 + 4) / 3 = 4.3333... -> 4.33
	if stats.Reviews != 3 || stats.Average != 4.33 {
		t.Fatalf("Stats = %+v, ingin {Reviews:3, Average:4.33}", stats)
	}
}

func TestCSATEndpoint_EndToEndAndConcurrency(t *testing.T) {
	mongoClient, mongoDB := setupCSATMongo(t)
	pool := setupCSATPostgres(t)
	ctx := context.Background()

	csatRepo := repository.NewCSATRepository(mongoDB)
	if err := csatRepo.EnsureIndexes(ctx); err != nil {
		t.Fatalf("EnsureIndexes gagal: %v", err)
	}

	userRepo := repository.NewUserRepository(pool)
	catRepo := repository.NewCategoryRepository(pool)
	ticketRepo := repository.NewTicketRepository(pool)
	txManager := repository.NewTxManager(pool)

	owner, err := userRepo.Create(ctx, model.UserCredential{
		Username:     "mhs.csat",
		Email:        "mhs.csat@kampus.ac.id",
		PasswordHash: "$2a$12$hashedpasswordcontoh", //nolint:gosec // test fixture
		Role:         model.RoleMahasiswa,
		IsActive:     true,
	})
	if err != nil {
		t.Fatalf("seed owner gagal: %v", err)
	}

	otherMhs, err := userRepo.Create(ctx, model.UserCredential{
		Username:     "mhs.other",
		Email:        "mhs.other@kampus.ac.id",
		PasswordHash: "$2a$12$hashedpasswordcontoh", //nolint:gosec // test fixture
		Role:         model.RoleMahasiswa,
		IsActive:     true,
	})
	if err != nil {
		t.Fatalf("seed otherMhs gagal: %v", err)
	}

	cat, err := catRepo.Create(ctx, model.Category{
		Name:     "Layanan Akademik",
		SLAHours: 24,
		IsActive: true,
	})
	if err != nil {
		t.Fatalf("seed category gagal: %v", err)
	}

	openTicket, err := ticketRepo.Create(ctx, model.Ticket{
		CategoryID:  cat.ID,
		RequesterID: owner.ID,
		Priority:    model.PriorityNormal,
		Status:      model.TicketStatusOpen,
		Subject:     "Tiket masih terbuka",
		Description: "Belum selesai",
		DueAt:       time.Now().Add(24 * time.Hour).UTC(),
	})
	if err != nil {
		t.Fatalf("seed openTicket gagal: %v", err)
	}

	resolvedTicket, err := ticketRepo.Create(ctx, model.Ticket{
		CategoryID:  cat.ID,
		RequesterID: owner.ID,
		Priority:    model.PriorityNormal,
		Status:      model.TicketStatusOpen,
		Subject:     "Tiket sudah selesai",
		Description: "Siap dinilai CSAT",
		DueAt:       time.Now().Add(24 * time.Hour).UTC(),
	})
	if err != nil {
		t.Fatalf("seed resolvedTicket gagal: %v", err)
	}
	now := time.Now().UTC()
	if _, err := ticketRepo.UpdateStatus(ctx, resolvedTicket.ID, model.TicketStatusOpen, model.TicketStatusResolved, &now); err != nil {
		t.Fatalf("UpdateStatus ke RESOLVED gagal: %v", err)
	}

	jwtMgr := helper.NewJWTManager("rahasia-uji-integrasi-csat-32-karakter!", "lapor-kampus", 15*time.Minute)
	runTicketTx := func(txCtx context.Context, fn func(service.TicketTxRepos) error) error {
		return txManager.WithTx(txCtx, func(tx pgx.Tx) error {
			return fn(service.TicketTxRepos{
				Tickets:     repository.NewTicketRepository(tx),
				Events:      repository.NewTicketEventRepository(tx),
				Outbox:      repository.NewTicketOutboxRepository(tx),
				Escalations: repository.NewEscalationRepository(tx),
			})
		})
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	app := config.NewApp(logger, route.Dependencies{
		Pool:        pool,
		Mongo:       mongoClient,
		JWT:         jwtMgr,
		Permissions: helper.DefaultPermissionSet(),
		Ticket: service.NewTicketService(
			runTicketTx, catRepo, ticketRepo, repository.NewRecipientRepository(pool), 10,
		),
		CSAT:    service.NewCSATService(ticketRepo, csatRepo),
		AppName: "LaporKampus",
		Env:     "test",
		Version: config.Version,
	})

	ownerToken, err := jwtMgr.GenerateAccess(owner.ID, owner.Username, owner.Role)
	if err != nil {
		t.Fatalf("GenerateAccess owner gagal: %v", err)
	}
	otherToken, err := jwtMgr.GenerateAccess(otherMhs.ID, otherMhs.Username, otherMhs.Role)
	if err != nil {
		t.Fatalf("GenerateAccess otherMhs gagal: %v", err)
	}

	// 1. Mahasiswa lain -> 404 anti-leak
	statusOther, _ := doAuthPost(t, app, fmt.Sprintf("/api/v1/tickets/%d/csat", resolvedTicket.ID), otherToken, `{"score":5}`)
	if statusOther != http.StatusNotFound {
		t.Fatalf("mahasiswa lain status = %d, ingin 404", statusOther)
	}

	// 2. Tiket berstatus OPEN -> 422
	statusOpen, _ := doAuthPost(t, app, fmt.Sprintf("/api/v1/tickets/%d/csat", openTicket.ID), ownerToken, `{"score":5}`)
	if statusOpen != http.StatusUnprocessableEntity {
		t.Fatalf("tiket OPEN status = %d, ingin 422", statusOpen)
	}

	// 3. Dua request paralel pada tiket RESOLVED -> tepat satu 201 dan satu 409 CSAT_ALREADY_SUBMITTED
	var (
		wg        sync.WaitGroup
		start     = make(chan struct{})
		okCount   atomic.Int32
		dupCount  atomic.Int32
		failNotes = make(chan string, 2)
	)
	endpoint := fmt.Sprintf("/api/v1/tickets/%d/csat", resolvedTicket.ID)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start

			code, body := doAuthPost(t, app, endpoint, ownerToken, `{"score":5,"comment":"Mantap sekali"}`)
			switch code {
			case http.StatusCreated:
				okCount.Add(1)
			case http.StatusConflict:
				var errResp model.ErrorResponse
				if err := json.Unmarshal(body, &errResp); err != nil || errResp.Code != "CSAT_ALREADY_SUBMITTED" {
					failNotes <- fmt.Sprintf("409 code tidak sesuai: %s", string(body))
					return
				}
				dupCount.Add(1)
			default:
				failNotes <- fmt.Sprintf("status HTTP tidak terduga %d: %s", code, string(body))
			}
		}()
	}
	close(start)
	wg.Wait()
	close(failNotes)

	for note := range failNotes {
		t.Fatal(note)
	}
	t.Logf("hasil HTTP paralel POST /tickets/%d/csat: 201=%d, 409_CSAT_ALREADY_SUBMITTED=%d",
		resolvedTicket.ID, okCount.Load(), dupCount.Load())
	if okCount.Load() != 1 || dupCount.Load() != 1 {
		t.Fatalf("hasil HTTP paralel: 201=%d, 409=%d; ingin tepat 1 dan 1", okCount.Load(), dupCount.Load())
	}

	// 4. GET /tickets/:id/csat tidak terdaftar -> 404/405 (immutable, tanpa GET/PUT/PATCH/DELETE)
	getReq := httptest.NewRequestWithContext(context.Background(), http.MethodGet, endpoint, nil)
	getReq.Header.Set("Authorization", "Bearer "+ownerToken)
	getResp, err := app.Test(getReq, -1)
	if err != nil {
		t.Fatalf("GET csat request gagal: %v", err)
	}
	_ = getResp.Body.Close()
	if getResp.StatusCode == http.StatusOK {
		t.Fatal("GET /tickets/:id/csat tidak boleh tersedia")
	}
}

func doAuthPost(t *testing.T, app *fiber.App, path, token, body string) (int, []byte) {
	t.Helper()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatalf("request %s gagal: %v", path, err)
	}
	defer func() { _ = resp.Body.Close() }()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("membaca respons %s gagal: %v", path, err)
	}
	return resp.StatusCode, raw
}
