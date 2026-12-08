package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/app/repository"
	"github.com/vyerru/lapor-kampus/app/service"
	"github.com/vyerru/lapor-kampus/config"
	"github.com/vyerru/lapor-kampus/database"
)

// startWorker menyalakan server Asynq beserta relay outbox dan penjadwal
// pemantau SLA. Worker memiliki pool database sendiri karena peran `worker`
// dapat berjalan sebagai proses terpisah dari API.
func startWorker(ctx context.Context, logger *slog.Logger) func() {
	pool, err := database.NewPool(ctx)
	if err != nil {
		logger.Error("worker gagal terhubung ke PostgreSQL", slog.String("error", err.Error()))
		return nil
	}

	client := asynq.NewClient(config.RedisOpt())

	notificationRepo := repository.NewNotificationRepository(pool)
	sender := service.NewNotificationSender(notificationRepo, logger)

	txManager := repository.NewTxManager(pool)
	runTicketTx := func(fnCtx context.Context, fn func(service.TicketTxRepos) error) error {
		return txManager.WithTx(fnCtx, func(tx pgx.Tx) error {
			return fn(service.TicketTxRepos{
				Tickets:     repository.NewTicketRepository(tx),
				Events:      repository.NewTicketEventRepository(tx),
				Outbox:      repository.NewTicketOutboxRepository(tx),
				Escalations: repository.NewEscalationRepository(tx),
			})
		})
	}
	escalationSvc := service.NewEscalationService(
		runTicketTx, repository.NewEscalationRepository(pool),
		repository.NewRecipientRepository(pool), logger,
	)

	// ServeMux memetakan JENIS task ke handler-nya, seperti route memetakan
	// URL ke handler pada Fiber.
	mux := asynq.NewServeMux()
	mux.HandleFunc(model.TaskSendNotification, sender.HandleSend)
	mux.HandleFunc(model.TaskScanSLA, escalationSvc.HandleScan)

	srv := config.NewWorkerServer(logger)
	if err := srv.Start(mux); err != nil {
		logger.Error("gagal menyalakan worker", slog.String("error", err.Error()))
		_ = client.Close()
		pool.Close()
		return nil
	}

	// Scheduler menitikkan task `sla:scan` tiap menit. Unique(55s) mencegah
	// penumpukan bila satu putaran memakan waktu; putaran berikutnya tetap
	// dijadwalkan setelahnya karena TTL lebih pendek dari interval.
	scheduler := asynq.NewScheduler(config.RedisOpt(), nil)
	if _, err := scheduler.Register("* * * * *", asynq.NewTask(model.TaskScanSLA, nil), asynq.Unique(55*time.Second)); err != nil {
		logger.Error("gagal menjadwalkan pemantau SLA", slog.String("error", err.Error()))
		srv.Shutdown()
		_ = client.Close()
		pool.Close()
		return nil
	}
	if err := scheduler.Start(); err != nil {
		logger.Error("gagal menyalakan scheduler SLA", slog.String("error", err.Error()))
		srv.Shutdown()
		_ = client.Close()
		pool.Close()
		return nil
	}

	relay := service.NewOutboxRelay(repository.NewOutboxRelayRepository(pool), client, logger)
	relayDone := make(chan struct{})
	go func() {
		defer close(relayDone)
		relay.Run(ctx)
	}()
	logger.Info("worker berjalan")

	return func() {
		scheduler.Shutdown()
		srv.Shutdown()
		<-relayDone
		_ = client.Close()
		pool.Close()
	}
}
