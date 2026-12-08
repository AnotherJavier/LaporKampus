package service_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/app/service"
	"github.com/vyerru/lapor-kampus/config"
	"github.com/vyerru/lapor-kampus/helper"
	"github.com/vyerru/lapor-kampus/middleware"
	"github.com/vyerru/lapor-kampus/route"
)

type userFixture struct {
	users  *fakeUserRepo
	tokens *fakeTokenRepo
	jwt    *helper.JWTManager
	app    *fiber.App
}

func newUserFixture(t *testing.T) *userFixture {
	t.Helper()

	users := newFakeUserRepo()
	tokens := newFakeTokenRepo()
	jwt := helper.NewJWTManager(testJWTSecret, "lapor-kampus", testAccessTTL)
	jwt.SetTokenVersionChecker(users)
	svc := service.NewUserService(users, tokens)

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	app := config.NewApp(logger, route.Dependencies{})

	group := app.Group("/users", middleware.RequireAuth(jwt))
	group.Get("", svc.List)
	group.Get("/:id", svc.Get)
	group.Post("", middleware.RequireJSON, svc.Create)
	group.Put("/:id", middleware.RequireJSON, svc.Replace)
	group.Patch("/:id", middleware.RequireJSON, svc.Patch)
	group.Patch("/:id/role", middleware.RequireJSON, svc.AssignRole)
	group.Patch("/:id/active", middleware.RequireJSON, svc.SetActive)

	return &userFixture{users: users, tokens: tokens, jwt: jwt, app: app}
}

func (f *userFixture) seed(t *testing.T, username, role string, active bool) model.UserCredential {
	t.Helper()

	hash, err := helper.HashPassword("Rahasia#123")
	if err != nil {
		t.Fatalf("gagal membuat hash: %v", err)
	}
	user, err := f.users.Create(context.Background(), model.UserCredential{
		Username:     username,
		Email:        username + "@example.com",
		PasswordHash: hash,
		Role:         role,
		IsActive:     active,
	})
	if err != nil {
		t.Fatalf("gagal menyiapkan pengguna: %v", err)
	}
	return f.users.users[user.ID]
}

func (f *userFixture) token(t *testing.T, userID int) string {
	t.Helper()

	credential, err := f.users.FindByID(context.Background(), userID)
	if err != nil {
		t.Fatalf("pengguna token tidak ada: %v", err)
	}
	token, err := f.jwt.GenerateAccess(credential.ID, credential.Username, credential.Role,
		credential.TokenVersion)
	if err != nil {
		t.Fatalf("gagal membuat access token: %v", err)
	}
	return token
}

func (f *userFixture) request(t *testing.T, method, path, body, token string) *http.Response {
	t.Helper()

	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequestWithContext(context.Background(), method, path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := f.app.Test(req, -1)
	if err != nil {
		t.Fatalf("request gagal: %v", err)
	}
	return resp
}

type errorBody struct {
	Success bool   `json:"success"`
	Code    string `json:"code"`
	Message string `json:"message"`
	Fields  map[string]string
}

type cursorBody struct {
	Success bool             `json:"success"`
	Data    []model.User     `json:"data"`
	Meta    model.CursorMeta `json:"meta"`
}

func TestUserServiceListCursorDanFilter(t *testing.T) {
	f := newUserFixture(t)
	actor := f.seed(t, "admin.utama", model.RoleAdmin, true)
	f.seed(t, "agen.satu", model.RoleAgen, true)
	f.seed(t, "agen.dua", model.RoleAgen, true)
	f.seed(t, "agen.nonaktif", model.RoleAgen, false)

	resp := f.request(t, http.MethodGet, "/users?limit=1&role=agen&is_active=true",
		"", f.token(t, actor.ID))
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		t.Fatalf("status = %d, ingin %d", resp.StatusCode, http.StatusOK)
	}

	body := decode[cursorBody](t, resp)
	if len(body.Data) != 1 {
		t.Fatalf("jumlah data = %d, ingin 1", len(body.Data))
	}
	if body.Data[0].Role != model.RoleAgen || !body.Data[0].IsActive {
		t.Fatalf("filter tidak diterapkan: %+v", body.Data[0])
	}
	if !body.Meta.HasMore || body.Meta.NextCursor == "" {
		t.Fatalf("meta = %+v, ingin has_more true dan next_cursor terisi", body.Meta)
	}

	resp = f.request(t, http.MethodGet, "/users?role=tamu", "", f.token(t, actor.ID))
	if resp.StatusCode != http.StatusUnprocessableEntity {
		_ = resp.Body.Close()
		t.Fatalf("role tidak dikenal status = %d, ingin 422", resp.StatusCode)
	}
	_ = resp.Body.Close()
}

func TestUserServiceCreateDanPatchKosong(t *testing.T) {
	f := newUserFixture(t)
	actor := f.seed(t, "admin.utama", model.RoleAdmin, true)

	resp := f.request(t, http.MethodPost, "/users",
		`{"username":"  budi.baru  ","email":"budi.baru@example.com","password":"Rahasia#123"}`,
		f.token(t, actor.ID))
	if resp.StatusCode != http.StatusCreated {
		_ = resp.Body.Close()
		t.Fatalf("status = %d, ingin 201", resp.StatusCode)
	}
	if location := resp.Header.Get("Location"); !strings.HasPrefix(location, "/api/v1/users/") {
		t.Fatalf("Location = %q, ingin diawali /api/v1/users/", location)
	}

	body := decode[successBody[model.User]](t, resp)
	if body.Data.Username != "budi.baru" {
		t.Fatalf("username = %q, ingin sudah di-trim", body.Data.Username)
	}
	if body.Data.Role != model.RoleMahasiswa || !body.Data.IsActive {
		t.Fatalf("default pengguna baru salah: %+v", body.Data)
	}

	stored, err := f.users.FindByUsername(context.Background(), "budi.baru")
	if err != nil {
		t.Fatalf("pengguna tidak tersimpan: %v", err)
	}
	if stored.PasswordHash == "Rahasia#123" ||
		!helper.VerifyPassword(stored.PasswordHash, "Rahasia#123") {
		t.Fatal("password harus disimpan sebagai hash yang cocok")
	}

	resp = f.request(t, http.MethodPost, "/users",
		`{"username":"budi.baru","email":"lain@example.com","password":"Rahasia#123"}`,
		f.token(t, actor.ID))
	if resp.StatusCode != http.StatusConflict {
		_ = resp.Body.Close()
		t.Fatalf("duplikat status = %d, ingin 409", resp.StatusCode)
	}
	_ = resp.Body.Close()

	resp = f.request(t, http.MethodPost, "/users",
		`{"username":"pengguna.aneh","email":"aneh@example.com","password":"Rahasia#123","role":"tamu"}`,
		f.token(t, actor.ID))
	if resp.StatusCode != http.StatusUnprocessableEntity {
		_ = resp.Body.Close()
		t.Fatalf("role invalid status = %d, ingin 422", resp.StatusCode)
	}
	_ = resp.Body.Close()

	resp = f.request(t, http.MethodPatch, "/users/"+itoa(stored.ID), `{}`, f.token(t, actor.ID))
	if resp.StatusCode != http.StatusBadRequest {
		_ = resp.Body.Close()
		t.Fatalf("patch kosong status = %d, ingin 400", resp.StatusCode)
	}
	_ = resp.Body.Close()
}

func TestUserServiceTolakModifikasiDiriSendiri(t *testing.T) {
	f := newUserFixture(t)
	actor := f.seed(t, "admin.utama", model.RoleAdmin, true)
	token := f.token(t, actor.ID)

	resp := f.request(t, http.MethodPatch, "/users/"+itoa(actor.ID)+"/role",
		`{"role":"supervisor"}`, token)
	if resp.StatusCode != http.StatusForbidden {
		_ = resp.Body.Close()
		t.Fatalf("ubah role sendiri status = %d, ingin 403", resp.StatusCode)
	}
	body := decode[errorBody](t, resp)
	if body.Code != "CANNOT_MODIFY_SELF" {
		t.Fatalf("code = %q, ingin CANNOT_MODIFY_SELF", body.Code)
	}

	resp = f.request(t, http.MethodPatch, "/users/"+itoa(actor.ID)+"/active",
		`{"is_active":false}`, token)
	if resp.StatusCode != http.StatusForbidden {
		_ = resp.Body.Close()
		t.Fatalf("nonaktifkan diri status = %d, ingin 403", resp.StatusCode)
	}
	_ = resp.Body.Close()

	if current := f.users.users[actor.ID]; current.Role != model.RoleAdmin || !current.IsActive {
		t.Fatalf("data admin berubah: %+v", current)
	}
}

func TestUserServiceLindungiAdminTerakhir(t *testing.T) {
	f := newUserFixture(t)
	actor := f.seed(t, "supervisor.satu", model.RoleSupervisor, true)
	target := f.seed(t, "admin.terakhir", model.RoleAdmin, true)

	resp := f.request(t, http.MethodPatch, "/users/"+itoa(target.ID)+"/active",
		`{"is_active":false}`, f.token(t, actor.ID))
	if resp.StatusCode != http.StatusConflict {
		_ = resp.Body.Close()
		t.Fatalf("status = %d, ingin 409", resp.StatusCode)
	}
	body := decode[errorBody](t, resp)
	if body.Code != "LAST_ADMIN_PROTECTED" {
		t.Fatalf("code = %q, ingin LAST_ADMIN_PROTECTED", body.Code)
	}

	if current := f.users.users[target.ID]; !current.IsActive {
		t.Fatal("admin terakhir tidak boleh ikut dinonaktifkan")
	}
}

func TestUserServiceRoleChangeMencabutTokenLama(t *testing.T) {
	f := newUserFixture(t)
	actor := f.seed(t, "admin.utama", model.RoleAdmin, true)
	target := f.seed(t, "mahasiswa.satu", model.RoleMahasiswa, true)

	oldToken := f.token(t, target.ID)
	if err := f.tokens.Create(context.Background(), model.RefreshToken{
		UserID:    target.ID,
		TokenHash: "refresh-token-mahasiswa",
	}); err != nil {
		t.Fatalf("gagal menyiapkan refresh token: %v", err)
	}

	resp := f.request(t, http.MethodPatch, "/users/"+itoa(target.ID)+"/role",
		`{"role":"agen"}`, f.token(t, actor.ID))
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		t.Fatalf("status = %d, ingin 200", resp.StatusCode)
	}
	_ = resp.Body.Close()

	updated := f.users.users[target.ID]
	if updated.Role != model.RoleAgen {
		t.Fatalf("role = %q, ingin agen", updated.Role)
	}
	if updated.TokenVersion != target.TokenVersion+1 {
		t.Fatalf("token_version = %d, ingin %d", updated.TokenVersion, target.TokenVersion+1)
	}
	for _, token := range f.tokens.byHash {
		if token.UserID == target.ID && token.RevokedAt == nil {
			t.Fatalf("refresh token pengguna belum dicabut: %+v", token)
		}
	}

	if _, err := f.jwt.ValidateAccess(context.Background(), oldToken); !errors.Is(err, helper.ErrTokenRevoked) {
		t.Fatalf("token lama error = %v, ingin ErrTokenRevoked", err)
	}

	newToken := f.token(t, target.ID)
	authUser, err := f.jwt.ValidateAccess(context.Background(), newToken)
	if err != nil {
		t.Fatalf("token baru harus valid: %v", err)
	}
	if authUser.Role != model.RoleAgen {
		t.Fatalf("role klaim = %q, ingin agen", authUser.Role)
	}
}

func TestUserServiceGetNotFound(t *testing.T) {
	f := newUserFixture(t)
	actor := f.seed(t, "admin.utama", model.RoleAdmin, true)

	resp := f.request(t, http.MethodGet, "/users/9999", "", f.token(t, actor.ID))
	if resp.StatusCode != http.StatusNotFound {
		_ = resp.Body.Close()
		t.Fatalf("status = %d, ingin 404", resp.StatusCode)
	}
	_ = resp.Body.Close()
}

func itoa(value int) string {
	return strconv.Itoa(value)
}
