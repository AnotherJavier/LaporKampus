package route

import (
	"github.com/gofiber/fiber/v2"

	"github.com/vyerru/lapor-kampus/middleware"
)

// TicketHandler adalah kontrak endpoint tiket yang dipenuhi app/service.
// Keputusan bisnis (pemilik tiket, transisi status, kuota) tetap di service;
// route hanya menegakkan autentikasi dan permission kasar per endpoint.
type TicketHandler interface {
	List(c *fiber.Ctx) error
	Create(c *fiber.Ctx) error
	Detail(c *fiber.Ctx) error
	Assign(c *fiber.Ctx) error
	UpdateStatus(c *fiber.Ctx) error
}

// registerTickets memasang grup /tickets. Grup hanya aktif bila seluruh
// dependency sudah dirakit, sehingga route tetap inert sebelum wiring.
func registerTickets(api fiber.Router, deps Dependencies) {
	if deps.Ticket == nil || deps.JWT == nil || deps.Permissions == nil {
		return
	}

	requireAuth := middleware.RequireAuth(deps.JWT)
	readAny := middleware.RequireAnyPermission(deps.Permissions,
		"ticket:read:own", "ticket:read:all")
	statusAny := middleware.RequireAnyPermission(deps.Permissions,
		"ticket:update", "ticket:close")

	write := deps.RateLimiter.Policy(middleware.RateLimitWrite)

	tickets := api.Group("/tickets", requireAuth)
	tickets.Get("", readAny, deps.Ticket.List)
	tickets.Post("", middleware.RequireJSON, write,
		middleware.RequirePermission(deps.Permissions, "ticket:create"), deps.Ticket.Create)
	tickets.Get("/:id", readAny, deps.Ticket.Detail)
	tickets.Post("/:id/assign", middleware.RequireJSON, write,
		middleware.RequirePermission(deps.Permissions, "ticket:assign"), deps.Ticket.Assign)
	tickets.Patch("/:id/status", middleware.RequireJSON, write, statusAny, deps.Ticket.UpdateStatus)
}
