package route_test

import (
	"testing"

	"github.com/gofiber/fiber/v2"

	"github.com/vyerru/lapor-kampus/helper"
	"github.com/vyerru/lapor-kampus/route"
)

func TestRemainingContractsInertWithoutDependencies(t *testing.T) {
	app := newTestApp()
	for _, registered := range app.GetRoutes() {
		switch registered.Path {
		case "/api/v1/users",
			"/api/v1/users/:id",
			"/api/v1/users/:id/role",
			"/api/v1/users/:id/active",
			"/api/v1/tickets/:id/messages",
			"/api/v1/tickets/:id/csat":
			t.Fatalf("route %s %s aktif padahal dependency nil", registered.Method, registered.Path)
		}
	}
}

func TestRemainingContractsRegister(t *testing.T) {
	handler := fakeRemainingHandler{}
	jwt := helper.NewJWTManager(
		"rahasia-tes-yang-cukup-panjang-32",
		"lapor-kampus",
		15,
	)
	app := newTestAppWith(route.Dependencies{
		JWT:         jwt,
		Permissions: helper.DefaultPermissionSet(),
		User:        handler,
		Message:     handler,
		CSAT:        handler,
	})

	assertRoutePresent(t, app, fiber.MethodGet, "/api/v1/users")
	assertRoutePresent(t, app, fiber.MethodGet, "/api/v1/users/:id")
	assertRoutePresent(t, app, fiber.MethodPost, "/api/v1/users")
	assertRoutePresent(t, app, fiber.MethodPut, "/api/v1/users/:id")
	assertRoutePresent(t, app, fiber.MethodPatch, "/api/v1/users/:id")
	assertRoutePresent(t, app, fiber.MethodPatch, "/api/v1/users/:id/role")
	assertRoutePresent(t, app, fiber.MethodPatch, "/api/v1/users/:id/active")
	assertRoutePresent(t, app, fiber.MethodGet, "/api/v1/tickets/:id/messages")
	assertRoutePresent(t, app, fiber.MethodPost, "/api/v1/tickets/:id/messages")
	assertRoutePresent(t, app, fiber.MethodPost, "/api/v1/tickets/:id/csat")
}

type fakeRemainingHandler struct{}

func (fakeRemainingHandler) List(c *fiber.Ctx) error       { return nil }
func (fakeRemainingHandler) Get(c *fiber.Ctx) error        { return nil }
func (fakeRemainingHandler) Create(c *fiber.Ctx) error     { return nil }
func (fakeRemainingHandler) Replace(c *fiber.Ctx) error    { return nil }
func (fakeRemainingHandler) Patch(c *fiber.Ctx) error      { return nil }
func (fakeRemainingHandler) AssignRole(c *fiber.Ctx) error { return nil }
func (fakeRemainingHandler) SetActive(c *fiber.Ctx) error  { return nil }

func (fakeRemainingHandler) UnreadCount(c *fiber.Ctx) error { return nil }
func (fakeRemainingHandler) MarkRead(c *fiber.Ctx) error    { return nil }
func (fakeRemainingHandler) MarkAllRead(c *fiber.Ctx) error { return nil }
func (fakeRemainingHandler) Escalate(c *fiber.Ctx) error    { return nil }
func (fakeRemainingHandler) Summary(c *fiber.Ctx) error     { return nil }
func (fakeRemainingHandler) Agents(c *fiber.Ctx) error      { return nil }

func assertRoutePresent(t *testing.T, app *fiber.App, method, path string) {
	t.Helper()
	for _, route := range app.GetRoutes() {
		if route.Method == method && route.Path == path {
			return
		}
	}
	t.Fatalf("route %s %s tidak terdaftar", method, path)
}
