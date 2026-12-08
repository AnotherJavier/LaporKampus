//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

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

func setupDashboardPostgres(t *testing.T) *pgxpool.Pool {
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
			applyDashboardMigration(t, ctx, pool, file)
		}
	}

	applyDashboardMigration(t, ctx, pool, "000005_dashboard_indexes.up.sql")

	var hasTokenVer bool
	if err := pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM information_schema.columns
			WHERE table_schema = 'public' AND table_name = 'users' AND column_name = 'token_version'
		)`).Scan(&hasTokenVer); err != nil {
		t.Fatalf("gagal mengecek kolom token_version: %v", err)
	}
	if !hasTokenVer {
		applyDashboardMigration(t, ctx, pool, "000006_user_token_version.up.sql")
	}

	resetDashboardPostgres(t, pool)
	t.Cleanup(func() {
		resetDashboardPostgres(t, pool)
	})

	return pool
}

func applyDashboardMigration(t *testing.T, ctx context.Context, pool *pgxpool.Pool, file string) {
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

func resetDashboardPostgres(t *testing.T, pool *pgxpool.Pool) {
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

func setupOptionalDashboardMongo(t *testing.T) (*mongo.Client, *mongo.Database) {
	t.Helper()
	_ = godotenv.Load(filepath.Join("..", "..", ".env"))
	config.LoadEnv()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client, err := database.NewMongoClient(ctx)
	if err != nil {
		if os.Getenv("REQUIRE_MONGO") == "1" {
			t.Fatalf("gagal terhubung ke MongoDB untuk integration test: %v", err)
		}
		t.Skipf("MongoDB tidak tersedia (%v), melewati integration test CSAT dasbor", err)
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

type seedTicketRow struct {
	code       string
	categoryID int
	requester  int
	assignee   *int
	priority   model.TicketPriority
	status     model.TicketStatus
	dueAt      time.Time
	resolvedAt *time.Time
	createdAt  time.Time
}

func insertSeedTicket(t *testing.T, ctx context.Context, pool *pgxpool.Pool, row seedTicketRow) {
	t.Helper()
	const q = `
		INSERT INTO tickets (
			code, category_id, requester_id, assignee_id, priority, status,
			subject, description, due_at, resolved_at, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $11)
	`
	if _, err := pool.Exec(ctx, q,
		row.code,
		row.categoryID,
		row.requester,
		row.assignee,
		string(row.priority),
		string(row.status),
		"Subjek "+row.code,
		"Deskripsi "+row.code,
		row.dueAt.UTC(),
		row.resolvedAt,
		row.createdAt.UTC(),
	); err != nil {
		t.Fatalf("gagal menyisipkan tiket seed %s: %v", row.code, err)
	}
}

func TestDashboardRepository_PostgresSummaryAndAgents(t *testing.T) {
	pool := setupDashboardPostgres(t)
	ctx := context.Background()

	userRepo := repository.NewUserRepository(pool)
	catRepo := repository.NewCategoryRepository(pool)
	dashRepo := repository.NewDashboardRepository(pool)

	createUser := func(username, role string) int {
		u, err := userRepo.Create(ctx, model.UserCredential{
			Username:     username,
			Email:        username + "@kampus.ac.id",
			PasswordHash: "$2a$12$hashedpasswordcontoh", //nolint:gosec // test fixture
			Role:         role,
			IsActive:     true,
		})
		if err != nil {
			t.Fatalf("seed user %s gagal: %v", username, err)
		}
		return u.ID
	}

	reqID := createUser("mhs.dash", model.RoleMahasiswa)
	agenAlpha := createUser("agen.alpha", model.RoleAgen)
	agenBeta := createUser("agen.beta", model.RoleAgen)
	agenGamma := createUser("agen.gamma", model.RoleAgen)
	spvDelta := createUser("spv.delta", model.RoleSupervisor)
	_ = createUser("agen.idle", model.RoleAgen) // tidak punya tiket pada rentang

	catAkademik, err := catRepo.Create(ctx, model.Category{Name: "Akademik", SLAHours: 24, IsActive: true})
	if err != nil {
		t.Fatalf("seed category Akademik gagal: %v", err)
	}
	catSarpras, err := catRepo.Create(ctx, model.Category{Name: "Sarpras", SLAHours: 48, IsActive: true})
	if err != nil {
		t.Fatalf("seed category Sarpras gagal: %v", err)
	}

	// Rentang laporan: [2026-12-01 00:00:00 UTC, 2026-12-05 23:59:59.999999 UTC]
	from := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 12, 5, 23, 59, 59, int(999999*time.Microsecond), time.UTC)
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)

	tPtr := func(ts time.Time) *time.Time {
		u := ts.UTC()
		return &u
	}
	iPtr := func(id int) *int { return &id }

	seeds := []seedTicketRow{
		// 1. OPEN aktif, due_at sudah lewat (< now) -> masuk volume OPEN + overdue
		{
			code: "TKT-001", categoryID: catAkademik.ID, requester: reqID, assignee: nil,
			priority: model.PriorityHigh, status: model.TicketStatusOpen,
			createdAt: from.Add(2 * time.Hour), dueAt: from.Add(26 * time.Hour),
		},
		// 2. ASSIGNED aktif, belum overdue (due_at > now) -> agen.alpha
		{
			code: "TKT-002", categoryID: catAkademik.ID, requester: reqID, assignee: iPtr(agenAlpha),
			priority: model.PriorityNormal, status: model.TicketStatusAssigned,
			createdAt: from.Add(4 * time.Hour), dueAt: now.Add(12 * time.Hour),
		},
		// 3. RESOLVED tepat di batas bawah `from` dan tepat pada `due_at` (on_time, 6 jam) -> agen.alpha
		{
			code: "TKT-003", categoryID: catAkademik.ID, requester: reqID, assignee: iPtr(agenAlpha),
			priority: model.PriorityHigh, status: model.TicketStatusResolved,
			createdAt: from.Add(-6 * time.Hour), dueAt: from, resolvedAt: tPtr(from),
		},
		// 4. CLOSED on_time (4 jam), dibuat dan selesai di dalam rentang -> agen.alpha
		{
			code: "TKT-004", categoryID: catSarpras.ID, requester: reqID, assignee: iPtr(agenAlpha),
			priority: model.PriorityNormal, status: model.TicketStatusClosed,
			createdAt: from.Add(24 * time.Hour), dueAt: from.Add(48 * time.Hour), resolvedAt: tPtr(from.Add(28 * time.Hour)),
		},
		// 5. RESOLVED breached (30 jam, due 24 jam) -> agen.alpha
		{
			code: "TKT-005", categoryID: catAkademik.ID, requester: reqID, assignee: iPtr(agenAlpha),
			priority: model.PriorityHigh, status: model.TicketStatusResolved,
			createdAt: from.Add(48 * time.Hour), dueAt: from.Add(72 * time.Hour), resolvedAt: tPtr(from.Add(78 * time.Hour)),
		},
		// 6. IN_PROGRESS aktif & overdue (created sebelum rentang, tetap terhitung overdue karena aktif & due_at < now) -> agen.beta
		{
			code: "TKT-006", categoryID: catSarpras.ID, requester: reqID, assignee: iPtr(agenBeta),
			priority: model.PriorityUrgent, status: model.TicketStatusInProgress,
			createdAt: from.Add(-48 * time.Hour), dueAt: from.Add(-12 * time.Hour),
		},
		// 7. RESOLVED on_time (10 jam) tepat di batas atas `to` -> agen.beta
		{
			code: "TKT-007", categoryID: catSarpras.ID, requester: reqID, assignee: iPtr(agenBeta),
			priority: model.PriorityUrgent, status: model.TicketStatusResolved,
			createdAt: to.Add(-10 * time.Hour), dueAt: to, resolvedAt: tPtr(to),
		},
		// 8. WAITING_USER aktif, tidak overdue -> agen.gamma (assigned=1, resolved=0 -> compliance 0%)
		{
			code: "TKT-008", categoryID: catAkademik.ID, requester: reqID, assignee: iPtr(agenGamma),
			priority: model.PriorityLow, status: model.TicketStatus("WAITING_USER"),
			createdAt: from.Add(10 * time.Hour), dueAt: now.Add(24 * time.Hour),
		},
		// 9. CLOSED on_time (2 jam) -> spv.delta (100% compliance, 1 resolved -> urut setelah agen.beta)
		{
			code: "TKT-009", categoryID: catAkademik.ID, requester: reqID, assignee: iPtr(spvDelta),
			priority: model.PriorityNormal, status: model.TicketStatusClosed,
			createdAt: from.Add(12 * time.Hour), dueAt: from.Add(36 * time.Hour), resolvedAt: tPtr(from.Add(14 * time.Hour)),
		},
		// 10. RESOLVED sebelum `from` -> di luar rentang untuk volume maupun SLA
		{
			code: "TKT-010", categoryID: catAkademik.ID, requester: reqID, assignee: iPtr(agenGamma),
			priority: model.PriorityHigh, status: model.TicketStatusResolved,
			createdAt: from.Add(-20 * time.Hour), dueAt: from.Add(-5 * time.Hour), resolvedAt: tPtr(from.Add(-10 * time.Hour)),
		},
	}

	for _, s := range seeds {
		insertSeedTicket(t, ctx, pool, s)
	}

	// 1. Uji Summary tanpa filter tambahan
	summary, err := dashRepo.Summary(ctx, model.DashboardFilter{From: from, To: to}, now)
	if err != nil {
		t.Fatalf("Summary tanpa filter gagal: %v", err)
	}

	// Tiket dengan created_at in [from, to]: TKT-001, 002, 004, 005, 007, 008, 009 = 7 tiket
	// Status: OPEN=1 (001), ASSIGNED=1 (002), IN_PROGRESS=0, WAITING_USER=1 (008), RESOLVED=2 (005, 007), CLOSED=2 (004, 009)
	// Overdue (aktif & due_at < now): TKT-001 dan TKT-006 = 2
	wantTickets := model.TicketStatusCounts{
		Total:       7,
		Open:        1,
		Assigned:    1,
		InProgress:  0,
		WaitingUser: 1,
		Resolved:    2,
		Closed:      2,
		Overdue:     2,
	}
	if summary.Tickets != wantTickets {
		t.Fatalf("summary.Tickets = %+v, ingin %+v", summary.Tickets, wantTickets)
	}

	// SLA (resolved_at in [from, to]): TKT-003 (on_time), 004 (on_time), 005 (breached), 007 (on_time), 009 (on_time)
	// Resolved=5, OnTime=4, Breached=1, CompliancePct = 4/5 * 100 = 80.0
	wantSLA := model.SLAStats{
		Resolved:      5,
		OnTime:        4,
		Breached:      1,
		CompliancePct: 80,
	}
	if summary.SLA != wantSLA {
		t.Fatalf("summary.SLA = %+v, ingin %+v", summary.SLA, wantSLA)
	}

	// 2. Uji Agents ordering & perhitungan
	agents, err := dashRepo.Agents(ctx, model.DashboardFilter{From: from, To: to})
	if err != nil {
		t.Fatalf("Agents tanpa filter gagal: %v", err)
	}
	// Harus ada 4 user (agen.beta, spv.delta, agen.alpha, agen.gamma); agen.idle tidak muncul
	if len(agents) != 4 {
		t.Fatalf("len(agents) = %d, ingin 4: %+v", len(agents), agents)
	}

	// Urutan: compliance_pct DESC, resolved DESC, username ASC
	// 1) agen.beta: assigned=1 (007), resolved=1 (007), on_time=1, compliance=100, avg=10.0
	// 2) spv.delta: assigned=1 (009), resolved=1 (009), on_time=1, compliance=100, avg=2.0 (tie compliance=100 & resolved=1, "agen.beta" < "spv.delta")
	// 3) agen.alpha: assigned=3 (002,004,005), resolved=3 (003,004,005), on_time=2 (003,004), breached=1 (005), compliance=66.67, avg=(6+4+30)/3=13.33
	// 4) agen.gamma: assigned=1 (008), resolved=0, compliance=0, avg=0
	wantAgents := []model.AgentPerformance{
		{AgentID: agenBeta, Username: "agen.beta", Assigned: 1, Resolved: 1, OnTime: 1, Breached: 0, CompliancePct: 100, AvgResolutionHours: 10},
		{AgentID: spvDelta, Username: "spv.delta", Assigned: 1, Resolved: 1, OnTime: 1, Breached: 0, CompliancePct: 100, AvgResolutionHours: 2},
		{AgentID: agenAlpha, Username: "agen.alpha", Assigned: 3, Resolved: 3, OnTime: 2, Breached: 1, CompliancePct: 66.67, AvgResolutionHours: 13.33},
		{AgentID: agenGamma, Username: "agen.gamma", Assigned: 1, Resolved: 0, OnTime: 0, Breached: 0, CompliancePct: 0, AvgResolutionHours: 0},
	}
	for i, want := range wantAgents {
		if agents[i] != want {
			t.Fatalf("agents[%d] = %+v, ingin %+v", i, agents[i], want)
		}
	}

	// 3. Uji konsistensi filter priority=HIGH & category_id=catAkademik
	prioHigh := model.PriorityHigh
	filteredSummary, err := dashRepo.Summary(ctx, model.DashboardFilter{
		From:       from,
		To:         to,
		Priority:   &prioHigh,
		CategoryID: &catAkademik.ID,
	}, now)
	if err != nil {
		t.Fatalf("Summary berfilter gagal: %v", err)
	}
	// Tiket HIGH + Akademik:
	// - created_at in range: TKT-001 (OPEN, overdue), TKT-005 (RESOLVED) -> Total=2, Open=1, Resolved=1, Overdue=1
	// - resolved_at in range: TKT-003 (on_time), TKT-005 (breached) -> SLA Resolved=2, OnTime=1, Breached=1, CompliancePct=50
	if filteredSummary.Tickets.Total != 2 || filteredSummary.Tickets.Open != 1 ||
		filteredSummary.Tickets.Resolved != 1 || filteredSummary.Tickets.Overdue != 1 {
		t.Fatalf("filteredSummary.Tickets = %+v, tidak sesuai", filteredSummary.Tickets)
	}
	if filteredSummary.SLA.Resolved != 2 || filteredSummary.SLA.OnTime != 1 ||
		filteredSummary.SLA.Breached != 1 || filteredSummary.SLA.CompliancePct != 50 {
		t.Fatalf("filteredSummary.SLA = %+v, tidak sesuai", filteredSummary.SLA)
	}

	// 4. Uji denominator kosong -> compliance_pct = 0
	emptySummary, err := dashRepo.Summary(ctx, model.DashboardFilter{
		From: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC),
		To:   time.Date(2025, 1, 2, 0, 0, 0, 0, time.UTC),
	}, now)
	if err != nil {
		t.Fatalf("Summary kosong gagal: %v", err)
	}
	if emptySummary.SLA.Resolved != 0 || emptySummary.SLA.CompliancePct != 0 {
		t.Fatalf("emptySummary.SLA = %+v, ingin 0", emptySummary.SLA)
	}
}

func TestDashboardEndpoint_PostgresAuthAndTimezone(t *testing.T) {
	pool := setupDashboardPostgres(t)
	ctx := context.Background()

	userRepo := repository.NewUserRepository(pool)
	spv, err := userRepo.Create(ctx, model.UserCredential{
		Username:     "spv.endpoint",
		Email:        "spv.endpoint@kampus.ac.id",
		PasswordHash: "$2a$12$hashedpasswordcontoh", //nolint:gosec // test fixture
		Role:         model.RoleSupervisor,
		IsActive:     true,
	})
	if err != nil {
		t.Fatalf("seed supervisor gagal: %v", err)
	}
	mhs, err := userRepo.Create(ctx, model.UserCredential{
		Username:     "mhs.endpoint",
		Email:        "mhs.endpoint@kampus.ac.id",
		PasswordHash: "$2a$12$hashedpasswordcontoh", //nolint:gosec // test fixture
		Role:         model.RoleMahasiswa,
		IsActive:     true,
	})
	if err != nil {
		t.Fatalf("seed mahasiswa gagal: %v", err)
	}

	loc, err := service.LoadDashboardTimezone("Asia/Jakarta")
	if err != nil {
		t.Fatalf("LoadDashboardTimezone gagal: %v", err)
	}

	jwtMgr := helper.NewJWTManager("rahasia-uji-integrasi-dash-32-karakter!", "lapor-kampus", 15*time.Minute)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	app := config.NewApp(logger, route.Dependencies{
		Pool:        pool,
		JWT:         jwtMgr,
		Permissions: helper.DefaultPermissionSet(),
		Dashboard:   service.NewDashboardService(repository.NewDashboardRepository(pool), nil, loc),
		AppName:     "LaporKampus",
		Env:         "test",
		Version:     config.Version,
	})

	spvToken, err := jwtMgr.GenerateAccess(spv.ID, spv.Username, spv.Role)
	if err != nil {
		t.Fatalf("GenerateAccess spv gagal: %v", err)
	}
	mhsToken, err := jwtMgr.GenerateAccess(mhs.ID, mhs.Username, mhs.Role)
	if err != nil {
		t.Fatalf("GenerateAccess mhs gagal: %v", err)
	}

	// Mahasiswa tidak punya permission dashboard:read -> 403
	reqMhs := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/dashboard/summary", nil)
	reqMhs.Header.Set("Authorization", "Bearer "+mhsToken)
	respMhs, err := app.Test(reqMhs, -1)
	if err != nil {
		t.Fatalf("request mhs gagal: %v", err)
	}
	_ = respMhs.Body.Close()
	if respMhs.StatusCode != http.StatusForbidden {
		t.Fatalf("mahasiswa status = %d, ingin 403", respMhs.StatusCode)
	}

	// Supervisor akses GET /api/v1/dashboard/summary -> 200
	reqSpv := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/dashboard/summary?from=2026-12-01&to=2026-12-08", nil)
	reqSpv.Header.Set("Authorization", "Bearer "+spvToken)
	respSpv, err := app.Test(reqSpv, -1)
	if err != nil {
		t.Fatalf("request spv gagal: %v", err)
	}
	defer func() { _ = respSpv.Body.Close() }()

	if respSpv.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(respSpv.Body)
		t.Fatalf("supervisor status = %d, ingin 200, body: %s", respSpv.StatusCode, string(raw))
	}

	var parsed struct {
		Success bool                   `json:"success"`
		Data    model.DashboardSummary `json:"data"`
	}
	if err := json.NewDecoder(respSpv.Body).Decode(&parsed); err != nil {
		t.Fatalf("decode summary gagal: %v", err)
	}
	if !parsed.Success || parsed.Data.Range.Timezone != "Asia/Jakarta" {
		t.Fatalf("summary response tidak sesuai: %+v", parsed)
	}
}

func TestDashboardEndpoint_MongoCSATMerge(t *testing.T) {
	mongoClient, mongoDB := setupOptionalDashboardMongo(t)
	pool := setupDashboardPostgres(t)
	ctx := context.Background()

	csatRepo := repository.NewCSATRepository(mongoDB)
	if err := csatRepo.EnsureIndexes(ctx); err != nil {
		t.Fatalf("EnsureIndexes gagal: %v", err)
	}

	// 2026-12-02 10:00 WIB = 2026-12-02 03:00 UTC (masuk rentang 2026-12-01..2026-12-05 WIB)
	inRange1 := time.Date(2026, 12, 2, 3, 0, 0, 0, time.UTC)
	// 2026-12-05 23:30 WIB = 2026-12-05 16:30 UTC (masuk rentang karena to inklusif akhir hari WIB)
	inRange2 := time.Date(2026, 12, 5, 16, 30, 0, 0, time.UTC)
	// 2026-12-06 00:00 WIB = 2026-12-05 17:00 UTC (di luar batas atas eksklusif)
	outOfRange := time.Date(2026, 12, 5, 17, 0, 0, 0, time.UTC)

	for i, item := range []struct {
		score int
		ts    time.Time
	}{
		{5, inRange1},
		{4, inRange2},
		{1, outOfRange},
	} {
		if _, err := csatRepo.Create(ctx, model.CSATReview{
			TicketID:  900 + i,
			Score:     item.score,
			CreatedAt: item.ts,
		}); err != nil {
			t.Fatalf("seed csat %d gagal: %v", i, err)
		}
	}

	userRepo := repository.NewUserRepository(pool)
	admin, err := userRepo.Create(ctx, model.UserCredential{
		Username:     "admin.dash",
		Email:        "admin.dash@kampus.ac.id",
		PasswordHash: "$2a$12$hashedpasswordcontoh", //nolint:gosec // test fixture
		Role:         model.RoleAdmin,
		IsActive:     true,
	})
	if err != nil {
		t.Fatalf("seed admin gagal: %v", err)
	}

	loc, _ := service.LoadDashboardTimezone("Asia/Jakarta")
	jwtMgr := helper.NewJWTManager("rahasia-uji-integrasi-dash-32-karakter!", "lapor-kampus", 15*time.Minute)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	app := config.NewApp(logger, route.Dependencies{
		Pool:        pool,
		Mongo:       mongoClient,
		JWT:         jwtMgr,
		Permissions: helper.DefaultPermissionSet(),
		Dashboard:   service.NewDashboardService(repository.NewDashboardRepository(pool), csatRepo, loc),
		AppName:     "LaporKampus",
		Env:         "test",
		Version:     config.Version,
	})

	adminToken, err := jwtMgr.GenerateAccess(admin.ID, admin.Username, admin.Role)
	if err != nil {
		t.Fatalf("GenerateAccess admin gagal: %v", err)
	}

	req := httptest.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("/api/v1/dashboard/summary?from=%s&to=%s", "2026-12-01", "2026-12-05"), nil)
	req.Header.Set("Authorization", "Bearer "+adminToken)
	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatalf("request summary gagal: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("status = %d, ingin 200, body: %s", resp.StatusCode, string(raw))
	}

	var parsed struct {
		Data model.DashboardSummary `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		t.Fatalf("decode gagal: %v", err)
	}
	if parsed.Data.CSAT.Reviews != 2 || parsed.Data.CSAT.Average != 4.5 {
		t.Fatalf("CSAT merged = %+v, ingin {Reviews:2, Average:4.5}", parsed.Data.CSAT)
	}
}
