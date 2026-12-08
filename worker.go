package main

import (
	"context"
	"log/slog"

	"github.com/hibiken/asynq"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/app/repository"
	"github.com/vyerru/lapor-kampus/app/service"
	"github.com/vyerru/lapor-kampus/config"
	"github.com/vyerru/lapor-kampus/database"
)

// startWorker menyalakan server Asynq beserta relay outbox. Worker memiliki
// pool database sendiri karena peran `worker` dapat berjalan sebagai proses
// terpisah dari API.
func startWorker(ctx context.Context, logger *slog.Logger) func() {
	pool, err := database.NewPool(ctx)
	if err != nil {
		logger.Error("worker gagal terhubung ke PostgreSQL", slog.String("error", err.Error()))
		return nil
	}

	client := asynq.NewClient(config.RedisOpt())

	notificationRepo := repository.NewNotificationRepository(pool)
	sender := service.NewNotificationSender(notificationRepo, logger)

	// ServeMux memetakan JENIS task ke handler-nya, seperti route memetakan
	// URL ke handler pada Fiber.
	mux := asynq.NewServeMux()
	mux.HandleFunc(model.TaskSendNotification, sender.HandleSend)

	srv := config.NewWorkerServer(logger)
	if err := srv.Start(mux); err != nil {
		logger.Error("gagal menyalakan worker", slog.String("error", err.Error()))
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
		srv.Shutdown()
		<-relayDone
		_ = client.Close()
		pool.Close()
	}
}
