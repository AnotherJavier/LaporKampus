package route

import (
	"github.com/gofiber/fiber/v2"

	"github.com/vyerru/lapor-kampus/middleware"
)

// CSATHandler adalah kontrak POST CSAT. Service wajib memeriksa pemilik,
// status ticket, score + comment, duplicate, dan one-review-per-ticket.
type CSATHandler interface {
	Create(c *fiber.Ctx) error
}

// registerCSAT memasang POST /tickets/:id/csat. Handler ini inert sampai
// service + repository + JWT + permission dirakit; tidak menambah endpoint
// GET/PUT/PATCH/DELETE.
func registerCSAT(api fiber.Router, deps Dependencies) {
	if deps.CSAT == nil || deps.JWT == nil || deps.Permissions == nil {
		return
	}

	requireAuth := middleware.RequireAuth(deps.JWT)
	csat := api.Group("/tickets/:id/csat", requireAuth)
	csat.Post("", middleware.RequireJSON,
		deps.RateLimiter.Policy(middleware.RateLimitCSAT), deps.CSAT.Create)
}
