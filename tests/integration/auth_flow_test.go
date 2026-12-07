//go:build integration

package integration

import (
	"bytes"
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
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/app/repository"
	"github.com/vyerru/lapor-kampus/app/service"
	"github.com/vyerru/lapor-kampus/config"
	"github.com/vyerru/lapor-kampus/helper"
	"github.com/vyerru/lapor-kampus/route"
)

type apiSuccess[T any] struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    T      `json:"data"`
}

func newAuthApp(t *testing.T, pool *pgxpool.Pool) *fiber.App {
	t.Helper()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	jwtManager := helper.NewJWTManager(strings.Repeat("a", 32), "lapor-kampus-test", 15*time.Minute)
	userRepo := repository.NewUserRepository(pool)
	tokenRepo := repository.NewRefreshTokenRepository(pool)
	authSvc := service.NewAuthService(userRepo, tokenRepo, jwtManager, 168*time.Hour)
	return config.NewApp(logger, route.Dependencies{
		Pool:        pool,
		JWT:         jwtManager,
		Auth:        authSvc,
		Permissions: helper.DefaultPermissionSet(),
		AppName:     "LaporKampus",
		Env:         "test",
		Version:     config.Version,
	})
}

func doAuthRequest(t *testing.T, app *fiber.App, method, path, body, bearerToken string) *http.Response {
	t.Helper()

	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequestWithContext(context.Background(), method, path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+bearerToken)
	}

	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatalf("request %s %s gagal: %v", method, path, err)
	}
	return resp
}

func decodeJSONBody[T any](t *testing.T, resp *http.Response) T {
	t.Helper()
	defer func() { _ = resp.Body.Close() }()

	var out T
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("gagal decode body JSON: %v", err)
	}
	return out
}

func mustRegisterUser(t *testing.T, app *fiber.App, username, email, password string) model.User {
	t.Helper()

	payload := `{"username":"` + username + `","email":"` + email + `","password":"` + password + `"}`
	resp := doAuthRequest(t, app, http.MethodPost, "/api/v1/auth/register", payload, "")
	if resp.StatusCode != http.StatusCreated {
		_ = resp.Body.Close()
		t.Fatalf("register status = %d, ingin %d", resp.StatusCode, http.StatusCreated)
	}
	return decodeJSONBody[apiSuccess[model.User]](t, resp).Data
}

func mustLoginUser(t *testing.T, app *fiber.App, username, password string) model.TokenPair {
	t.Helper()

	payload := `{"username":"` + username + `","password":"` + password + `"}`
	resp := doAuthRequest(t, app, http.MethodPost, "/api/v1/auth/login", payload, "")
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		t.Fatalf("login status = %d, ingin %d", resp.StatusCode, http.StatusOK)
	}
	return decodeJSONBody[apiSuccess[model.TokenPair]](t, resp).Data
}

// Kasus a: register sukses -> 201, role mahasiswa, response tidak memuat password/hash.
func TestAuthFlow_RegisterSuccess(t *testing.T) {
	pool := setupTestPool(t)
	app := newAuthApp(t, pool)

	resp := doAuthRequest(t, app, http.MethodPost, "/api/v1/auth/register",
		`{"username":"budi.santoso","email":"budi@kampus.ac.id","password":"Rahasia123"}`, "")
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d, ingin %d", resp.StatusCode, http.StatusCreated)
	}

	rawBody, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("gagal membaca body response: %v", err)
	}

	bodyStr := string(rawBody)
	for _, forbidden := range []string{"password", "password_hash", "Rahasia123", "$2a$", "$2b$"} {
		if strings.Contains(bodyStr, forbidden) {
			t.Fatalf("response register membocorkan %q: %s", forbidden, bodyStr)
		}
	}

	var envelope apiSuccess[model.User]
	if err := json.NewDecoder(bytes.NewReader(rawBody)).Decode(&envelope); err != nil {
		t.Fatalf("gagal decode JSON: %v", err)
	}
	if !envelope.Success {
		t.Fatal("success harus true")
	}
	if envelope.Data.ID < 1 {
		t.Fatalf("ID tidak valid: %d", envelope.Data.ID)
	}
	if envelope.Data.Username != "budi.santoso" || envelope.Data.Email != "budi@kampus.ac.id" {
		t.Fatalf("data user tidak sesuai: %+v", envelope.Data)
	}
	if envelope.Data.Role != model.RoleMahasiswa {
		t.Fatalf("role = %q, ingin %q", envelope.Data.Role, model.RoleMahasiswa)
	}
	if !envelope.Data.IsActive {
		t.Fatal("akun baru harus aktif")
	}
}

// Kasus b: register username duplikat -> 409; email duplikat dengan username lain -> 409.
func TestAuthFlow_RegisterDuplicate(t *testing.T) {
	pool := setupTestPool(t)
	app := newAuthApp(t, pool)

	mustRegisterUser(t, app, "budi.santoso", "budi@kampus.ac.id", "Rahasia123")

	// Username duplikat, email berbeda -> 409
	respDupUser := doAuthRequest(t, app, http.MethodPost, "/api/v1/auth/register",
		`{"username":"budi.santoso","email":"lain@kampus.ac.id","password":"Rahasia123"}`, "")
	if respDupUser.StatusCode != http.StatusConflict {
		_ = respDupUser.Body.Close()
		t.Fatalf("duplikat username status = %d, ingin %d", respDupUser.StatusCode, http.StatusConflict)
	}
	errDupUser := decodeJSONBody[model.ErrorResponse](t, respDupUser)
	if errDupUser.Code != helper.CodeConflict {
		t.Fatalf("duplikat username code = %q, ingin %q", errDupUser.Code, helper.CodeConflict)
	}

	// Email duplikat, username berbeda -> 409
	respDupEmail := doAuthRequest(t, app, http.MethodPost, "/api/v1/auth/register",
		`{"username":"user.lain","email":"budi@kampus.ac.id","password":"Rahasia123"}`, "")
	if respDupEmail.StatusCode != http.StatusConflict {
		_ = respDupEmail.Body.Close()
		t.Fatalf("duplikat email status = %d, ingin %d", respDupEmail.StatusCode, http.StatusConflict)
	}
	errDupEmail := decodeJSONBody[model.ErrorResponse](t, respDupEmail)
	if errDupEmail.Code != helper.CodeConflict {
		t.Fatalf("duplikat email code = %q, ingin %q", errDupEmail.Code, helper.CodeConflict)
	}
}

// Kasus c: register password lemah / email invalid -> 422 dengan field error.
func TestAuthFlow_RegisterValidation(t *testing.T) {
	pool := setupTestPool(t)
	app := newAuthApp(t, pool)

	resp := doAuthRequest(t, app, http.MethodPost, "/api/v1/auth/register",
		`{"username":"budi.santoso","email":"bukan-email-valid","password":"abc"}`, "")
	if resp.StatusCode != http.StatusUnprocessableEntity {
		_ = resp.Body.Close()
		t.Fatalf("status = %d, ingin %d", resp.StatusCode, http.StatusUnprocessableEntity)
	}

	errResp := decodeJSONBody[model.ErrorResponse](t, resp)
	if errResp.Code != helper.CodeValidation {
		t.Fatalf("code = %q, ingin %q", errResp.Code, helper.CodeValidation)
	}
	if errResp.Fields["email"] == "" {
		t.Fatalf("field error email tidak ditemukan: %+v", errResp.Fields)
	}
	if errResp.Fields["password"] == "" {
		t.Fatalf("field error password tidak ditemukan: %+v", errResp.Fields)
	}
}

// Kasus d & e: login benar -> 200 (token non-kosong, expires_in > 0);
// login password salah & username tidak ada -> 401 dengan pesan identik.
func TestAuthFlow_LoginSuccessAndInvalidCredentials(t *testing.T) {
	pool := setupTestPool(t)
	app := newAuthApp(t, pool)

	mustRegisterUser(t, app, "budi.santoso", "budi@kampus.ac.id", "Rahasia123")

	// Kasus d: login benar
	pair := mustLoginUser(t, app, "budi.santoso", "Rahasia123")
	if pair.AccessToken == "" || pair.RefreshToken == "" {
		t.Fatal("access_token dan refresh_token tidak boleh kosong")
	}
	if pair.TokenType != "Bearer" {
		t.Fatalf("token_type = %q, ingin Bearer", pair.TokenType)
	}
	if pair.ExpiresIn <= 0 {
		t.Fatalf("expires_in = %d, harus > 0", pair.ExpiresIn)
	}

	// Kasus e: password salah vs username tidak ada -> 401 dengan pesan sama persis
	respWrongPass := doAuthRequest(t, app, http.MethodPost, "/api/v1/auth/login",
		`{"username":"budi.santoso","password":"PasswordSalah1"}`, "")
	if respWrongPass.StatusCode != http.StatusUnauthorized {
		_ = respWrongPass.Body.Close()
		t.Fatalf("password salah status = %d, ingin %d", respWrongPass.StatusCode, http.StatusUnauthorized)
	}
	errWrongPass := decodeJSONBody[model.ErrorResponse](t, respWrongPass)

	respUnknownUser := doAuthRequest(t, app, http.MethodPost, "/api/v1/auth/login",
		`{"username":"akun.tidak.ada","password":"Rahasia123"}`, "")
	if respUnknownUser.StatusCode != http.StatusUnauthorized {
		_ = respUnknownUser.Body.Close()
		t.Fatalf("username tidak ada status = %d, ingin %d", respUnknownUser.StatusCode, http.StatusUnauthorized)
	}
	errUnknownUser := decodeJSONBody[model.ErrorResponse](t, respUnknownUser)

	if errWrongPass.Message == "" || errWrongPass.Message != errUnknownUser.Message {
		t.Fatalf("pesan error login tidak identik: password_salah=%q vs user_tidak_ada=%q",
			errWrongPass.Message, errUnknownUser.Message)
	}
}

// Kasus f: /me dengan token -> 200; tanpa token -> 401; token rusak -> 401.
func TestAuthFlow_Me(t *testing.T) {
	pool := setupTestPool(t)
	app := newAuthApp(t, pool)

	registered := mustRegisterUser(t, app, "budi.santoso", "budi@kampus.ac.id", "Rahasia123")
	pair := mustLoginUser(t, app, "budi.santoso", "Rahasia123")

	// Dengan token valid -> 200 data user benar
	respValid := doAuthRequest(t, app, http.MethodGet, "/api/v1/auth/me", "", pair.AccessToken)
	if respValid.StatusCode != http.StatusOK {
		_ = respValid.Body.Close()
		t.Fatalf("/me dengan token status = %d, ingin %d", respValid.StatusCode, http.StatusOK)
	}
	meBody := decodeJSONBody[apiSuccess[model.User]](t, respValid)
	if meBody.Data.ID != registered.ID || meBody.Data.Username != "budi.santoso" ||
		meBody.Data.Email != "budi@kampus.ac.id" || meBody.Data.Role != model.RoleMahasiswa {
		t.Fatalf("data /me tidak sesuai: %+v", meBody.Data)
	}

	// Tanpa token -> 401
	respNoToken := doAuthRequest(t, app, http.MethodGet, "/api/v1/auth/me", "", "")
	_ = respNoToken.Body.Close()
	if respNoToken.StatusCode != http.StatusUnauthorized {
		t.Fatalf("/me tanpa token status = %d, ingin %d", respNoToken.StatusCode, http.StatusUnauthorized)
	}

	// Token rusak -> 401
	respBadToken := doAuthRequest(t, app, http.MethodGet, "/api/v1/auth/me", "", "token.rusak.tidakvalid")
	_ = respBadToken.Body.Close()
	if respBadToken.StatusCode != http.StatusUnauthorized {
		t.Fatalf("/me token rusak status = %d, ingin %d", respBadToken.StatusCode, http.StatusUnauthorized)
	}
}

// Kasus g: akun di-SetActive(false) lalu login dan /me ditolak oleh AuthService (403 Forbidden).
func TestAuthFlow_DeactivatedAccount(t *testing.T) {
	pool := setupTestPool(t)
	app := newAuthApp(t, pool)
	userRepo := repository.NewUserRepository(pool)

	registered := mustRegisterUser(t, app, "budi.santoso", "budi@kampus.ac.id", "Rahasia123")
	pair := mustLoginUser(t, app, "budi.santoso", "Rahasia123")

	if _, err := userRepo.SetActive(context.Background(), registered.ID, false); err != nil {
		t.Fatalf("SetActive(false) gagal: %v", err)
	}

	// Login setelah dinonaktifkan -> 403 Forbidden sesuai AuthService.Login
	respLogin := doAuthRequest(t, app, http.MethodPost, "/api/v1/auth/login",
		`{"username":"budi.santoso","password":"Rahasia123"}`, "")
	if respLogin.StatusCode != http.StatusForbidden {
		_ = respLogin.Body.Close()
		t.Fatalf("login akun nonaktif status = %d, ingin %d", respLogin.StatusCode, http.StatusForbidden)
	}
	errLogin := decodeJSONBody[model.ErrorResponse](t, respLogin)
	if errLogin.Code != helper.CodeForbidden {
		t.Fatalf("login akun nonaktif code = %q, ingin %q", errLogin.Code, helper.CodeForbidden)
	}

	// /me dengan token yang terbit sebelum dinonaktifkan -> 403 Forbidden sesuai AuthService.Me
	respMe := doAuthRequest(t, app, http.MethodGet, "/api/v1/auth/me", "", pair.AccessToken)
	if respMe.StatusCode != http.StatusForbidden {
		_ = respMe.Body.Close()
		t.Fatalf("/me akun nonaktif status = %d, ingin %d", respMe.StatusCode, http.StatusForbidden)
	}
	errMe := decodeJSONBody[model.ErrorResponse](t, respMe)
	if errMe.Code != helper.CodeForbidden {
		t.Fatalf("/me akun nonaktif code = %q, ingin %q", errMe.Code, helper.CodeForbidden)
	}
}

// Kasus h: refresh -> 200 pair baru; refresh token lama dipakai lagi -> 401.
func TestAuthFlow_RefreshRotation(t *testing.T) {
	pool := setupTestPool(t)
	app := newAuthApp(t, pool)

	mustRegisterUser(t, app, "budi.santoso", "budi@kampus.ac.id", "Rahasia123")
	oldPair := mustLoginUser(t, app, "budi.santoso", "Rahasia123")

	// Tukar refresh token lama -> 200 pasangan token baru
	respRefresh := doAuthRequest(t, app, http.MethodPost, "/api/v1/auth/refresh",
		`{"refresh_token":"`+oldPair.RefreshToken+`"}`, "")
	if respRefresh.StatusCode != http.StatusOK {
		_ = respRefresh.Body.Close()
		t.Fatalf("refresh status = %d, ingin %d", respRefresh.StatusCode, http.StatusOK)
	}
	newPair := decodeJSONBody[apiSuccess[model.TokenPair]](t, respRefresh).Data
	if newPair.AccessToken == "" || newPair.RefreshToken == "" {
		t.Fatal("pair baru dari refresh harus terisi")
	}
	if newPair.RefreshToken == oldPair.RefreshToken {
		t.Fatal("refresh token baru harus berbeda dari yang lama")
	}
	if newPair.ExpiresIn <= 0 {
		t.Fatalf("expires_in baru = %d, harus > 0", newPair.ExpiresIn)
	}

	// Refresh token lama dipakai ulang -> 401
	respReplay := doAuthRequest(t, app, http.MethodPost, "/api/v1/auth/refresh",
		`{"refresh_token":"`+oldPair.RefreshToken+`"}`, "")
	_ = respReplay.Body.Close()
	if respReplay.StatusCode != http.StatusUnauthorized {
		t.Fatalf("replay refresh token lama status = %d, ingin %d", respReplay.StatusCode, http.StatusUnauthorized)
	}
}

// Kasus i: logout -> 204; refresh setelah logout -> 401.
func TestAuthFlow_Logout(t *testing.T) {
	pool := setupTestPool(t)
	app := newAuthApp(t, pool)

	mustRegisterUser(t, app, "budi.santoso", "budi@kampus.ac.id", "Rahasia123")
	pair := mustLoginUser(t, app, "budi.santoso", "Rahasia123")

	respLogout := doAuthRequest(t, app, http.MethodPost, "/api/v1/auth/logout", "", pair.AccessToken)
	_ = respLogout.Body.Close()
	if respLogout.StatusCode != http.StatusNoContent {
		t.Fatalf("logout status = %d, ingin %d", respLogout.StatusCode, http.StatusNoContent)
	}

	respRefresh := doAuthRequest(t, app, http.MethodPost, "/api/v1/auth/refresh",
		`{"refresh_token":"`+pair.RefreshToken+`"}`, "")
	_ = respRefresh.Body.Close()
	if respRefresh.StatusCode != http.StatusUnauthorized {
		t.Fatalf("refresh setelah logout status = %d, ingin %d", respRefresh.StatusCode, http.StatusUnauthorized)
	}
}

// Kasus j: rate limit 5 login gagal lalu percobaan ke-6 -> 429 dengan Retry-After.
func TestAuthFlow_LoginRateLimit(t *testing.T) {
	pool := setupTestPool(t)
	app := newAuthApp(t, pool)

	for attempt := 1; attempt <= 5; attempt++ {
		resp := doAuthRequest(t, app, http.MethodPost, "/api/v1/auth/login",
			`{"username":"user.tidak.ada","password":"PasswordSalah1"}`, "")
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("percobaan gagal ke-%d status = %d, ingin %d", attempt, resp.StatusCode, http.StatusUnauthorized)
		}
	}

	respLimited := doAuthRequest(t, app, http.MethodPost, "/api/v1/auth/login",
		`{"username":"user.tidak.ada","password":"PasswordSalah1"}`, "")
	_ = respLimited.Body.Close()
	if respLimited.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("percobaan ke-6 status = %d, ingin %d", respLimited.StatusCode, http.StatusTooManyRequests)
	}
	if retryAfter := respLimited.Header.Get("Retry-After"); retryAfter == "" {
		t.Fatal("header Retry-After wajib diisi saat 429 Too Many Requests")
	}
}
