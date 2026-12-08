package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"

	"github.com/vyerru/lapor-kampus/app/repository"
	"github.com/vyerru/lapor-kampus/app/service"
	"github.com/vyerru/lapor-kampus/config"
	"github.com/vyerru/lapor-kampus/database"
	"github.com/vyerru/lapor-kampus/helper"
	"github.com/vyerru/lapor-kampus/middleware"
	"github.com/vyerru/lapor-kampus/route"
)

func main() {
	config.LoadEnv()
	logger := config.NewLogger()

	// Satu program, dua peran. Di production, api dan worker dijalankan
	// sebagai proses terpisah agar masing-masing dapat diperbanyak.
	role := flag.String("role", config.GetEnv("APP_ROLE", "all"), "api | worker | all")
	flag.Parse()
	runAPI := *role == "api" || *role == "all"
	runWorker := *role == "worker" || *role == "all"
	if !runAPI && !runWorker {
		logger.Error("role tidak dikenal", slog.String("role", *role))
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var app *fiber.App
	var closeAPI func()
	if runAPI {
		app, closeAPI = startAPI(ctx, logger)
		if app == nil {
			os.Exit(1)
		}
	}

	var stopWorker func()
	if runWorker {
		stopWorker = startWorker(ctx, logger)
		if stopWorker == nil {
			if closeAPI != nil {
				closeAPI()
			}
			os.Exit(1)
		}
	}

	logger.Info("aplikasi berjalan",
		slog.String("role", *role),
		slog.String("version", config.Version),
		slog.String("commit", config.Commit))
	<-ctx.Done()

	// Urutan berhenti: pintu masuk (HTTP) ditutup lebih dulu, baru worker,
	// lalu dependency database dilepas.
	if app != nil {
		if err := app.ShutdownWithTimeout(10 * time.Second); err != nil {
			logger.Error("shutdown HTTP tidak rapi", slog.String("error", err.Error()))
		}
	}
	if stopWorker != nil {
		stopWorker()
	}
	if closeAPI != nil {
		closeAPI()
	}
	logger.Info("aplikasi berhenti dengan rapi")
}

// startAPI menyiapkan dependency, merakit aplikasi lewat config.NewApp, lalu
// menyalakan server Fiber. Cleanup dikembalikan ke main agar pool dan Mongo
// tidak ditutup saat server masih berjalan.
func startAPI(ctx context.Context, logger *slog.Logger) (*fiber.App, func()) {
	// Konfigurasi JWT dimuat sebelum database.NewPool: bila gagal,
	// aplikasi berhenti tanpa perlu cleanup koneksi yang belum dibuat.
	jwtCfg, err := config.LoadJWTConfig()
	if err != nil {
		logger.Error("konfigurasi JWT tidak valid", slog.String("error", err.Error()))
		return nil, nil
	}

	ticketCfg, err := config.LoadTicketConfig()
	if err != nil {
		logger.Error("konfigurasi tiket tidak valid", slog.String("error", err.Error()))
		return nil, nil
	}

	dashboardLoc, err := service.LoadDashboardTimezone(config.GetEnv("APP_TIMEZONE", service.DefaultDashboardTimezone))
	if err != nil {
		logger.Error("konfigurasi timezone dasbor tidak valid", slog.String("error", err.Error()))
		return nil, nil
	}

	pool, err := database.NewPool(ctx)
	if err != nil {
		logger.Error("gagal terhubung ke PostgreSQL", slog.String("error", err.Error()))
		return nil, nil
	}

	mongoClient, err := database.NewMongoClient(ctx)
	if err != nil {
		pool.Close()
		logger.Error("gagal terhubung ke MongoDB", slog.String("error", err.Error()))
		return nil, nil
	}

	// Client Redis F13 terpisah dari Asynq. Pembuatannya lazy; Redis mati
	// tidak menggagalkan startup dan limiter akan fail-open.
	rateLimitRedis := config.NewRedisClient()

	closeDeps := func() {
		_ = rateLimitRedis.Close()
		pool.Close()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := mongoClient.Disconnect(shutdownCtx); err != nil {
			logger.Warn("gagal memutus MongoDB", slog.String("error", err.Error()))
		}
	}

	jwtManager := helper.NewJWTManager(jwtCfg.Secret, jwtCfg.Issuer, jwtCfg.AccessTTL)
	rateLimiter := middleware.NewRateLimiter(
		rateLimitRedis, jwtManager, logger, middleware.RateLimitConfigFromEnv(),
	)
	userRepo := repository.NewUserRepository(pool)
	refreshRepo := repository.NewRefreshTokenRepository(pool)
	jwtManager.SetTokenVersionChecker(userRepo)
	authService := service.NewAuthService(userRepo, refreshRepo, jwtManager, jwtCfg.RefreshTTL)
	userService := service.NewUserService(userRepo, refreshRepo)

	mongoDB := mongoClient.Database(config.GetEnv("MONGO_DATABASE", "lapor_kampus"))
	messageRepo := repository.NewMessageRepository(mongoDB)
	csatRepo := repository.NewCSATRepository(mongoDB)
	indexCtx, cancelIndex := context.WithTimeout(ctx, 10*time.Second)
	err = messageRepo.EnsureIndexes(indexCtx)
	if err == nil {
		err = csatRepo.EnsureIndexes(indexCtx)
	}
	cancelIndex()
	if err != nil {
		closeDeps()
		logger.Error("gagal menyiapkan index MongoDB", slog.String("error", err.Error()))
		return nil, nil
	}

	categoryRepo := repository.NewCategoryRepository(pool)
	ticketRepo := repository.NewTicketRepository(pool)
	messageService := service.NewMessageService(
		ticketRepo, messageRepo,
		repository.NewRecipientRepository(pool),
		repository.NewTicketOutboxRepository(pool),
		logger,
	)
	txManager := repository.NewTxManager(pool)

	// Satu use case tiket menulis tiket, event audit, dan outbox sekaligus;
	// runner ini mengikat ketiganya ke transaksi yang sama.
	runTicketTx := func(ctx context.Context, fn func(service.TicketTxRepos) error) error {
		return txManager.WithTx(ctx, func(tx pgx.Tx) error {
			return fn(service.TicketTxRepos{
				Tickets:     repository.NewTicketRepository(tx),
				Events:      repository.NewTicketEventRepository(tx),
				Outbox:      repository.NewTicketOutboxRepository(tx),
				Escalations: repository.NewEscalationRepository(tx),
			})
		})
	}

	categoryService := service.NewCategoryService(categoryRepo)
	recipientRepo := repository.NewRecipientRepository(pool)
	ticketService := service.NewTicketService(
		runTicketTx, categoryRepo, ticketRepo, recipientRepo,
		ticketCfg.AgentMaxActiveTickets,
	)
	csatService := service.NewCSATService(ticketRepo, csatRepo)
	notificationService := service.NewNotificationService(repository.NewNotificationRepository(pool))
	escalationService := service.NewEscalationService(
		runTicketTx, repository.NewEscalationRepository(pool), recipientRepo, logger,
	)

	// FR-13: Dasbor dan laporan kepatuhan SLA.
	dashboardRepo := repository.NewDashboardRepository(pool)
	dashboardService := service.NewDashboardService(dashboardRepo, csatRepo, dashboardLoc)

	deps := route.Dependencies{
		Pool:         pool,
		Mongo:        mongoClient,
		JWT:          jwtManager,
		Permissions:  helper.DefaultPermissionSet(),
		Auth:         authService,
		User:         userService,
		Category:     categoryService,
		Ticket:       ticketService,
		Message:      messageService,
		CSAT:         csatService,
		Dashboard:    dashboardService,
		Notification: notificationService,
		Escalation:   escalationService,
		RateLimiter:  rateLimiter,
		AppName:      config.GetEnv("APP_NAME", "LaporKampus"),
		Env:          config.GetEnv("APP_ENV", "development"),
		Version:      config.Version,
		Commit:       config.Commit,
	}
	app := config.NewApp(logger, deps)

	port := config.GetEnv("APP_PORT", "3000")
	go func() {
		if err := app.Listen(":" + port); err != nil {
			logger.Error("server berhenti", slog.String("error", err.Error()))
			os.Exit(1)
		}
	}()
	logger.Info("HTTP berjalan", slog.String("port", port))

	return app, closeDeps
}
