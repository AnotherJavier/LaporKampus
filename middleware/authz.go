package middleware

import (
	"github.com/gofiber/fiber/v2"

	"github.com/vyerru/lapor-kampus/helper"
)

// RequirePermission memeriksa apakah role pengguna memiliki permission tertentu.
func RequirePermission(perms *helper.PermissionSet, permission string) fiber.Handler {
	return func(c *fiber.Ctx) error {
		user, ok := helper.CurrentUser(c)
		if !ok {
			return helper.Unauthorized("belum terautentikasi")
		}
		if !perms.Can(user.Role, permission) {
			return helper.Forbidden("role " + user.Role + " tidak memiliki hak " + permission)
		}
		return c.Next()
	}
}

// RequireAnyPermission meloloskan pengguna yang memiliki minimal satu dari
// permission yang disebutkan. Dipakai pada endpoint yang dapat diakses lebih
// dari satu peran dengan hak berbeda (mis. daftar tiket: read:own atau read:all).
func RequireAnyPermission(perms *helper.PermissionSet, permissions ...string) fiber.Handler {
	return func(c *fiber.Ctx) error {
		user, ok := helper.CurrentUser(c)
		if !ok {
			return helper.Unauthorized("belum terautentikasi")
		}
		for _, permission := range permissions {
			if perms.Can(user.Role, permission) {
				return c.Next()
			}
		}
		return helper.Forbidden("role " + user.Role + " tidak memiliki hak akses yang dibutuhkan")
	}
}

// RequireRole membatasi endpoint pada daftar role tertentu.
func RequireRole(roles ...string) fiber.Handler {
	allowed := make(map[string]struct{}, len(roles))
	for _, role := range roles {
		allowed[role] = struct{}{}
	}
	return func(c *fiber.Ctx) error {
		user, ok := helper.CurrentUser(c)
		if !ok {
			return helper.Unauthorized("belum terautentikasi")
		}
		if _, granted := allowed[user.Role]; !granted {
			return helper.Forbidden("role Anda tidak berhak mengakses endpoint ini")
		}
		return c.Next()
	}
}
