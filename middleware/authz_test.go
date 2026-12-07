package middleware_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/helper"
	"github.com/vyerru/lapor-kampus/middleware"
)

// newAuthzTestApp merakit app Fiber minimal. Error handler-nya memetakan
// helper.AppError dengan cara yang sama seperti error handler produksi,
// sehingga status dan kode mesin yang diuji mencerminkan perilaku nyata.
func newAuthzTestApp() *fiber.App {
	return fiber.New(fiber.Config{
		ErrorHandler: func(c *fiber.Ctx, err error) error {
			var appErr *helper.AppError
			if errors.As(err, &appErr) {
				return c.Status(appErr.Status).JSON(fiber.Map{
					"success": false,
					"code":    appErr.Code,
					"message": appErr.Message,
				})
			}
			return c.SendStatus(fiber.StatusInternalServerError)
		},
	})
}

// withAuthUser meniru middleware.RequireAuth yang sudah menaruh pengguna di
// locals; test ini hanya memusatkan perhatian pada lapisan otorisasi.
func withAuthUser(role string) fiber.Handler {
	return func(c *fiber.Ctx) error {
		c.Locals(helper.LocalsAuthUser, model.AuthUser{
			UserID:   1,
			Username: "pengguna.uji",
			Role:     role,
		})
		return c.Next()
	}
}

type probeResult struct {
	Status int
	Code   string
}

func runProbe(t *testing.T, app *fiber.App) probeResult {
	t.Helper()

	resp, err := app.Test(httptest.NewRequestWithContext(
		context.Background(), http.MethodGet, "/probe", nil), -1)
	if err != nil {
		t.Fatalf("request gagal: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	result := probeResult{Status: resp.StatusCode}
	if resp.StatusCode >= 400 {
		var body struct {
			Code string `json:"code"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatalf("body error bukan JSON: %v", err)
		}
		result.Code = body.Code
	}
	return result
}

func TestRequirePermissionMatriksPeran(t *testing.T) {
	perms := helper.DefaultPermissionSet()

	cases := []struct {
		name       string
		role       string
		permission string
		wantStatus int
		wantCode   string
	}{
		{
			name:       "mahasiswa boleh membuat tiket",
			role:       model.RoleMahasiswa,
			permission: "ticket:create",
			wantStatus: fiber.StatusNoContent,
		},
		{
			name:       "mahasiswa tidak boleh membaca semua tiket",
			role:       model.RoleMahasiswa,
			permission: "ticket:read:all",
			wantStatus: fiber.StatusForbidden,
			wantCode:   helper.CodeForbidden,
		},
		{
			name:       "mahasiswa boleh menutup tiket yang selesai",
			role:       model.RoleMahasiswa,
			permission: "ticket:close",
			wantStatus: fiber.StatusNoContent,
		},
		{
			name:       "agen boleh membaca semua tiket",
			role:       model.RoleAgen,
			permission: "ticket:read:all",
			wantStatus: fiber.StatusNoContent,
		},
		{
			name:       "agen tidak boleh membuka dasbor",
			role:       model.RoleAgen,
			permission: "dashboard:read",
			wantStatus: fiber.StatusForbidden,
			wantCode:   helper.CodeForbidden,
		},
		{
			name:       "supervisor boleh membuka dasbor",
			role:       model.RoleSupervisor,
			permission: "dashboard:read",
			wantStatus: fiber.StatusNoContent,
		},
		{
			name:       "supervisor boleh membuat tiket",
			role:       model.RoleSupervisor,
			permission: "ticket:create",
			wantStatus: fiber.StatusNoContent,
		},
		{
			name:       "supervisor tidak boleh mengelola kategori",
			role:       model.RoleSupervisor,
			permission: "category:manage",
			wantStatus: fiber.StatusForbidden,
			wantCode:   helper.CodeForbidden,
		},
		{
			name:       "admin boleh mengelola kategori",
			role:       model.RoleAdmin,
			permission: "category:manage",
			wantStatus: fiber.StatusNoContent,
		},
		{
			name:       "admin tidak boleh mengelola pengguna",
			role:       model.RoleAdmin,
			permission: "user:manage",
			wantStatus: fiber.StatusForbidden,
			wantCode:   helper.CodeForbidden,
		},
		{
			name:       "role tidak dikenal ditolak",
			role:       "role.asing",
			permission: "ticket:read:own",
			wantStatus: fiber.StatusForbidden,
			wantCode:   helper.CodeForbidden,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app := newAuthzTestApp()
			app.Get("/probe",
				withAuthUser(tc.role),
				middleware.RequirePermission(perms, tc.permission),
				func(c *fiber.Ctx) error { return c.SendStatus(fiber.StatusNoContent) },
			)

			got := runProbe(t, app)
			if got.Status != tc.wantStatus {
				t.Fatalf("status = %d, ingin %d", got.Status, tc.wantStatus)
			}
			if tc.wantCode != "" && got.Code != tc.wantCode {
				t.Fatalf("code = %q, ingin %q", got.Code, tc.wantCode)
			}
		})
	}
}

func TestRequirePermissionTanpaPengguna(t *testing.T) {
	app := newAuthzTestApp()
	app.Get("/probe",
		middleware.RequirePermission(helper.DefaultPermissionSet(), "ticket:read:own"),
		func(c *fiber.Ctx) error { return c.SendStatus(fiber.StatusNoContent) },
	)

	got := runProbe(t, app)
	if got.Status != fiber.StatusUnauthorized {
		t.Fatalf("status = %d, ingin %d", got.Status, fiber.StatusUnauthorized)
	}
	if got.Code != helper.CodeUnauthorized {
		t.Fatalf("code = %q, ingin %q", got.Code, helper.CodeUnauthorized)
	}
}

func TestRequireRole(t *testing.T) {
	cases := []struct {
		name       string
		role       string
		allowed    []string
		wantStatus int
		wantCode   string
	}{
		{
			name:       "admin diizinkan",
			role:       model.RoleAdmin,
			allowed:    []string{model.RoleAdmin, model.RoleSupervisor},
			wantStatus: fiber.StatusNoContent,
		},
		{
			name:       "agen diizinkan",
			role:       model.RoleAgen,
			allowed:    []string{model.RoleAgen},
			wantStatus: fiber.StatusNoContent,
		},
		{
			name:       "mahasiswa ditolak",
			role:       model.RoleMahasiswa,
			allowed:    []string{model.RoleAdmin, model.RoleSupervisor},
			wantStatus: fiber.StatusForbidden,
			wantCode:   helper.CodeForbidden,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app := newAuthzTestApp()
			app.Get("/probe",
				withAuthUser(tc.role),
				middleware.RequireRole(tc.allowed...),
				func(c *fiber.Ctx) error { return c.SendStatus(fiber.StatusNoContent) },
			)

			got := runProbe(t, app)
			if got.Status != tc.wantStatus {
				t.Fatalf("status = %d, ingin %d", got.Status, tc.wantStatus)
			}
			if tc.wantCode != "" && got.Code != tc.wantCode {
				t.Fatalf("code = %q, ingin %q", got.Code, tc.wantCode)
			}
		})
	}
}

func TestRequireRoleTanpaPengguna(t *testing.T) {
	app := newAuthzTestApp()
	app.Get("/probe",
		middleware.RequireRole(model.RoleAdmin),
		func(c *fiber.Ctx) error { return c.SendStatus(fiber.StatusNoContent) },
	)

	got := runProbe(t, app)
	if got.Status != fiber.StatusUnauthorized {
		t.Fatalf("status = %d, ingin %d", got.Status, fiber.StatusUnauthorized)
	}
	if got.Code != helper.CodeUnauthorized {
		t.Fatalf("code = %q, ingin %q", got.Code, helper.CodeUnauthorized)
	}
}

func TestRequireAnyPermission(t *testing.T) {
	cases := []struct {
		name       string
		role       string
		keys       []string
		wantStatus int
		wantCode   string
	}{
		{
			name:       "mahasiswa lolos lewat read:own",
			role:       model.RoleMahasiswa,
			keys:       []string{"ticket:read:own", "ticket:read:all"},
			wantStatus: fiber.StatusNoContent,
		},
		{
			name:       "agen lolos lewat read:all",
			role:       model.RoleAgen,
			keys:       []string{"ticket:read:own", "ticket:read:all"},
			wantStatus: fiber.StatusNoContent,
		},
		{
			name:       "mahasiswa lolos ubah status lewat ticket:close",
			role:       model.RoleMahasiswa,
			keys:       []string{"ticket:update", "ticket:close"},
			wantStatus: fiber.StatusNoContent,
		},
		{
			name:       "mahasiswa ditolak menugaskan tiket",
			role:       model.RoleMahasiswa,
			keys:       []string{"ticket:assign"},
			wantStatus: fiber.StatusForbidden,
			wantCode:   helper.CodeForbidden,
		},
		{
			name:       "tanpa permission sama sekali ditolak",
			role:       model.RoleAdmin,
			keys:       nil,
			wantStatus: fiber.StatusForbidden,
			wantCode:   helper.CodeForbidden,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app := newAuthzTestApp()
			app.Get("/probe",
				withAuthUser(tc.role),
				middleware.RequireAnyPermission(helper.DefaultPermissionSet(), tc.keys...),
				func(c *fiber.Ctx) error { return c.SendStatus(fiber.StatusNoContent) },
			)

			got := runProbe(t, app)
			if got.Status != tc.wantStatus {
				t.Fatalf("status = %d, ingin %d", got.Status, tc.wantStatus)
			}
			if tc.wantCode != "" && got.Code != tc.wantCode {
				t.Fatalf("code = %q, ingin %q", got.Code, tc.wantCode)
			}
		})
	}
}

func TestRequireAnyPermissionTanpaPengguna(t *testing.T) {
	app := newAuthzTestApp()
	app.Get("/probe",
		middleware.RequireAnyPermission(helper.DefaultPermissionSet(),
			"ticket:read:own", "ticket:read:all"),
		func(c *fiber.Ctx) error { return c.SendStatus(fiber.StatusNoContent) },
	)

	got := runProbe(t, app)
	if got.Status != fiber.StatusUnauthorized {
		t.Fatalf("status = %d, ingin %d", got.Status, fiber.StatusUnauthorized)
	}
	if got.Code != helper.CodeUnauthorized {
		t.Fatalf("code = %q, ingin %q", got.Code, helper.CodeUnauthorized)
	}
}
