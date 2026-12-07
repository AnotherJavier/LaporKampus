package route

import (
	"github.com/gofiber/fiber/v2"

	"github.com/vyerru/lapor-kampus/middleware"
)

// CategoryHandler adalah kontrak endpoint kategori yang dipenuhi app/service.
// Sama seperti AuthHandler, route mendefinisikan interface sendiri agar tidak
// bergantung pada implementasi dan bisa diuji dengan handler palsu.
type CategoryHandler interface {
	List(c *fiber.Ctx) error
	Create(c *fiber.Ctx) error
	Update(c *fiber.Ctx) error
	Patch(c *fiber.Ctx) error
	Delete(c *fiber.Ctx) error
}

// registerCategories memasang grup /categories. Grup hanya aktif bila handler,
// JWT, dan permission set sudah dirakit di main, sehingga build dan test route
// tetap hijau sebelum wiring.
func registerCategories(api fiber.Router, deps Dependencies) {
	if deps.Category == nil || deps.JWT == nil || deps.Permissions == nil {
		return
	}

	requireAuth := middleware.RequireAuth(deps.JWT)
	manage := middleware.RequirePermission(deps.Permissions, "category:manage")

	categories := api.Group("/categories", requireAuth)
	categories.Get("", deps.Category.List)
	categories.Post("", middleware.RequireJSON, manage, deps.Category.Create)
	categories.Put("/:id", middleware.RequireJSON, manage, deps.Category.Update)
	categories.Patch("/:id", middleware.RequireJSON, manage, deps.Category.Patch)
	categories.Delete("/:id", manage, deps.Category.Delete)
}
