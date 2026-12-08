package route

import (
	"github.com/gofiber/fiber/v2"

	"github.com/vyerru/lapor-kampus/middleware"
)

// DashboardHandler adalah kontrak laporan SLA. Formula dan bentuk respons
// dibekukan di docs/CONTRACTS_N1_EXTENDED.md; handler hanya mem-parse query.
type DashboardHandler interface {
	Summary(c *fiber.Ctx) error
	Agents(c *fiber.Ctx) error
}

// registerDashboard memasang grup /dashboard dengan permission dashboard:read.
func registerDashboard(api fiber.Router, deps Dependencies) {
	if deps.Dashboard == nil || deps.JWT == nil || deps.Permissions == nil {
		return
	}

	requireAuth := middleware.RequireAuth(deps.JWT)
	read := middleware.RequirePermission(deps.Permissions, "dashboard:read")

	dashboard := api.Group("/dashboard", requireAuth, read)
	dashboard.Get("/summary", deps.Dashboard.Summary)
	dashboard.Get("/agents", deps.Dashboard.Agents)
}
