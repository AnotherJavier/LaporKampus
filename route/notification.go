package route

import (
	"github.com/gofiber/fiber/v2"

	"github.com/vyerru/lapor-kampus/middleware"
)

// NotificationHandler adalah kontrak endpoint notifikasi in-app milik user
// yang sedang login. Tidak ada endpoint kirim notifikasi lewat HTTP.
type NotificationHandler interface {
	List(c *fiber.Ctx) error
	UnreadCount(c *fiber.Ctx) error
	MarkRead(c *fiber.Ctx) error
	MarkAllRead(c *fiber.Ctx) error
}

// registerNotifications memasang grup /notifications. Semua endpoint hanya
// butuh autentikasi; kepemilikan baris ditegakkan service/repository.
func registerNotifications(api fiber.Router, deps Dependencies) {
	if deps.Notification == nil || deps.JWT == nil {
		return
	}

	requireAuth := middleware.RequireAuth(deps.JWT)
	readLimit := deps.RateLimiter.Policy(middleware.RateLimitNotification)
	notifications := api.Group("/notifications", requireAuth, readLimit)
	notifications.Get("", deps.Notification.List)
	notifications.Get("/unread-count", deps.Notification.UnreadCount)
	notifications.Post("/read-all", deps.Notification.MarkAllRead)
	notifications.Post("/:id/read", deps.Notification.MarkRead)
}
