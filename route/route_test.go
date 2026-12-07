package route_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/config"
	"github.com/vyerru/lapor-kampus/helper"
	"github.com/vyerru/lapor-kampus/route"
)

func newTestApp() *fiber.App {
	return newTestAppWith(route.Dependencies{})
}

func newTestAppWith(deps route.Dependencies) *fiber.App {
	deps.AppName = "LaporKampus"
	deps.Env = "test"
	deps.Version = "1.2.3"
	deps.Commit = "abc1234"
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return config.NewApp(logger, deps)
}

func TestHealthContract(t *testing.T) {
	app := newTestApp()

	resp, err := app.Test(httptest.NewRequestWithContext(
		context.Background(), http.MethodGet, "/api/v1/health", nil), -1)
	if err != nil {
		t.Fatalf("request gagal: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, ingin %d", resp.StatusCode, http.StatusOK)
	}
	if resp.Header.Get("X-Request-Id") == "" {
		t.Fatal("header X-Request-Id kosong")
	}
	if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q, ingin %q", got, "nosniff")
	}

	var body struct {
		Success bool           `json:"success"`
		Message string         `json:"message"`
		Data    map[string]any `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("body bukan JSON: %v", err)
	}
	if !body.Success {
		t.Fatal("success harus true")
	}
	if body.Message != "aplikasi sehat" {
		t.Fatalf("message = %q, ingin %q", body.Message, "aplikasi sehat")
	}
	if body.Data["service"] != "LaporKampus" {
		t.Fatalf("data.service = %v, ingin %q", body.Data["service"], "LaporKampus")
	}
	if body.Data["version"] != "1.2.3" {
		t.Fatalf("data.version = %v, ingin %q", body.Data["version"], "1.2.3")
	}
	if body.Data["commit"] != "abc1234" {
		t.Fatalf("data.commit = %v, ingin %q", body.Data["commit"], "abc1234")
	}
}

func TestReadyzTanpaDependency(t *testing.T) {
	app := newTestApp()

	resp, err := app.Test(httptest.NewRequestWithContext(
		context.Background(), http.MethodGet, "/api/v1/readyz", nil), -1)
	if err != nil {
		t.Fatalf("request gagal: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, ingin %d", resp.StatusCode, http.StatusOK)
	}

	var body struct {
		Success bool           `json:"success"`
		Data    map[string]any `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("body bukan JSON: %v", err)
	}
	if !body.Success {
		t.Fatal("success harus true")
	}
	if body.Data["postgres"] != false || body.Data["mongodb"] != false {
		t.Fatalf("dependency nil harus dilaporkan false: %v", body.Data)
	}
}

func TestUnknownRouteEnvelope(t *testing.T) {
	app := newTestApp()

	resp, err := app.Test(httptest.NewRequestWithContext(
		context.Background(), http.MethodGet, "/api/v1/tidak-ada", nil), -1)
	if err != nil {
		t.Fatalf("request gagal: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, ingin %d", resp.StatusCode, http.StatusNotFound)
	}

	var body model.ErrorResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("body bukan JSON: %v", err)
	}
	if body.Code != helper.CodeNotFound {
		t.Fatalf("code = %q, ingin %q", body.Code, helper.CodeNotFound)
	}
	if body.RequestID == "" {
		t.Fatal("request_id harus terisi")
	}
	if body.RequestID != resp.Header.Get("X-Request-Id") {
		t.Fatalf("request_id body %q beda dengan header %q",
			body.RequestID, resp.Header.Get("X-Request-Id"))
	}
}

func TestMethodNotAllowedTetapEnvelope(t *testing.T) {
	app := newTestApp()

	resp, err := app.Test(httptest.NewRequestWithContext(
		context.Background(), http.MethodPost, "/api/v1/health", nil), -1)
	if err != nil {
		t.Fatalf("request gagal: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, ingin %d", resp.StatusCode, http.StatusMethodNotAllowed)
	}

	var body model.ErrorResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("body bukan JSON: %v", err)
	}
	if body.Code != helper.CodeBadRequest {
		t.Fatalf("code = %q, ingin %q", body.Code, helper.CodeBadRequest)
	}
}

func TestCORSPreflight(t *testing.T) {
	app := newTestApp()
	origin := "http://localhost:5173"

	req := httptest.NewRequestWithContext(
		context.Background(), http.MethodOptions, "/api/v1/health", nil)
	req.Header.Set("Origin", origin)
	req.Header.Set("Access-Control-Request-Method", http.MethodGet)

	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatalf("request gagal: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d, ingin %d", resp.StatusCode, http.StatusNoContent)
	}
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != origin {
		t.Fatalf("Access-Control-Allow-Origin = %q, ingin %q", got, origin)
	}
}

// fakeAuthHandler memenuhi route.AuthHandler sehingga kontrak route bisa
// diuji tanpa repository, service, atau database.
type fakeAuthHandler struct{}

func (fakeAuthHandler) Register(c *fiber.Ctx) error {
	return helper.Success(c, fiber.StatusCreated, "register dipanggil", nil)
}

func (fakeAuthHandler) Login(c *fiber.Ctx) error {
	return helper.Success(c, fiber.StatusOK, "login dipanggil", nil)
}

func (fakeAuthHandler) Refresh(c *fiber.Ctx) error {
	return helper.Success(c, fiber.StatusOK, "refresh dipanggil", nil)
}

func (fakeAuthHandler) Logout(c *fiber.Ctx) error {
	return helper.Success(c, fiber.StatusOK, "logout dipanggil", nil)
}

func (fakeAuthHandler) Me(c *fiber.Ctx) error {
	user, ok := helper.CurrentUser(c)
	if !ok {
		return helper.Unauthorized("belum terautentikasi")
	}
	return helper.Success(c, fiber.StatusOK, "me dipanggil", user)
}

func newAuthTestApp(t *testing.T) (*fiber.App, string) {
	t.Helper()
	jwt := helper.NewJWTManager("rahasia-tes-yang-cukup-panjang-32", "lapor-kampus", 15*time.Minute)
	access, err := jwt.GenerateAccess(7, "budi", "mahasiswa")
	if err != nil {
		t.Fatalf("gagal membuat access token: %v", err)
	}
	return newTestAppWith(route.Dependencies{JWT: jwt, Auth: fakeAuthHandler{}}), access
}

func TestAuthTidakAktifTanpaHandler(t *testing.T) {
	app := newTestApp()

	resp, err := app.Test(httptest.NewRequestWithContext(
		context.Background(), http.MethodPost, "/api/v1/auth/register", nil), -1)
	if err != nil {
		t.Fatalf("request gagal: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, ingin %d", resp.StatusCode, http.StatusNotFound)
	}
}

func TestAuthRouteContract(t *testing.T) {
	app, access := newAuthTestApp(t)

	cases := []struct {
		name        string
		method      string
		path        string
		body        string
		token       string
		wantStatus  int
		wantMessage string
	}{
		{"register", http.MethodPost, "/api/v1/auth/register",
			`{"username":"budi","email":"budi@example.com","password":"Rahasia#123"}`,
			"", http.StatusCreated, "register dipanggil"},
		{"login", http.MethodPost, "/api/v1/auth/login",
			`{"username":"budi","password":"Rahasia#123"}`,
			"", http.StatusOK, "login dipanggil"},
		{"refresh", http.MethodPost, "/api/v1/auth/refresh",
			`{"refresh_token":"token-refresh"}`, "", http.StatusOK, "refresh dipanggil"},
		{"logout", http.MethodPost, "/api/v1/auth/logout",
			"", access, http.StatusOK, "logout dipanggil"},
		{"me", http.MethodGet, "/api/v1/auth/me",
			"", access, http.StatusOK, "me dipanggil"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var body io.Reader
			if tc.body != "" {
				body = strings.NewReader(tc.body)
			}
			req := httptest.NewRequestWithContext(
				context.Background(), tc.method, tc.path, body)
			if tc.body != "" {
				req.Header.Set("Content-Type", "application/json")
			}
			if tc.token != "" {
				req.Header.Set("Authorization", "Bearer "+tc.token)
			}

			resp, err := app.Test(req, -1)
			if err != nil {
				t.Fatalf("request gagal: %v", err)
			}
			defer func() { _ = resp.Body.Close() }()

			if resp.StatusCode != tc.wantStatus {
				t.Fatalf("status = %d, ingin %d", resp.StatusCode, tc.wantStatus)
			}

			var result struct {
				Success bool   `json:"success"`
				Message string `json:"message"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
				t.Fatalf("body bukan JSON: %v", err)
			}
			if !result.Success {
				t.Fatal("success harus true")
			}
			if result.Message != tc.wantMessage {
				t.Fatalf("message = %q, ingin %q", result.Message, tc.wantMessage)
			}
		})
	}
}

func TestAuthMeMembawaIdentitas(t *testing.T) {
	app, access := newAuthTestApp(t)

	req := httptest.NewRequestWithContext(
		context.Background(), http.MethodGet, "/api/v1/auth/me", nil)
	req.Header.Set("Authorization", "Bearer "+access)

	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatalf("request gagal: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	var body struct {
		Data model.AuthUser `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("body bukan JSON: %v", err)
	}
	if body.Data.UserID != 7 || body.Data.Username != "budi" || body.Data.Role != "mahasiswa" {
		t.Fatalf("identitas tidak diteruskan middleware: %+v", body.Data)
	}
}

func TestAuthTerlindungiMenolakTanpaToken(t *testing.T) {
	app, _ := newAuthTestApp(t)

	cases := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/auth/me"},
		{http.MethodPost, "/api/v1/auth/logout"},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			resp, err := app.Test(httptest.NewRequestWithContext(
				context.Background(), tc.method, tc.path, nil), -1)
			if err != nil {
				t.Fatalf("request gagal: %v", err)
			}
			defer func() { _ = resp.Body.Close() }()

			if resp.StatusCode != http.StatusUnauthorized {
				t.Fatalf("status = %d, ingin %d", resp.StatusCode, http.StatusUnauthorized)
			}
			if got := resp.Header.Get("WWW-Authenticate"); got == "" {
				t.Fatal("header WWW-Authenticate kosong")
			}

			var body model.ErrorResponse
			if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
				t.Fatalf("body bukan JSON: %v", err)
			}
			if body.Code != helper.CodeUnauthorized {
				t.Fatalf("code = %q, ingin %q", body.Code, helper.CodeUnauthorized)
			}
		})
	}
}

func TestAuthRegisterMenolakNonJSON(t *testing.T) {
	app, _ := newAuthTestApp(t)

	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost,
		"/api/v1/auth/register", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "text/plain")

	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatalf("request gagal: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("status = %d, ingin %d", resp.StatusCode, http.StatusUnsupportedMediaType)
	}
}

func TestAuthLoginDibatasiRateLimiter(t *testing.T) {
	app, _ := newAuthTestApp(t)

	attempt := func() *http.Response {
		req := httptest.NewRequestWithContext(context.Background(), http.MethodPost,
			"/api/v1/auth/login", strings.NewReader(`{"username":"budi","password":"Rahasia#123"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("request gagal: %v", err)
		}
		return resp
	}

	for i := 0; i < 5; i++ {
		resp := attempt()
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("percobaan ke-%d status = %d, ingin %d", i+1, resp.StatusCode, http.StatusOK)
		}
	}

	resp := attempt()
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("status = %d, ingin %d", resp.StatusCode, http.StatusTooManyRequests)
	}
}

// fakeCategoryHandler memenuhi route.CategoryHandler sehingga kontrak route
// kategori dapat diuji tanpa service, repository, atau database.
type fakeCategoryHandler struct{}

func (fakeCategoryHandler) List(c *fiber.Ctx) error {
	return helper.Success(c, fiber.StatusOK, "daftar kategori dipanggil", nil)
}

func (fakeCategoryHandler) Create(c *fiber.Ctx) error {
	return helper.Created(c, "kategori dibuat", nil, "")
}

func (fakeCategoryHandler) Update(c *fiber.Ctx) error {
	return helper.Success(c, fiber.StatusOK, "kategori diubah", nil)
}

func (fakeCategoryHandler) Patch(c *fiber.Ctx) error {
	return helper.Success(c, fiber.StatusOK, "kategori dipatch", nil)
}

func (fakeCategoryHandler) Delete(c *fiber.Ctx) error {
	return helper.NoContent(c)
}

// fakeTicketHandler memenuhi route.TicketHandler.
type fakeTicketHandler struct{}

func (fakeTicketHandler) List(c *fiber.Ctx) error {
	return helper.Success(c, fiber.StatusOK, "daftar tiket dipanggil", nil)
}

func (fakeTicketHandler) Create(c *fiber.Ctx) error {
	return helper.Created(c, "tiket dibuat", nil, "")
}

func (fakeTicketHandler) Detail(c *fiber.Ctx) error {
	return helper.Success(c, fiber.StatusOK, "detail tiket dipanggil", nil)
}

func (fakeTicketHandler) Assign(c *fiber.Ctx) error {
	return helper.Success(c, fiber.StatusOK, "assign tiket dipanggil", nil)
}

func (fakeTicketHandler) UpdateStatus(c *fiber.Ctx) error {
	return helper.Success(c, fiber.StatusOK, "ubah status dipanggil", nil)
}

func newTicketTestApp(t *testing.T) (*fiber.App, *helper.JWTManager) {
	t.Helper()
	jwt := helper.NewJWTManager("rahasia-tes-yang-cukup-panjang-32", "lapor-kampus", 15*time.Minute)
	app := newTestAppWith(route.Dependencies{
		JWT:         jwt,
		Permissions: helper.DefaultPermissionSet(),
		Category:    fakeCategoryHandler{},
		Ticket:      fakeTicketHandler{},
	})
	return app, jwt
}

func accessToken(t *testing.T, jwt *helper.JWTManager, role string) string {
	t.Helper()
	token, err := jwt.GenerateAccess(10, "pengguna."+role, role)
	if err != nil {
		t.Fatalf("gagal membuat access token untuk %s: %v", role, err)
	}
	return token
}

func TestTicketDanCategoryTidakAktifTanpaHandler(t *testing.T) {
	app := newTestApp()

	for _, path := range []string{"/api/v1/tickets", "/api/v1/categories"} {
		t.Run(path, func(t *testing.T) {
			resp, err := app.Test(httptest.NewRequestWithContext(
				context.Background(), http.MethodGet, path, nil), -1)
			if err != nil {
				t.Fatalf("request gagal: %v", err)
			}
			defer func() { _ = resp.Body.Close() }()

			if resp.StatusCode != http.StatusNotFound {
				t.Fatalf("status = %d, ingin %d", resp.StatusCode, http.StatusNotFound)
			}
		})
	}
}

func TestTicketRouteContractPermissions(t *testing.T) {
	app, jwt := newTicketTestApp(t)

	cases := []struct {
		name   string
		role   string
		method string
		path   string
		body   string
		want   int
	}{
		{"mahasiswa daftar tiket", model.RoleMahasiswa,
			http.MethodGet, "/api/v1/tickets", "", http.StatusOK},
		{"mahasiswa buat tiket", model.RoleMahasiswa,
			http.MethodPost, "/api/v1/tickets", `{}`, http.StatusCreated},
		{"mahasiswa detail tiket", model.RoleMahasiswa,
			http.MethodGet, "/api/v1/tickets/1", "", http.StatusOK},
		{"mahasiswa tidak boleh assign", model.RoleMahasiswa,
			http.MethodPost, "/api/v1/tickets/1/assign", `{}`, http.StatusForbidden},
		{"mahasiswa ubah status lewat ticket:close", model.RoleMahasiswa,
			http.MethodPatch, "/api/v1/tickets/1/status", `{}`, http.StatusOK},
		{"agen assign tiket", model.RoleAgen,
			http.MethodPost, "/api/v1/tickets/1/assign", `{}`, http.StatusOK},
		{"agen ubah status", model.RoleAgen,
			http.MethodPatch, "/api/v1/tickets/1/status", `{}`, http.StatusOK},
		{"agen daftar kategori", model.RoleAgen,
			http.MethodGet, "/api/v1/categories", "", http.StatusOK},
		{"agen tidak boleh buat kategori", model.RoleAgen,
			http.MethodPost, "/api/v1/categories", `{}`, http.StatusForbidden},
		{"admin buat kategori", model.RoleAdmin,
			http.MethodPost, "/api/v1/categories", `{"name":"Akademik"}`, http.StatusCreated},
		{"admin hapus kategori", model.RoleAdmin,
			http.MethodDelete, "/api/v1/categories/1", "", http.StatusNoContent},
		{"tanpa token ditolak", "",
			http.MethodGet, "/api/v1/tickets", "", http.StatusUnauthorized},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var body io.Reader
			if tc.body != "" {
				body = strings.NewReader(tc.body)
			}
			req := httptest.NewRequestWithContext(
				context.Background(), tc.method, tc.path, body)
			if tc.body != "" {
				req.Header.Set("Content-Type", "application/json")
			}
			if tc.role != "" {
				req.Header.Set("Authorization", "Bearer "+accessToken(t, jwt, tc.role))
			}

			resp, err := app.Test(req, -1)
			if err != nil {
				t.Fatalf("request gagal: %v", err)
			}
			defer func() { _ = resp.Body.Close() }()

			if resp.StatusCode != tc.want {
				t.Fatalf("status = %d, ingin %d", resp.StatusCode, tc.want)
			}
		})
	}
}

func TestTicketMenolakBodyNonJSON(t *testing.T) {
	app, jwt := newTicketTestApp(t)

	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost,
		"/api/v1/tickets", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set("Authorization", "Bearer "+accessToken(t, jwt, model.RoleMahasiswa))

	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatalf("request gagal: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("status = %d, ingin %d", resp.StatusCode, http.StatusUnsupportedMediaType)
	}
}
