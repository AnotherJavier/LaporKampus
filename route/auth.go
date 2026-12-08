package route

import (
	"github.com/gofiber/fiber/v2"

	"github.com/vyerru/lapor-kampus/middleware"
)

// AuthHandler adalah kontrak endpoint autentikasi yang dipenuhi app/service.
// route mendefinisikan interface miliknya sendiri agar paket ini tidak
// bergantung pada implementasi service dan bisa diuji dengan handler palsu.
type AuthHandler interface {
	Register(c *fiber.Ctx) error
	Login(c *fiber.Ctx) error
	Refresh(c *fiber.Ctx) error
	Logout(c *fiber.Ctx) error
	Me(c *fiber.Ctx) error
}

// registerAuth memasang grup /auth. Grup hanya aktif bila handler sudah
// dirakit di main, sehingga build dan test route tetap hijau sebelum wiring.
func registerAuth(api fiber.Router, deps Dependencies) {
	if deps.Auth == nil {
		return
	}

	auth := api.Group("/auth")
	auth.Post("/register", middleware.RequireJSON,
		deps.RateLimiter.Policy(middleware.RateLimitRegister), deps.Auth.Register)
	auth.Post("/login", middleware.RequireJSON,
		deps.RateLimiter.Policy(middleware.RateLimitLogin),
		middleware.LoginRateLimiter(), deps.Auth.Login)
	auth.Post("/refresh", middleware.RequireJSON,
		deps.RateLimiter.Policy(middleware.RateLimitRefresh), deps.Auth.Refresh)

	// Endpoint terautentikasi baru bisa dipasang bila JWT manager tersedia.
	// Wiring di main selalu mengisi keduanya; penjagaan ini hanya mencegah
	// panic bila route dipakai dengan dependency yang belum lengkap.
	if deps.JWT == nil {
		return
	}
	requireAuth := middleware.RequireAuth(deps.JWT)
	auth.Post("/logout", requireAuth, deps.Auth.Logout)
	auth.Get("/me", requireAuth, deps.Auth.Me)
}
