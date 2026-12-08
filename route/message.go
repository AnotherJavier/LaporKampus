package route

import (
	"github.com/gofiber/fiber/v2"

	"github.com/vyerru/lapor-kampus/middleware"
)

// MessageHandler adalah kontrak endpoint pesan tiket. Service wajib memeriksa
// kepemilikan atau agen terkait, authorization, pagination, dan attachments.
type MessageHandler interface {
	List(c *fiber.Ctx) error
	Create(c *fiber.Ctx) error
}

// registerMessages memasang GET/POST /tickets/:id/messages. Grup ini inert
// sampai handler, JWT, dan permission set dirakit; tidak mengimplementasikan
// service atau repository.
func registerMessages(api fiber.Router, deps Dependencies) {
	if deps.Message == nil || deps.JWT == nil || deps.Permissions == nil {
		return
	}

	requireAuth := middleware.RequireAuth(deps.JWT)
	messages := api.Group("/tickets/:id/messages", requireAuth)
	messages.Get("", deps.Message.List)
	messages.Post("", middleware.RequireJSON,
		deps.RateLimiter.Policy(middleware.RateLimitMessage), deps.Message.Create)
}
