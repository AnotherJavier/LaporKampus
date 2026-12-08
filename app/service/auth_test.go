package service_test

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
	"github.com/vyerru/lapor-kampus/app/repository"
	"github.com/vyerru/lapor-kampus/app/service"
	"github.com/vyerru/lapor-kampus/config"
	"github.com/vyerru/lapor-kampus/helper"
	"github.com/vyerru/lapor-kampus/middleware"
	"github.com/vyerru/lapor-kampus/route"
)

const (
	testJWTSecret   = "rahasia-tes-yang-cukup-panjang-32" //nolint:gosec // hanya dipakai unit test
	testPassword    = "Rahasia#123"
	testAccessTTL   = 15 * time.Minute
	testRefreshTTL  = 7 * 24 * time.Hour
	testRefreshPath = "/refresh"
)

// fakeUserRepo adalah repository in-memory yang memenuhi
// repository.UserRepository.
type fakeUserRepo struct {
	nextID int
	users  map[int]model.UserCredential
}

func newFakeUserRepo() *fakeUserRepo {
	return &fakeUserRepo{nextID: 1, users: map[int]model.UserCredential{}}
}

func (f *fakeUserRepo) Create(_ context.Context, user model.UserCredential) (model.User, error) {
	for _, existing := range f.users {
		if existing.Username == user.Username || existing.Email == user.Email {
			return model.User{}, repository.ErrDuplicate
		}
	}
	user.ID = f.nextID
	f.nextID++
	if user.CreatedAt.IsZero() {
		user.CreatedAt = time.Now().UTC()
	}
	f.users[user.ID] = user
	return toUser(user), nil
}

func (f *fakeUserRepo) FindByID(_ context.Context, id int) (model.UserCredential, error) {
	user, ok := f.users[id]
	if !ok {
		return model.UserCredential{}, repository.ErrNotFound
	}
	return user, nil
}

func (f *fakeUserRepo) FindByUsername(_ context.Context, username string) (model.UserCredential, error) {
	for _, user := range f.users {
		if user.Username == username {
			return user, nil
		}
	}
	return model.UserCredential{}, repository.ErrNotFound
}

func (f *fakeUserRepo) FindByEmail(_ context.Context, email string) (model.UserCredential, error) {
	for _, user := range f.users {
		if user.Email == email {
			return user, nil
		}
	}
	return model.UserCredential{}, repository.ErrNotFound
}

func (f *fakeUserRepo) UpdateRole(_ context.Context, id int, role string) (model.User, error) {
	user, ok := f.users[id]
	if !ok {
		return model.User{}, repository.ErrNotFound
	}
	user.Role = role
	user.TokenVersion++
	f.users[id] = user
	return toUser(user), nil
}

func (f *fakeUserRepo) SetActive(_ context.Context, id int, active bool) (model.User, error) {
	user, ok := f.users[id]
	if !ok {
		return model.User{}, repository.ErrNotFound
	}
	user.IsActive = active
	user.TokenVersion++
	f.users[id] = user
	return toUser(user), nil
}

func (f *fakeUserRepo) UpdateGuarded(_ context.Context, user model.UserCredential) (model.User, error) {
	current, ok := f.users[user.ID]
	if !ok {
		return model.User{}, repository.ErrNotFound
	}
	for id, existing := range f.users {
		if id == user.ID {
			continue
		}
		if existing.Username == user.Username || existing.Email == user.Email {
			return model.User{}, repository.ErrDuplicate
		}
	}
	if current.Role == model.RoleAdmin && current.IsActive &&
		(user.Role != model.RoleAdmin || !user.IsActive) {
		activeAdmins := 0
		for _, other := range f.users {
			if other.Role == model.RoleAdmin && other.IsActive {
				activeAdmins++
			}
		}
		if activeAdmins <= 1 {
			return model.User{}, repository.ErrLastAdmin
		}
	}
	if current.Role != user.Role || current.IsActive != user.IsActive {
		user.TokenVersion = current.TokenVersion + 1
	} else {
		user.TokenVersion = current.TokenVersion
	}
	user.CreatedAt = current.CreatedAt
	f.users[user.ID] = user
	return toUser(user), nil
}

func (f *fakeUserRepo) TokenVersion(_ context.Context, id int) (int, error) {
	user, ok := f.users[id]
	if !ok {
		return 0, repository.ErrNotFound
	}
	return user.TokenVersion, nil
}

func (f *fakeUserRepo) List(_ context.Context, query model.CursorQuery) ([]model.User, bool, error) {
	users := make([]model.User, 0, len(f.users))
	for _, user := range f.users {
		if query.Role != nil && user.Role != *query.Role {
			continue
		}
		if query.IsActive != nil && user.IsActive != *query.IsActive {
			continue
		}
		users = append(users, toUser(user))
	}
	limit := query.Limit
	if limit < 1 {
		limit = 10
	}
	hasMore := len(users) > limit
	if hasMore {
		users = users[:limit]
	}
	return users, hasMore, nil
}

// fakeTokenRepo menyimpan refresh token berdasarkan hash, seperti PostgreSQL.
type fakeTokenRepo struct {
	nextID int64
	byHash map[string]model.RefreshToken
}

func newFakeTokenRepo() *fakeTokenRepo {
	return &fakeTokenRepo{byHash: map[string]model.RefreshToken{}}
}

func (f *fakeTokenRepo) Create(_ context.Context, token model.RefreshToken) error {
	f.nextID++
	token.ID = f.nextID
	if token.CreatedAt.IsZero() {
		token.CreatedAt = time.Now().UTC()
	}
	f.byHash[token.TokenHash] = token
	return nil
}

func (f *fakeTokenRepo) FindByHash(_ context.Context, tokenHash string) (model.RefreshToken, error) {
	token, ok := f.byHash[tokenHash]
	if !ok {
		return model.RefreshToken{}, repository.ErrNotFound
	}
	return token, nil
}

func (f *fakeTokenRepo) Revoke(_ context.Context, id int64) error {
	for hash, token := range f.byHash {
		if token.ID == id {
			now := time.Now().UTC()
			token.RevokedAt = &now
			f.byHash[hash] = token
			return nil
		}
	}
	return repository.ErrNotFound
}

func (f *fakeTokenRepo) RevokeAllForUser(_ context.Context, userID int) error {
	now := time.Now().UTC()
	for hash, token := range f.byHash {
		if token.UserID == userID {
			token.RevokedAt = &now
			f.byHash[hash] = token
		}
	}
	return nil
}

func toUser(user model.UserCredential) model.User {
	return model.User{
		ID:        user.ID,
		Username:  user.Username,
		Email:     user.Email,
		Role:      user.Role,
		IsActive:  user.IsActive,
		CreatedAt: user.CreatedAt,
	}
}

type authFixture struct {
	users  *fakeUserRepo
	tokens *fakeTokenRepo
	jwt    *helper.JWTManager
	app    *fiber.App
}

func newAuthFixture(t *testing.T) *authFixture {
	t.Helper()

	users := newFakeUserRepo()
	tokens := newFakeTokenRepo()
	jwt := helper.NewJWTManager(testJWTSecret, "lapor-kampus", testAccessTTL)
	auth := service.NewAuthService(users, tokens, jwt, testRefreshTTL)

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	app := config.NewApp(logger, route.Dependencies{})
	app.Post("/register", auth.Register)
	app.Post("/login", auth.Login)
	app.Post(testRefreshPath, auth.Refresh)
	app.Post("/logout", middleware.RequireAuth(jwt), auth.Logout)
	app.Get("/me", middleware.RequireAuth(jwt), auth.Me)

	return &authFixture{users: users, tokens: tokens, jwt: jwt, app: app}
}

func (f *authFixture) seed(t *testing.T, username, password, role string, active bool) model.UserCredential {
	t.Helper()

	hash, err := helper.HashPassword(password)
	if err != nil {
		t.Fatalf("gagal membuat hash password: %v", err)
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

func (f *authFixture) request(t *testing.T, method, path, body, token string) *http.Response {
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

func decode[T any](t *testing.T, resp *http.Response) T {
	t.Helper()
	defer func() { _ = resp.Body.Close() }()

	var result T
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("body bukan JSON: %v", err)
	}
	return result
}

type successBody[T any] struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    T      `json:"data"`
}

func (f *authFixture) login(t *testing.T, username, password string) model.TokenPair {
	t.Helper()

	resp := f.request(t, http.MethodPost, "/login",
		`{"username":"`+username+`","password":"`+password+`"}`, "")
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		t.Fatalf("login status = %d, ingin %d", resp.StatusCode, http.StatusOK)
	}
	return decode[successBody[model.TokenPair]](t, resp).Data
}

func TestRegisterBerhasil(t *testing.T) {
	f := newAuthFixture(t)

	resp := f.request(t, http.MethodPost, "/register",
		`{"username":"budi","email":"budi@example.com","password":"Rahasia#123"}`, "")
	if resp.StatusCode != http.StatusCreated {
		_ = resp.Body.Close()
		t.Fatalf("status = %d, ingin %d", resp.StatusCode, http.StatusCreated)
	}

	body := decode[successBody[model.User]](t, resp)
	if !body.Success {
		t.Fatal("success harus true")
	}
	if body.Data.Username != "budi" || body.Data.Role != model.RoleMahasiswa {
		t.Fatalf("data pengguna tidak sesuai: %+v", body.Data)
	}
	if !body.Data.IsActive {
		t.Fatal("akun baru harus aktif")
	}

	stored, err := f.users.FindByUsername(context.Background(), "budi")
	if err != nil {
		t.Fatalf("pengguna tidak tersimpan: %v", err)
	}
	if stored.PasswordHash == "Rahasia#123" {
		t.Fatal("password tersimpan mentah")
	}
	if !helper.VerifyPassword(stored.PasswordHash, "Rahasia#123") {
		t.Fatal("hash password tidak cocok")
	}
}

func TestRegisterDuplikat(t *testing.T) {
	f := newAuthFixture(t)
	body := `{"username":"budi","email":"budi@example.com","password":"Rahasia#123"}`

	first := f.request(t, http.MethodPost, "/register", body, "")
	_ = first.Body.Close()

	second := f.request(t, http.MethodPost, "/register", body, "")
	if second.StatusCode != http.StatusConflict {
		_ = second.Body.Close()
		t.Fatalf("status = %d, ingin %d", second.StatusCode, http.StatusConflict)
	}
	got := decode[model.ErrorResponse](t, second)
	if got.Code != helper.CodeConflict {
		t.Fatalf("code = %q, ingin %q", got.Code, helper.CodeConflict)
	}
}

func TestRegisterValidasi(t *testing.T) {
	f := newAuthFixture(t)

	resp := f.request(t, http.MethodPost, "/register",
		`{"username":"budi","email":"bukan-email","password":"abc"}`, "")
	if resp.StatusCode != http.StatusUnprocessableEntity {
		_ = resp.Body.Close()
		t.Fatalf("status = %d, ingin %d", resp.StatusCode, http.StatusUnprocessableEntity)
	}

	got := decode[model.ErrorResponse](t, resp)
	if got.Code != helper.CodeValidation {
		t.Fatalf("code = %q, ingin %q", got.Code, helper.CodeValidation)
	}
	if _, ok := got.Fields["email"]; !ok {
		t.Fatalf("field email tidak dilaporkan: %v", got.Fields)
	}
	if _, ok := got.Fields["password"]; !ok {
		t.Fatalf("field password tidak dilaporkan: %v", got.Fields)
	}
}

func TestLoginBerhasilMenyimpanHashRefreshToken(t *testing.T) {
	f := newAuthFixture(t)
	user := f.seed(t, "budi", testPassword, model.RoleMahasiswa, true)

	pair := f.login(t, "budi", testPassword)
	if pair.AccessToken == "" || pair.RefreshToken == "" {
		t.Fatal("access dan refresh token harus terisi")
	}
	if pair.TokenType != "Bearer" {
		t.Fatalf("token_type = %q, ingin %q", pair.TokenType, "Bearer")
	}
	if pair.ExpiresIn != int(testAccessTTL.Seconds()) {
		t.Fatalf("expires_in = %d, ingin %d", pair.ExpiresIn, int(testAccessTTL.Seconds()))
	}

	if _, ok := f.tokens.byHash[pair.RefreshToken]; ok {
		t.Fatal("refresh token mentah tidak boleh disimpan")
	}
	stored, ok := f.tokens.byHash[helper.SHA256Hex(pair.RefreshToken)]
	if !ok {
		t.Fatal("refresh token tidak disimpan sebagai hash")
	}
	if stored.UserID != user.ID {
		t.Fatalf("refresh token user = %d, ingin %d", stored.UserID, user.ID)
	}

	authUser, err := f.jwt.Parse(pair.AccessToken)
	if err != nil {
		t.Fatalf("access token tidak valid: %v", err)
	}
	if authUser.UserID != user.ID || authUser.Role != model.RoleMahasiswa {
		t.Fatalf("klaim access token tidak sesuai: %+v", authUser)
	}

	userID, tokenID, err := f.jwt.ParseRefresh(pair.RefreshToken)
	if err != nil {
		t.Fatalf("refresh token tidak valid: %v", err)
	}
	if userID != user.ID || tokenID == "" {
		t.Fatalf("klaim refresh token tidak sesuai: user=%d token=%q", userID, tokenID)
	}
}

func TestLoginDitolak(t *testing.T) {
	cases := []struct {
		name       string
		password   string
		active     bool
		wantStatus int
		wantCode   string
	}{
		{"password salah", "Salah#123", true, http.StatusUnauthorized, helper.CodeUnauthorized},
		{"akun nonaktif", testPassword, false, http.StatusForbidden, helper.CodeForbidden},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newAuthFixture(t)
			f.seed(t, "budi", testPassword, model.RoleMahasiswa, tc.active)

			resp := f.request(t, http.MethodPost, "/login",
				`{"username":"budi","password":"`+tc.password+`"}`, "")
			if resp.StatusCode != tc.wantStatus {
				_ = resp.Body.Close()
				t.Fatalf("status = %d, ingin %d", resp.StatusCode, tc.wantStatus)
			}
			if got := decode[model.ErrorResponse](t, resp); got.Code != tc.wantCode {
				t.Fatalf("code = %q, ingin %q", got.Code, tc.wantCode)
			}
		})
	}
}

func TestLoginUsernameTidakDikenal(t *testing.T) {
	f := newAuthFixture(t)

	resp := f.request(t, http.MethodPost, "/login",
		`{"username":"hantu","password":"Rahasia#123"}`, "")
	if resp.StatusCode != http.StatusUnauthorized {
		_ = resp.Body.Close()
		t.Fatalf("status = %d, ingin %d", resp.StatusCode, http.StatusUnauthorized)
	}
	if got := decode[model.ErrorResponse](t, resp); got.Code != helper.CodeUnauthorized {
		t.Fatalf("code = %q, ingin %q", got.Code, helper.CodeUnauthorized)
	}
}

func TestRefreshMerotasiToken(t *testing.T) {
	f := newAuthFixture(t)
	f.seed(t, "budi", testPassword, model.RoleMahasiswa, true)

	oldPair := f.login(t, "budi", testPassword)

	resp := f.request(t, http.MethodPost, testRefreshPath,
		`{"refresh_token":"`+oldPair.RefreshToken+`"}`, "")
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		t.Fatalf("status = %d, ingin %d", resp.StatusCode, http.StatusOK)
	}
	newPair := decode[successBody[model.TokenPair]](t, resp).Data
	if newPair.RefreshToken == oldPair.RefreshToken {
		t.Fatal("refresh token harus diputar")
	}

	oldStored := f.tokens.byHash[helper.SHA256Hex(oldPair.RefreshToken)]
	if oldStored.RevokedAt == nil {
		t.Fatal("refresh token lama harus dicabut")
	}

	retry := f.request(t, http.MethodPost, testRefreshPath,
		`{"refresh_token":"`+oldPair.RefreshToken+`"}`, "")
	_ = retry.Body.Close()
	if retry.StatusCode != http.StatusUnauthorized {
		t.Fatalf("token lama status = %d, ingin %d", retry.StatusCode, http.StatusUnauthorized)
	}

	next := f.request(t, http.MethodPost, testRefreshPath,
		`{"refresh_token":"`+newPair.RefreshToken+`"}`, "")
	_ = next.Body.Close()
	if next.StatusCode != http.StatusOK {
		t.Fatalf("token baru status = %d, ingin %d", next.StatusCode, http.StatusOK)
	}
}

func TestRefreshTokenTidakValid(t *testing.T) {
	f := newAuthFixture(t)
	user := f.seed(t, "budi", testPassword, model.RoleMahasiswa, true)

	notStored, err := f.jwt.GenerateRefresh(user.ID, "token-tidak-tersimpan", time.Hour)
	if err != nil {
		t.Fatalf("gagal membuat token: %v", err)
	}

	expired, err := f.jwt.GenerateRefresh(user.ID, "token-kedaluwarsa", time.Hour)
	if err != nil {
		t.Fatalf("gagal membuat token: %v", err)
	}
	if err := f.tokens.Create(context.Background(), model.RefreshToken{
		UserID:    user.ID,
		TokenHash: helper.SHA256Hex(expired),
		ExpiresAt: time.Now().Add(-time.Hour),
	}); err != nil {
		t.Fatalf("gagal menyimpan token: %v", err)
	}

	cases := []struct {
		name  string
		token string
	}{
		{"bukan jwt", "bukan-token"},
		{"tidak tersimpan", notStored},
		{"kedaluwarsa", expired},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := f.request(t, http.MethodPost, testRefreshPath,
				`{"refresh_token":"`+tc.token+`"}`, "")
			if resp.StatusCode != http.StatusUnauthorized {
				_ = resp.Body.Close()
				t.Fatalf("status = %d, ingin %d", resp.StatusCode, http.StatusUnauthorized)
			}
			_ = resp.Body.Close()
		})
	}
}

func TestLogoutMencabutSemuaToken(t *testing.T) {
	f := newAuthFixture(t)
	f.seed(t, "budi", testPassword, model.RoleMahasiswa, true)

	first := f.login(t, "budi", testPassword)
	second := f.login(t, "budi", testPassword)

	resp := f.request(t, http.MethodPost, "/logout", "", first.AccessToken)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d, ingin %d", resp.StatusCode, http.StatusNoContent)
	}

	for _, pair := range []model.TokenPair{first, second} {
		refresh := f.request(t, http.MethodPost, testRefreshPath,
			`{"refresh_token":"`+pair.RefreshToken+`"}`, "")
		_ = refresh.Body.Close()
		if refresh.StatusCode != http.StatusUnauthorized {
			t.Fatalf("refresh setelah logout status = %d, ingin %d",
				refresh.StatusCode, http.StatusUnauthorized)
		}
	}
}

func TestLogoutButuhToken(t *testing.T) {
	f := newAuthFixture(t)

	resp := f.request(t, http.MethodPost, "/logout", "", "")
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, ingin %d", resp.StatusCode, http.StatusUnauthorized)
	}
}

func TestMeMengembalikanDataTerkini(t *testing.T) {
	f := newAuthFixture(t)
	user := f.seed(t, "budi", testPassword, model.RoleMahasiswa, true)
	pair := f.login(t, "budi", testPassword)

	resp := f.request(t, http.MethodGet, "/me", "", pair.AccessToken)
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		t.Fatalf("status = %d, ingin %d", resp.StatusCode, http.StatusOK)
	}
	body := decode[successBody[model.User]](t, resp)
	if body.Data.ID != user.ID || body.Data.Username != "budi" {
		t.Fatalf("data pengguna tidak sesuai: %+v", body.Data)
	}

	// Perubahan status setelah token terbit harus langsung terlihat.
	if _, err := f.users.SetActive(context.Background(), user.ID, false); err != nil {
		t.Fatalf("gagal menonaktifkan pengguna: %v", err)
	}
	after := f.request(t, http.MethodGet, "/me", "", pair.AccessToken)
	_ = after.Body.Close()
	if after.StatusCode != http.StatusForbidden {
		t.Fatalf("status pengguna nonaktif = %d, ingin %d", after.StatusCode, http.StatusForbidden)
	}
}
