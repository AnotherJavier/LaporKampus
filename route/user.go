package route

import (
	"github.com/gofiber/fiber/v2"

	"github.com/vyerru/lapor-kampus/middleware"
)

// UserHandler adalah kontrak endpoint admin user. Service mengisi username,
// email, peran, status aktif, validasi, repository, dan token revocation.
type UserHandler interface {
	List(c *fiber.Ctx) error
	Get(c *fiber.Ctx) error
	Create(c *fiber.Ctx) error
	Replace(c *fiber.Ctx) error
	Patch(c *fiber.Ctx) error
	AssignRole(c *fiber.Ctx) error
	SetActive(c *fiber.Ctx) error
}

// registerUsers memasang grup /users. Grup hanya aktif bila handler, JWT,
// dan permission set terisi; route ini tidak mengimplementasikan service.
func registerUsers(api fiber.Router, deps Dependencies) {
	if deps.User == nil || deps.JWT == nil || deps.Permissions == nil {
		return
	}

	requireAuth := middleware.RequireAuth(deps.JWT)
	manage := middleware.RequirePermission(deps.Permissions, "user:manage")

	users := api.Group("/users", requireAuth, manage)
	users.Get("", deps.User.List)
	users.Get("/:id", deps.User.Get)
	users.Post("", middleware.RequireJSON, deps.User.Create)
	users.Put("/:id", middleware.RequireJSON, deps.User.Replace)
	users.Patch("/:id", middleware.RequireJSON, deps.User.Patch)
	users.Patch("/:id/role", middleware.RequireJSON, deps.User.AssignRole)
	users.Patch("/:id/active", middleware.RequireJSON, deps.User.SetActive)
}
