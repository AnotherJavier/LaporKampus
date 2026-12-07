//go:build integration

package integration

import (
	"context"
	"net/http"
	"testing"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/app/repository"
	"github.com/vyerru/lapor-kampus/helper"
)

// Kasus 1: keempat peran (mahasiswa, agen, supervisor, admin) dapat login
// dan /api/v1/auth/me mengembalikan peran yang sesuai.
func TestAuthRoles_LoginAndMeAllRoles(t *testing.T) {
	roles := []string{
		model.RoleMahasiswa,
		model.RoleAgen,
		model.RoleSupervisor,
		model.RoleAdmin,
	}

	for _, role := range roles {
		t.Run(role, func(t *testing.T) {
			pool := setupTestPool(t)
			// Instance app baru per peran agar LoginRateLimiter bersih.
			app := newAuthApp(t, pool)
			userRepo := repository.NewUserRepository(pool)

			username := "user." + role
			email := role + "@kampus.ac.id"
			password := "Rahasia123"

			hash, err := helper.HashPassword(password)
			if err != nil {
				t.Fatalf("HashPassword gagal: %v", err)
			}

			created, err := userRepo.Create(context.Background(), model.UserCredential{
				Username:     username,
				Email:        email,
				PasswordHash: hash,
				Role:         role,
				IsActive:     true,
			})
			if err != nil {
				t.Fatalf("Create user role %s gagal: %v", role, err)
			}
			if created.Role != role {
				t.Fatalf("role tersimpan = %q, ingin %q", created.Role, role)
			}

			// Login lewat HTTP -> 200 dan token terisi
			loginBody := `{"username":"` + username + `","password":"` + password + `"}`
			respLogin := doAuthRequest(t, app, http.MethodPost, "/api/v1/auth/login", loginBody, "")
			if respLogin.StatusCode != http.StatusOK {
				_ = respLogin.Body.Close()
				t.Fatalf("login role %s status = %d, ingin %d", role, respLogin.StatusCode, http.StatusOK)
			}
			pair := decodeJSONBody[apiSuccess[model.TokenPair]](t, respLogin).Data
			if pair.AccessToken == "" || pair.RefreshToken == "" {
				t.Fatalf("token untuk role %s tidak boleh kosong: %+v", role, pair)
			}
			if pair.ExpiresIn <= 0 {
				t.Fatalf("expires_in untuk role %s = %d, harus > 0", role, pair.ExpiresIn)
			}

			// GET /api/v1/auth/me dengan token -> 200 dan field role sesuai
			respMe := doAuthRequest(t, app, http.MethodGet, "/api/v1/auth/me", "", pair.AccessToken)
			if respMe.StatusCode != http.StatusOK {
				_ = respMe.Body.Close()
				t.Fatalf("/me role %s status = %d, ingin %d", role, respMe.StatusCode, http.StatusOK)
			}
			me := decodeJSONBody[apiSuccess[model.User]](t, respMe).Data
			if me.ID != created.ID || me.Username != username || me.Email != email {
				t.Fatalf("data /me tidak sesuai: %+v", me)
			}
			if me.Role != role {
				t.Fatalf("/me role = %q, ingin %q", me.Role, role)
			}
		})
	}
}

// Kasus 2: mass-assignment pada POST /api/v1/auth/register dengan "role":"admin"
// tetap menghasilkan 201 Created dengan peran mahasiswa di respons maupun database.
func TestAuthRoles_RegisterMassAssignmentIgnored(t *testing.T) {
	pool := setupTestPool(t)
	app := newAuthApp(t, pool)
	userRepo := repository.NewUserRepository(pool)

	payload := `{"username":"maba.baru","email":"maba@kampus.ac.id","password":"Rahasia123","role":"admin"}`
	resp := doAuthRequest(t, app, http.MethodPost, "/api/v1/auth/register", payload, "")
	if resp.StatusCode != http.StatusCreated {
		_ = resp.Body.Close()
		t.Fatalf("register status = %d, ingin %d", resp.StatusCode, http.StatusCreated)
	}

	body := decodeJSONBody[apiSuccess[model.User]](t, resp)
	if body.Data.Role != model.RoleMahasiswa {
		t.Fatalf("response role = %q, ingin %q", body.Data.Role, model.RoleMahasiswa)
	}

	stored, err := userRepo.FindByUsername(context.Background(), "maba.baru")
	if err != nil {
		t.Fatalf("FindByUsername gagal: %v", err)
	}
	if stored.Role != model.RoleMahasiswa {
		t.Fatalf("database role = %q, ingin %q", stored.Role, model.RoleMahasiswa)
	}
}
