//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/app/repository"
	"github.com/vyerru/lapor-kampus/app/service"
	"github.com/vyerru/lapor-kampus/config"
	"github.com/vyerru/lapor-kampus/database"
	"github.com/vyerru/lapor-kampus/helper"
	"github.com/vyerru/lapor-kampus/route"
)

// N3 role matrix: memverifikasi matriks izin empat peran lewat aplikasi
// lengkap (Fiber + route + service + PostgreSQL). Fokus uji ini adalah
// keputusan otorisasi per endpoint; aturan bisnis yang lebih dalam sudah
// diuji pada berkas masing-masing domain.
//
// Test memakai database berakhiran _test (guard F13b) dan tidak membutuhkan
// Mongo/Redis karena route pesan/CSAT tidak dirakit dan rate limiter nil.
func TestN3RoleMatrix(t *testing.T) {
	pool := setupN3RoleMatrixPool(t)
	app, jwt := newN3RoleMatrixApp(t, pool)
	ctx := context.Background()

	category := n3SeedCategory(t, pool, "Layanan Demo N3", 24)

	mhsA := n3SeedUserWithToken(t, pool, jwt, "mhs.matrix.a", model.RoleMahasiswa)
	mhsB := n3SeedUserWithToken(t, pool, jwt, "mhs.matrix.b", model.RoleMahasiswa)
	agent := n3SeedUserWithToken(t, pool, jwt, "agen.matrix", model.RoleAgen)
	supervisor := n3SeedUserWithToken(t, pool, jwt, "sup.matrix", model.RoleSupervisor)
	admin := n3SeedUserWithToken(t, pool, jwt, "admin.matrix", model.RoleAdmin)

	ticketA := n3SeedTicket(t, pool, category.ID, mhsA.User.ID, nil, model.TicketStatusOpen, "Tiket mahasiswa A")
	ticketB := n3SeedTicket(t, pool, category.ID, mhsB.User.ID, nil, model.TicketStatusOpen, "Tiket mahasiswa B")
	ticketC := n3SeedTicket(t, pool, category.ID, mhsA.User.ID, nil, model.TicketStatusOpen, "Tiket untuk admin")
	assignedTicket := n3SeedTicket(t, pool, category.ID, mhsA.User.ID, &agent.User.ID, model.TicketStatusAssigned, "Tiket sudah ditugaskan")
	escalationA := n3SeedTicket(t, pool, category.ID, mhsA.User.ID, &agent.User.ID, model.TicketStatusAssigned, "Tiket eskalasi supervisor")
	escalationB := n3SeedTicket(t, pool, category.ID, mhsA.User.ID, &agent.User.ID, model.TicketStatusInProgress, "Tiket eskalasi admin")

	// Tiket selesai untuk dasbor: RESOLVED dengan resolved_at <= due_at.
	resolved := n3SeedTicket(t, pool, category.ID, mhsA.User.ID, &agent.User.ID, model.TicketStatusOpen, "Tiket selesai")
	resolvedAt := time.Now().UTC()
	if _, err := repository.NewTicketRepository(pool).UpdateStatus(
		ctx, resolved.ID, model.TicketStatusOpen, model.TicketStatusResolved, &resolvedAt,
	); err != nil {
		t.Fatalf("menyelesaikan tiket seed gagal: %v", err)
	}

	t.Run("tanpa token ditolak 401", func(t *testing.T) {
		resp := n3Request(t, app, http.MethodGet, "/api/v1/tickets", "", "")
		n3ExpectError(t, resp, http.StatusUnauthorized, "UNAUTHORIZED")
	})

	t.Run("semua peran dapat membaca daftar tiket", func(t *testing.T) {
		for _, actor := range []n3Actor{mhsA, mhsB, agent, supervisor, admin} {
			resp := n3Request(t, app, http.MethodGet, "/api/v1/tickets", actor.Token, "")
			n3ExpectSuccess(t, resp, http.StatusOK)
		}
	})

	t.Run("mahasiswa hanya melihat tiket miliknya", func(t *testing.T) {
		resp := n3Request(t, app, http.MethodGet, "/api/v1/tickets", mhsA.Token, "")
		body := n3ReadSuccess(t, resp, http.StatusOK)
		var list []model.Ticket
		if err := json.Unmarshal(body.Data, &list); err != nil {
			t.Fatalf("data daftar tiket bukan array tiket: %v", err)
		}
		if len(list) == 0 {
			t.Fatal("mahasiswa A harus melihat tiketnya sendiri")
		}
		for _, ticket := range list {
			if ticket.RequesterID != mhsA.User.ID {
				t.Fatalf("mahasiswa A melihat tiket milik user %d", ticket.RequesterID)
			}
		}
	})

	t.Run("detail tiket milik orang lain dijawab 404", func(t *testing.T) {
		own := n3Request(t, app, http.MethodGet, fmt.Sprintf("/api/v1/tickets/%d", ticketA.ID), mhsA.Token, "")
		n3ExpectSuccess(t, own, http.StatusOK)

		foreign := n3Request(t, app, http.MethodGet, fmt.Sprintf("/api/v1/tickets/%d", ticketB.ID), mhsA.Token, "")
		n3ExpectError(t, foreign, http.StatusNotFound, "NOT_FOUND")
	})

	t.Run("penugasan hanya untuk agen supervisor admin", func(t *testing.T) {
		denied := []n3Actor{mhsA, mhsB}
		for _, actor := range denied {
			resp := n3Request(t, app, http.MethodPost,
				fmt.Sprintf("/api/v1/tickets/%d/assign", ticketB.ID), actor.Token,
				fmt.Sprintf(`{"assignee_id":%d}`, agent.User.ID))
			n3ExpectError(t, resp, http.StatusForbidden, "FORBIDDEN")
		}

		allowed := n3Request(t, app, http.MethodPost,
			fmt.Sprintf("/api/v1/tickets/%d/assign", ticketB.ID), agent.Token,
			fmt.Sprintf(`{"assignee_id":%d}`, agent.User.ID))
		n3ExpectSuccess(t, allowed, http.StatusOK)

		bySupervisor := n3Request(t, app, http.MethodPost,
			fmt.Sprintf("/api/v1/tickets/%d/assign", ticketA.ID), supervisor.Token,
			fmt.Sprintf(`{"assignee_id":%d}`, agent.User.ID))
		n3ExpectSuccess(t, bySupervisor, http.StatusOK)

		byAdmin := n3Request(t, app, http.MethodPost,
			fmt.Sprintf("/api/v1/tickets/%d/assign", ticketC.ID), admin.Token,
			fmt.Sprintf(`{"assignee_id":%d}`, agent.User.ID))
		n3ExpectSuccess(t, byAdmin, http.StatusOK)
	})

	t.Run("transisi status mengikuti peran", func(t *testing.T) {
		// Mahasiswa boleh memanggil endpoint (punya ticket:close) tetapi
		// transisi ASSIGNED -> CLOSED bukan haknya: 422, bukan 403.
		mhsDenied := n3Request(t, app, http.MethodPatch,
			fmt.Sprintf("/api/v1/tickets/%d/status", assignedTicket.ID), mhsA.Token,
			`{"status":"CLOSED"}`)
		n3ExpectError(t, mhsDenied, http.StatusUnprocessableEntity, "INVALID_TRANSITION")

		inProgress := n3Request(t, app, http.MethodPatch,
			fmt.Sprintf("/api/v1/tickets/%d/status", assignedTicket.ID), agent.Token,
			`{"status":"IN_PROGRESS"}`)
		n3ExpectSuccess(t, inProgress, http.StatusOK)

		waiting := n3Request(t, app, http.MethodPatch,
			fmt.Sprintf("/api/v1/tickets/%d/status", assignedTicket.ID), agent.Token,
			`{"status":"WAITING_USER"}`)
		n3ExpectSuccess(t, waiting, http.StatusOK)

		// Balasan pemohon membuka kembali tiket.
		reopen := n3Request(t, app, http.MethodPatch,
			fmt.Sprintf("/api/v1/tickets/%d/status", assignedTicket.ID), mhsA.Token,
			`{"status":"IN_PROGRESS"}`)
		n3ExpectSuccess(t, reopen, http.StatusOK)

		resolve := n3Request(t, app, http.MethodPatch,
			fmt.Sprintf("/api/v1/tickets/%d/status", assignedTicket.ID), agent.Token,
			`{"status":"RESOLVED"}`)
		n3ExpectSuccess(t, resolve, http.StatusOK)

		// Supervisor menutup tiket yang sudah RESOLVED.
		closeResp := n3Request(t, app, http.MethodPatch,
			fmt.Sprintf("/api/v1/tickets/%d/status", resolved.ID), supervisor.Token,
			`{"status":"CLOSED"}`)
		n3ExpectSuccess(t, closeResp, http.StatusOK)
	})

	t.Run("eskalasi hanya supervisor dan admin", func(t *testing.T) {
		body := `{"reason":"Pelanggan menunggu lebih dari satu hari"}`
		for _, actor := range []n3Actor{mhsA, agent} {
			resp := n3Request(t, app, http.MethodPost,
				fmt.Sprintf("/api/v1/tickets/%d/escalate", escalationA.ID), actor.Token, body)
			n3ExpectError(t, resp, http.StatusForbidden, "FORBIDDEN")
		}

		before, err := repository.NewTicketRepository(pool).FindByID(ctx, escalationA.ID)
		if err != nil {
			t.Fatalf("membaca tiket sebelum eskalasi gagal: %v", err)
		}

		escalated := n3Request(t, app, http.MethodPost,
			fmt.Sprintf("/api/v1/tickets/%d/escalate", escalationA.ID), supervisor.Token, body)
		bodyBytes := n3ReadSuccess(t, escalated, http.StatusOK)
		var result model.EscalationResult
		if err := json.Unmarshal(bodyBytes.Data, &result); err != nil {
			t.Fatalf("data eskalasi tidak valid: %v", err)
		}
		if result.Ticket.Priority != model.PriorityHigh {
			t.Fatalf("prioritas setelah eskalasi = %s, ingin HIGH", result.Ticket.Priority)
		}
		if !result.Ticket.DueAt.Equal(before.DueAt) {
			t.Fatalf("due_at berubah: sebelum %s sesudah %s", before.DueAt, result.Ticket.DueAt)
		}

		// Cooldown manual 1 jam: permintaan kedua pada tiket yang sama ditolak.
		cooldown := n3Request(t, app, http.MethodPost,
			fmt.Sprintf("/api/v1/tickets/%d/escalate", escalationA.ID), supervisor.Token, body)
		n3ExpectError(t, cooldown, http.StatusConflict, "ESCALATION_COOLDOWN")

		byAdmin := n3Request(t, app, http.MethodPost,
			fmt.Sprintf("/api/v1/tickets/%d/escalate", escalationB.ID), admin.Token, body)
		n3ExpectSuccess(t, byAdmin, http.StatusOK)
	})

	t.Run("dasbor hanya supervisor dan admin", func(t *testing.T) {
		for _, actor := range []n3Actor{mhsA, agent} {
			for _, path := range []string{"/api/v1/dashboard/summary", "/api/v1/dashboard/agents"} {
				resp := n3Request(t, app, http.MethodGet, path, actor.Token, "")
				n3ExpectError(t, resp, http.StatusForbidden, "FORBIDDEN")
			}
		}

		for _, actor := range []n3Actor{supervisor, admin} {
			summary := n3Request(t, app, http.MethodGet, "/api/v1/dashboard/summary", actor.Token, "")
			body := n3ReadSuccess(t, summary, http.StatusOK)
			var data model.DashboardSummary
			if err := json.Unmarshal(body.Data, &data); err != nil {
				t.Fatalf("ringkasan dasbor tidak valid: %v", err)
			}
			if data.SLA.Resolved < 1 {
				t.Fatalf("SLA resolved = %d, ingin minimal 1", data.SLA.Resolved)
			}
			if data.SLA.OnTime < 1 {
				t.Fatalf("SLA on_time = %d, ingin minimal 1", data.SLA.OnTime)
			}

			agents := n3Request(t, app, http.MethodGet, "/api/v1/dashboard/agents", actor.Token, "")
			n3ExpectSuccess(t, agents, http.StatusOK)
		}
	})

	t.Run("kategori dan pengguna hanya dikelola admin", func(t *testing.T) {
		payload := `{"name":"Kategori Baru N3","description":"uji matriks","sla_hours":12}`
		for _, actor := range []n3Actor{mhsA, agent, supervisor} {
			resp := n3Request(t, app, http.MethodPost, "/api/v1/categories", actor.Token, payload)
			n3ExpectError(t, resp, http.StatusForbidden, "FORBIDDEN")
			list := n3Request(t, app, http.MethodGet, "/api/v1/users", actor.Token, "")
			n3ExpectError(t, list, http.StatusForbidden, "FORBIDDEN")
		}

		created := n3Request(t, app, http.MethodPost, "/api/v1/categories", admin.Token, payload)
		n3ExpectSuccess(t, created, http.StatusCreated)

		users := n3Request(t, app, http.MethodGet, "/api/v1/users", admin.Token, "")
		n3ExpectSuccess(t, users, http.StatusOK)
	})

	t.Run("notifikasi hanya berisi milik pengguna", func(t *testing.T) {
		for _, actor := range []n3Actor{mhsA, mhsB, agent, supervisor, admin} {
			resp := n3Request(t, app, http.MethodGet, "/api/v1/notifications", actor.Token, "")
			body := n3ReadSuccess(t, resp, http.StatusOK)
			var items []model.Notification
			if err := json.Unmarshal(body.Data, &items); err != nil {
				t.Fatalf("data notifikasi bukan array: %v", err)
			}
			for _, item := range items {
				if item.UserID != actor.User.ID {
					t.Fatalf("%s melihat notifikasi user %d", actor.User.Username, item.UserID)
				}
			}

			count := n3Request(t, app, http.MethodGet, "/api/v1/notifications/unread-count", actor.Token, "")
			n3ExpectSuccess(t, count, http.StatusOK)
		}
	})
}

// n3Actor membawa user hasil seed beserta access token yang ditandatangani
// JWT manager milik aplikasi uji.
type n3Actor struct {
	User  model.User
	Token string
}

func setupN3RoleMatrixPool(t *testing.T) *pgxpool.Pool {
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
	guardIntegrationDB(t, pool)

	migrationPaths, err := filepath.Glob(filepath.Join("..", "..", "migrations", "*.up.sql"))
	if err != nil {
		t.Fatalf("gagal membaca daftar migrasi: %v", err)
	}
	if len(migrationPaths) == 0 {
		t.Fatal("tidak ada berkas migrasi up yang ditemukan")
	}
	for _, migrationPath := range migrationPaths {
		ddl, err := os.ReadFile(migrationPath)
		if err != nil {
			t.Fatalf("gagal membaca migrasi %s: %v", migrationPath, err)
		}
		if _, err := pool.Exec(ctx, string(ddl)); err != nil {
			t.Fatalf("gagal menerapkan migrasi %s: %v", migrationPath, err)
		}
	}

	resetN3Tables(t, pool)
	t.Cleanup(func() { resetN3Tables(t, pool) })

	return pool
}

func resetN3Tables(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	const sqlReset = `
		TRUNCATE TABLE notifications, ticket_escalations, ticket_outbox,
		               ticket_events, tickets, categories, refresh_tokens, users
		RESTART IDENTITY CASCADE;
		ALTER SEQUENCE ticket_code_seq RESTART WITH 1;
	`
	guardedTruncate(t, pool, sqlReset)
}

func newN3RoleMatrixApp(t *testing.T, pool *pgxpool.Pool) (*fiber.App, *helper.JWTManager) {
	t.Helper()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	jwtManager := helper.NewJWTManager(
		"rahasia-uji-n3-role-matrix-32-karakter!", "lapor-kampus-test", 15*time.Minute,
	)
	userRepo := repository.NewUserRepository(pool)
	refreshRepo := repository.NewRefreshTokenRepository(pool)
	jwtManager.SetTokenVersionChecker(userRepo)

	txManager := repository.NewTxManager(pool)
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

	categoryRepo := repository.NewCategoryRepository(pool)
	ticketRepo := repository.NewTicketRepository(pool)
	recipientRepo := repository.NewRecipientRepository(pool)
	loc, err := time.LoadLocation("Asia/Jakarta")
	if err != nil {
		t.Fatalf("gagal memuat timezone: %v", err)
	}

	app := config.NewApp(logger, route.Dependencies{
		Pool:        pool,
		JWT:         jwtManager,
		Permissions: helper.DefaultPermissionSet(),
		Auth: service.NewAuthService(
			userRepo, refreshRepo, jwtManager, 168*time.Hour,
		),
		User:     service.NewUserService(userRepo, refreshRepo),
		Category: service.NewCategoryService(categoryRepo),
		Ticket: service.NewTicketService(
			runTicketTx, categoryRepo, ticketRepo, recipientRepo, 10,
		),
		Notification: service.NewNotificationService(repository.NewNotificationRepository(pool)),
		Escalation: service.NewEscalationService(
			runTicketTx, repository.NewEscalationRepository(pool), recipientRepo, logger,
		),
		Dashboard: service.NewDashboardService(repository.NewDashboardRepository(pool), nil, loc),
		AppName:   "LaporKampus",
		Env:       "test",
		Version:   config.Version,
	})
	return app, jwtManager
}

func n3SeedUserWithToken(
	t *testing.T,
	pool *pgxpool.Pool,
	jwtManager *helper.JWTManager,
	username, role string,
) n3Actor {
	t.Helper()

	hash, err := helper.HashPassword("Rahasia123")
	if err != nil {
		t.Fatalf("HashPassword gagal: %v", err)
	}
	user, err := repository.NewUserRepository(pool).Create(context.Background(), model.UserCredential{
		Username:     username,
		Email:        username + "@kampus.ac.id",
		PasswordHash: hash,
		Role:         role,
		IsActive:     true,
	})
	if err != nil {
		t.Fatalf("seed user %s gagal: %v", username, err)
	}
	token, err := jwtManager.GenerateAccess(user.ID, user.Username, user.Role)
	if err != nil {
		t.Fatalf("GenerateAccess %s gagal: %v", username, err)
	}
	return n3Actor{User: user, Token: token}
}

func n3SeedCategory(t *testing.T, pool *pgxpool.Pool, name string, slaHours int) model.Category {
	t.Helper()

	category, err := repository.NewCategoryRepository(pool).Create(context.Background(), model.Category{
		Name:        name,
		Description: "kategori uji N3",
		SLAHours:    slaHours,
		IsActive:    true,
	})
	if err != nil {
		t.Fatalf("seed kategori gagal: %v", err)
	}
	return category
}

func n3SeedTicket(
	t *testing.T,
	pool *pgxpool.Pool,
	categoryID, requesterID int,
	assigneeID *int,
	status model.TicketStatus,
	subject string,
) model.Ticket {
	t.Helper()

	ticket, err := repository.NewTicketRepository(pool).Create(context.Background(), model.Ticket{
		CategoryID:  categoryID,
		RequesterID: requesterID,
		AssigneeID:  assigneeID,
		Priority:    model.PriorityNormal,
		Status:      status,
		Subject:     subject,
		Description: "Tiket untuk pengujian matriks peran N3",
		DueAt:       time.Now().Add(24 * time.Hour).UTC(),
	})
	if err != nil {
		t.Fatalf("seed tiket gagal: %v", err)
	}
	return ticket
}

// n3ResponseBody adalah amplop respons yang menyimpan data mentah agar tiap
// subtest dapat mendekode tipe data yang diharapkan.
type n3ResponseBody struct {
	Success bool            `json:"success"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

func n3Request(t *testing.T, app *fiber.App, method, path, token, body string) *http.Response {
	t.Helper()
	return doAuthRequest(t, app, method, path, body, token)
}

func n3ReadSuccess(t *testing.T, resp *http.Response, wantStatus int) n3ResponseBody {
	t.Helper()
	defer func() { _ = resp.Body.Close() }()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("membaca body respons gagal: %v", err)
	}
	if resp.StatusCode != wantStatus {
		t.Fatalf("status = %d, ingin %d; body: %s", resp.StatusCode, wantStatus, strings.TrimSpace(string(raw)))
	}

	var body n3ResponseBody
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("body bukan JSON: %v (%s)", err, strings.TrimSpace(string(raw)))
	}
	if !body.Success {
		t.Fatalf("success harus true; body: %s", strings.TrimSpace(string(raw)))
	}
	return body
}

func n3ExpectSuccess(t *testing.T, resp *http.Response, wantStatus int) {
	t.Helper()
	n3ReadSuccess(t, resp, wantStatus)
}

func n3ExpectError(t *testing.T, resp *http.Response, wantStatus int, wantCode string) {
	t.Helper()
	defer func() { _ = resp.Body.Close() }()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("membaca body respons gagal: %v", err)
	}
	if resp.StatusCode != wantStatus {
		t.Fatalf("status = %d, ingin %d; body: %s", resp.StatusCode, wantStatus, strings.TrimSpace(string(raw)))
	}
	if code := errorCode(t, raw); code != wantCode {
		t.Fatalf("code = %q, ingin %q; body: %s", code, wantCode, strings.TrimSpace(string(raw)))
	}
}
