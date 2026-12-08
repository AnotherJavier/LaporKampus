//go:build integration

package integration

import (
	"context"
	"errors"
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

// TestEscalateEndpoint_RollbackAtomikSaatOutboxGagal membuktikan eskalasi
// di-commit utuh atau tidak sama sekali. Repository outbox dibuat selalu
// gagal; setiap tulisan sebelumnya — prioritas tiket dan riwayat eskalasi —
// harus ikut dibatalkan transaksi PostgreSQL.
func TestEscalateEndpoint_RollbackAtomikSaatOutboxGagal(t *testing.T) {
	pool := setupEscalationPool(t)
	ctx := context.Background()

	jwtMgr := helper.NewJWTManager("rahasia-uji-integrasi-eskalasi-32-char!", "lapor-kampus", 15*time.Minute)
	app := escalationAppDenganOutboxRusak(t, pool, jwtMgr)

	requester := seedTestUser(t, pool, "mhs.rollback", model.RoleMahasiswa, true)
	supervisor := seedTestUser(t, pool, "sup.rollback", model.RoleSupervisor, true)
	category := seedTestCategory(t, pool, "Sarana Prasarana")
	dueAt := time.Date(2026, 12, 8, 17, 0, 0, 0, time.UTC)
	ticket := seedEscalationTicket(t, pool, requester.ID, category.ID, model.TicketStatusAssigned, dueAt)

	token, err := jwtMgr.GenerateAccess(supervisor.ID, supervisor.Username, supervisor.Role)
	if err != nil {
		t.Fatalf("GenerateAccess gagal: %v", err)
	}

	code, body := escalateRequest(t, app, ticket.ID, token, `{"reason":"Pelanggan menunggu lebih dari satu hari"}`)
	if code != http.StatusInternalServerError {
		t.Fatalf("status = %d, ingin 500: %s", code, string(body))
	}

	after, err := repository.NewTicketRepository(pool).FindByID(ctx, ticket.ID)
	if err != nil {
		t.Fatalf("FindByID gagal: %v", err)
	}
	if after.Priority != ticket.Priority {
		t.Fatalf("prioritas = %s, ingin tetap %s (rollback)", after.Priority, ticket.Priority)
	}

	var escalations, outbox int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM ticket_escalations WHERE ticket_id = $1`, ticket.ID).Scan(&escalations); err != nil {
		t.Fatalf("menghitung eskalasi gagal: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM ticket_outbox WHERE ticket_id = $1`, ticket.ID).Scan(&outbox); err != nil {
		t.Fatalf("menghitung outbox gagal: %v", err)
	}
	if escalations != 0 || outbox != 0 {
		t.Fatalf("sisa data setelah rollback: eskalasi=%d outbox=%d, ingin 0/0", escalations, outbox)
	}
}

// escalationAppDenganOutboxRusak sama seperti escalationApp, tetapi tulisan
// outbox selalu gagal sehingga langkah terakhir transaksi eskalasi meledak.
func escalationAppDenganOutboxRusak(
	t *testing.T, pool *pgxpool.Pool, jwtMgr *helper.JWTManager,
) *fiber.App {
	t.Helper()

	txManager := repository.NewTxManager(pool)
	runTicketTx := func(txCtx context.Context, fn func(service.TicketTxRepos) error) error {
		return txManager.WithTx(txCtx, func(tx pgx.Tx) error {
			return fn(service.TicketTxRepos{
				Tickets:     repository.NewTicketRepository(tx),
				Events:      repository.NewTicketEventRepository(tx),
				Outbox:      failingOutboxRepo{},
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
			runTicketTx, repository.NewCategoryRepository(pool),
			repository.NewTicketRepository(pool), repository.NewRecipientRepository(pool), 10,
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

type failingOutboxRepo struct{}

func (failingOutboxRepo) Create(context.Context, int, string, []byte) error {
	return errors.New("outbox tidak sengaja dibuat gagal")
}
