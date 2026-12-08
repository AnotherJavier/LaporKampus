package route_test

import (
	"testing"

	"github.com/gofiber/fiber/v2"

	"github.com/vyerru/lapor-kampus/helper"
	"github.com/vyerru/lapor-kampus/route"
)

func TestExtendedContractsInertWithoutDependencies(t *testing.T) {
	app := newTestApp()
	for _, registered := range app.GetRoutes() {
		switch registered.Path {
		case "/api/v1/notifications",
			"/api/v1/notifications/unread-count",
			"/api/v1/notifications/:id/read",
			"/api/v1/notifications/read-all",
			"/api/v1/tickets/:id/escalate",
			"/api/v1/dashboard/summary",
			"/api/v1/dashboard/agents":
			t.Fatalf("route %s %s aktif padahal dependency nil", registered.Method, registered.Path)
		}
	}
}

func TestExtendedContractsRegister(t *testing.T) {
	handler := fakeRemainingHandler{}
	app := newTestAppWith(route.Dependencies{
		JWT: helper.NewJWTManager(
			"rahasia-tes-yang-cukup-panjang-32",
			"lapor-kampus",
			15,
		),
		Permissions:  helper.DefaultPermissionSet(),
		Notification: handler,
		Escalation:   handler,
		Dashboard:    handler,
	})

	assertRoutePresent(t, app, fiber.MethodGet, "/api/v1/notifications")
	assertRoutePresent(t, app, fiber.MethodGet, "/api/v1/notifications/unread-count")
	assertRoutePresent(t, app, fiber.MethodPost, "/api/v1/notifications/:id/read")
	assertRoutePresent(t, app, fiber.MethodPost, "/api/v1/notifications/read-all")
	assertRoutePresent(t, app, fiber.MethodPost, "/api/v1/tickets/:id/escalate")
	assertRoutePresent(t, app, fiber.MethodGet, "/api/v1/dashboard/summary")
	assertRoutePresent(t, app, fiber.MethodGet, "/api/v1/dashboard/agents")
}
