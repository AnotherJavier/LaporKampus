package route

import (
	"github.com/gofiber/fiber/v2"

	"github.com/vyerru/lapor-kampus/middleware"
)

// EscalationHandler adalah kontrak endpoint eskalasi manual. Eskalasi
// otomatis dijalankan worker SLA, bukan lewat HTTP.
type EscalationHandler interface {
	Escalate(c *fiber.Ctx) error
}

// registerEscalations memasang POST /tickets/:id/escalate. Permission
// ticket:escalate hanya diberikan kepada supervisor dan admin.
func registerEscalations(api fiber.Router, deps Dependencies) {
	if deps.Escalation == nil || deps.JWT == nil || deps.Permissions == nil {
		return
	}

	requireAuth := middleware.RequireAuth(deps.JWT)
	escalate := middleware.RequirePermission(deps.Permissions, "ticket:escalate")

	api.Post("/tickets/:id/escalate", requireAuth, middleware.RequireJSON,
		deps.RateLimiter.Policy(middleware.RateLimitWrite), escalate,
		deps.Escalation.Escalate)
}
