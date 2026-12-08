//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/app/repository"
	"github.com/vyerru/lapor-kampus/app/service"
	"github.com/vyerru/lapor-kampus/config"
	"github.com/vyerru/lapor-kampus/helper"
	"github.com/vyerru/lapor-kampus/route"
)

// escalationApp merakit aplikasi lewat route.Dependencies, bukan route lokal,
// sehingga permission ticket:escalate dan pemetaan error ikut teruji.
func escalationApp(t *testing.T, pool *pgxpool.Pool, jwtMgr *helper.JWTManager) *fiber.App {
	t.Helper()
	ticketRepo := repository.NewTicketRepository(pool)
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

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return config.NewApp(logger, route.Dependencies{
		Pool:        pool,
		JWT:         jwtMgr,
		Permissions: helper.DefaultPermissionSet(),
		Ticket: service.NewTicketService(
			runTicketTx, repository.NewCategoryRepository(pool), ticketRepo,
			repository.NewRecipientRepository(pool), 10,
		),
		Escalation: service.NewEscalationService(
			runTicketTx, repository.NewEscalationRepository(pool),
			repository.NewRecipientRepository(pool), logger,
		),
		AppName: "LaporKampus",
		Env:     "test",
		Version: config.Version,
	})
}

func escalateRequest(t *testing.T, app *fiber.App, ticketID int, token, body string) (int, []byte) {
	t.Helper()
	path := fmt.Sprintf("/api/v1/tickets/%d/escalate", ticketID)
	req := newRequest(http.MethodPost, path, body)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")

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

func errorCode(t *testing.T, body []byte) string {
	t.Helper()
	var resp model.ErrorResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("body bukan JSON: %v (%s)", err, string(body))
	}
	return resp.Code
}

func TestEscalateEndpoint_PermissionCooldownDanEfekAtomik(t *testing.T) {
	pool := setupEscalationPool(t)
	jwtMgr := helper.NewJWTManager("rahasia-uji-integrasi-eskalasi-32-char!", "lapor-kampus", 15*time.Minute)
	app := escalationApp(t, pool, jwtMgr)
	ctx := context.Background()

	requester := seedTestUser(t, pool, "mhs.eskalasi", model.RoleMahasiswa, true)
	agent := seedTestUser(t, pool, "agen.eskalasi", model.RoleAgen, true)
	supervisor := seedTestUser(t, pool, "sup.eskalasi", model.RoleSupervisor, true)
	category := seedTestCategory(t, pool, "Layanan IT")
	dueAt := time.Date(2026, 12, 8, 17, 0, 0, 0, time.UTC)
	ticket := seedEscalationTicket(t, pool, requester.ID, category.ID, model.TicketStatusAssigned, dueAt)

	// seedEscalationTicket tidak mengisi assignee; agen ditetapkan sebagai
	// pemegang supaya aturan "assignee diganti supervisor" dapat diamati.
	if _, err := pool.Exec(ctx, `UPDATE tickets SET assignee_id = $2 WHERE id = $1`, ticket.ID, agent.ID); err != nil {
		t.Fatalf("menetapkan assignee gagal: %v", err)
	}

	bearer := func(user model.User) string {
		token, err := jwtMgr.GenerateAccess(user.ID, user.Username, user.Role)
		if err != nil {
			t.Fatalf("GenerateAccess %s gagal: %v", user.Username, err)
		}
		return token
	}
	validBody := `{"reason":"Pelanggan menunggu lebih dari satu hari"}`

	// Agen tidak punya ticket:escalate -> 403.
	if code, body := escalateRequest(t, app, ticket.ID, bearer(agent), validBody); code != http.StatusForbidden {
		t.Fatalf("agen status = %d, ingin 403: %s", code, string(body))
	}
	// Tanpa token -> 401.
	if code, _ := escalateRequest(t, app, ticket.ID, "", validBody); code != http.StatusUnauthorized {
		t.Fatalf("tanpa token status = %d, ingin 401", code)
	}
	// Tiket tidak ada -> 404.
	if code, _ := escalateRequest(t, app, 999999, bearer(supervisor), validBody); code != http.StatusNotFound {
		t.Fatalf("tiket tidak ada status = %d, ingin 404", code)
	}

	// Supervisor -> 200, prioritas naik dan assignee pindah ke supervisor.
	code, body := escalateRequest(t, app, ticket.ID, bearer(supervisor), validBody)
	if code != http.StatusOK {
		t.Fatalf("eskalasi status = %d, ingin 200: %s", code, string(body))
	}

	updated, err := repository.NewTicketRepository(pool).FindByID(ctx, ticket.ID)
	if err != nil {
		t.Fatalf("FindByID setelah eskalasi gagal: %v", err)
	}
	if updated.Priority != model.PriorityHigh {
		t.Fatalf("prioritas = %s, ingin HIGH", updated.Priority)
	}
	if updated.AssigneeID == nil || *updated.AssigneeID != supervisor.ID {
		t.Fatalf("assignee = %v, ingin supervisor %d", updated.AssigneeID, supervisor.ID)
	}

	// Riwayat, outbox, dan event dibaca langsung dari tabel.
	var escalations int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM ticket_escalations WHERE ticket_id = $1`, ticket.ID).Scan(&escalations); err != nil {
		t.Fatalf("menghitung eskalasi gagal: %v", err)
	}
	if escalations != 1 {
		t.Fatalf("catatan eskalasi = %d, ingin 1", escalations)
	}

	var eventType string
	if err := pool.QueryRow(ctx, `
		SELECT event FROM ticket_outbox WHERE ticket_id = $1 ORDER BY id DESC LIMIT 1
	`, ticket.ID).Scan(&eventType); err != nil {
		t.Fatalf("membaca outbox gagal: %v", err)
	}
	if eventType != model.EventTicketEscalated {
		t.Fatalf("event outbox = %q, ingin %q", eventType, model.EventTicketEscalated)
	}

	// Eskalasi kedua dalam satu jam -> 409 ESCALATION_COOLDOWN, tanpa baris baru.
	code, body = escalateRequest(t, app, ticket.ID, bearer(supervisor), validBody)
	if code != http.StatusConflict {
		t.Fatalf("eskalasi kedua status = %d, ingin 409: %s", code, string(body))
	}
	if got := errorCode(t, body); got != helper.CodeEscalationCooldown {
		t.Fatalf("kode = %q, ingin %q", got, helper.CodeEscalationCooldown)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM ticket_escalations WHERE ticket_id = $1`, ticket.ID).Scan(&escalations); err != nil {
		t.Fatalf("menghitung eskalasi kedua gagal: %v", err)
	}
	if escalations != 1 {
		t.Fatalf("cooldown menambah riwayat: %d baris, ingin tetap 1", escalations)
	}
}

func TestEscalateEndpoint_TiketSelesaiDitolak(t *testing.T) {
	pool := setupEscalationPool(t)
	jwtMgr := helper.NewJWTManager("rahasia-uji-integrasi-eskalasi-32-char!", "lapor-kampus", 15*time.Minute)
	app := escalationApp(t, pool, jwtMgr)

	requester := seedTestUser(t, pool, "mhs.selesai", model.RoleMahasiswa, true)
	supervisor := seedTestUser(t, pool, "sup.selesai", model.RoleSupervisor, true)
	category := seedTestCategory(t, pool, "Akademik Selesai")
	ticket := seedEscalationTicket(t, pool, requester.ID, category.ID, model.TicketStatusResolved,
		time.Date(2026, 12, 8, 17, 0, 0, 0, time.UTC))

	token, err := jwtMgr.GenerateAccess(supervisor.ID, supervisor.Username, supervisor.Role)
	if err != nil {
		t.Fatalf("GenerateAccess gagal: %v", err)
	}

	code, body := escalateRequest(t, app, ticket.ID,
		token, `{"reason":"Pelanggan menunggu lebih dari satu hari"}`)
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, ingin 422: %s", code, string(body))
	}
	if got := errorCode(t, body); got != helper.CodeInvalidTransition {
		t.Fatalf("kode = %q, ingin %q", got, helper.CodeInvalidTransition)
	}

	// Reason kurang dari 10 karakter ditolak validasi sebelum menyentuh DB.
	code, body = escalateRequest(t, app, ticket.ID, token, `{"reason":"pendek"}`)
	if code != http.StatusUnprocessableEntity || errorCode(t, body) != helper.CodeValidation {
		t.Fatalf("reason pendek = %d %s, ingin 422 VALIDATION", code, string(body))
	}
}
