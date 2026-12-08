//go:build integration

package integration

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/app/repository"
	"github.com/vyerru/lapor-kampus/config"
	"github.com/vyerru/lapor-kampus/database"
	"github.com/vyerru/lapor-kampus/helper"
)

func setupTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	_ = godotenv.Load(filepath.Join("..", "..", ".env"))
	config.LoadEnv()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	pool, err := database.NewPool(ctx)
	if err != nil {
		t.Fatalf("gagal terhubung ke PostgreSQL untuk integration test: %v", err)
	}
	t.Cleanup(pool.Close)

	migrationPaths, err := filepath.Glob(filepath.Join("..", "..", "migrations", "*.up.sql"))
	if err != nil {
		t.Fatalf("gagal membaca daftar migrasi: %v", err)
	}
	if len(migrationPaths) == 0 {
		t.Fatal("tidak ada berkas migrasi up yang ditemukan")
	}
	for _, migrationPath := range migrationPaths {
		ddl, err := os.ReadFile(migrationPath)
		if err != nil {
			t.Fatalf("gagal membaca migrasi %s: %v", migrationPath, err)
		}
		if _, err := pool.Exec(ctx, string(ddl)); err != nil {
			t.Fatalf("gagal menerapkan migrasi %s: %v", migrationPath, err)
		}
	}

	resetAuthTables(t, pool)
	t.Cleanup(func() {
		resetAuthTables(t, pool)
	})

	return pool
}

func resetAuthTables(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if _, err := pool.Exec(ctx, "TRUNCATE TABLE refresh_tokens, users RESTART IDENTITY CASCADE"); err != nil {
		t.Fatalf("gagal membersihkan tabel uji: %v", err)
	}
}

func TestUserRepository_CRUDAndErrors(t *testing.T) {
	pool := setupTestPool(t)
	repo := repository.NewUserRepository(pool)
	ctx := context.Background()

	created, err := repo.Create(ctx, model.UserCredential{
		Username:     "budi.santoso",
		Email:        "budi@kampus.ac.id",
		PasswordHash: "$2a$12$hashedpasswordcontoh",
		Role:         model.RoleMahasiswa,
		IsActive:     true,
	})
	if err != nil {
		t.Fatalf("Create gagal: %v", err)
	}
	if created.ID < 1 {
		t.Fatalf("ID tidak valid: %d", created.ID)
	}
	if created.Username != "budi.santoso" || created.Email != "budi@kampus.ac.id" || !created.IsActive {
		t.Fatalf("data user tidak sesuai: %+v", created)
	}

	// Duplikasi username -> ErrDuplicate
	_, err = repo.Create(ctx, model.UserCredential{
		Username:     "budi.santoso",
		Email:        "lain@kampus.ac.id",
		PasswordHash: "hash",
		Role:         model.RoleMahasiswa,
		IsActive:     true,
	})
	if !errors.Is(err, repository.ErrDuplicate) {
		t.Fatalf("duplikat username error = %v, ingin ErrDuplicate", err)
	}

	// Duplikasi email -> ErrDuplicate
	_, err = repo.Create(ctx, model.UserCredential{
		Username:     "user.lain",
		Email:        "budi@kampus.ac.id",
		PasswordHash: "hash",
		Role:         model.RoleMahasiswa,
		IsActive:     true,
	})
	if !errors.Is(err, repository.ErrDuplicate) {
		t.Fatalf("duplikat email error = %v, ingin ErrDuplicate", err)
	}

	// FindByID, FindByUsername, FindByEmail
	byID, err := repo.FindByID(ctx, created.ID)
	if err != nil {
		t.Fatalf("FindByID gagal: %v", err)
	}
	if byID.PasswordHash != "$2a$12$hashedpasswordcontoh" {
		t.Fatalf("PasswordHash = %q, tidak sesuai", byID.PasswordHash)
	}

	byUsername, err := repo.FindByUsername(ctx, "budi.santoso")
	if err != nil || byUsername.ID != created.ID {
		t.Fatalf("FindByUsername = (%+v, %v), ingin ID %d", byUsername, err, created.ID)
	}

	byEmail, err := repo.FindByEmail(ctx, "budi@kampus.ac.id")
	if err != nil || byEmail.ID != created.ID {
		t.Fatalf("FindByEmail = (%+v, %v), ingin ID %d", byEmail, err, created.ID)
	}

	// Data tidak ditemukan -> ErrNotFound
	if _, err := repo.FindByID(ctx, 99999); !errors.Is(err, repository.ErrNotFound) {
		t.Fatalf("FindByID missing error = %v, ingin ErrNotFound", err)
	}
	if _, err := repo.FindByUsername(ctx, "tidak.ada"); !errors.Is(err, repository.ErrNotFound) {
		t.Fatalf("FindByUsername missing error = %v, ingin ErrNotFound", err)
	}
	if _, err := repo.FindByEmail(ctx, "tidak@ada.id"); !errors.Is(err, repository.ErrNotFound) {
		t.Fatalf("FindByEmail missing error = %v, ingin ErrNotFound", err)
	}

	// UpdateRole
	promoted, err := repo.UpdateRole(ctx, created.ID, model.RoleAgen)
	if err != nil {
		t.Fatalf("UpdateRole gagal: %v", err)
	}
	if promoted.Role != model.RoleAgen {
		t.Fatalf("Role = %q, ingin %q", promoted.Role, model.RoleAgen)
	}
	if _, err := repo.UpdateRole(ctx, 99999, model.RoleAdmin); !errors.Is(err, repository.ErrNotFound) {
		t.Fatalf("UpdateRole missing error = %v, ingin ErrNotFound", err)
	}

	// SetActive
	deactivated, err := repo.SetActive(ctx, created.ID, false)
	if err != nil {
		t.Fatalf("SetActive gagal: %v", err)
	}
	if deactivated.IsActive {
		t.Fatal("IsActive seharusnya false")
	}
	if _, err := repo.SetActive(ctx, 99999, true); !errors.Is(err, repository.ErrNotFound) {
		t.Fatalf("SetActive missing error = %v, ingin ErrNotFound", err)
	}
}

func TestUserRepository_List(t *testing.T) {
	pool := setupTestPool(t)
	repo := repository.NewUserRepository(pool)
	ctx := context.Background()

	seedUsers := []model.UserCredential{
		{Username: "andi.mahasiswa", Email: "andi@kampus.ac.id", PasswordHash: "h1", Role: model.RoleMahasiswa, IsActive: true},
		{Username: "citra.agen", Email: "citra@kampus.ac.id", PasswordHash: "h2", Role: model.RoleAgen, IsActive: true},
		{Username: "dedi.nonaktif", Email: "dedi@kampus.ac.id", PasswordHash: "h3", Role: model.RoleMahasiswa, IsActive: false},
	}
	for _, u := range seedUsers {
		if _, err := repo.Create(ctx, u); err != nil {
			t.Fatalf("seed Create(%s) gagal: %v", u.Username, err)
		}
	}

	// Pagination keyset ASC: dua baris pertama, masih ada sisa.
	items, hasMore, err := repo.List(ctx, model.CursorQuery{Limit: 2})
	if err != nil {
		t.Fatalf("List gagal: %v", err)
	}
	if !hasMore || len(items) != 2 {
		t.Fatalf("List = (len=%d, hasMore=%v), ingin (len=2, hasMore=true)", len(items), hasMore)
	}
	if items[0].Username != "andi.mahasiswa" || items[1].Username != "citra.agen" {
		t.Fatalf("urutan pertama = %q, %q, ingin andi lalu citra", items[0].Username, items[1].Username)
	}

	// Halaman kedua lewat cursor tidak mengulang baris pertama.
	cursor := helper.EncodeCursor(items[1].CreatedAt, items[1].ID)
	after, hasMoreAfter, err := repo.List(ctx, model.CursorQuery{
		Limit: 2,
		After: &model.Cursor{CreatedAt: items[1].CreatedAt, ID: items[1].ID},
	})
	if err != nil {
		t.Fatalf("List cursor gagal: %v", err)
	}
	if hasMoreAfter || len(after) != 1 || after[0].Username != "dedi.nonaktif" {
		t.Fatalf("List cursor = (%+v, hasMore=%v), ingin hanya dedi.nonaktif", after, hasMoreAfter)
	}
	if cursor == "" {
		t.Fatal("cursor yang dikodekan tidak boleh kosong")
	}

	// Filter IsActive, Role, dan Search.
	activeOnly := true
	roleAgen := model.RoleAgen
	filtered, filteredHasMore, err := repo.List(ctx, model.CursorQuery{
		Limit:    10,
		Search:   "citra",
		IsActive: &activeOnly,
		Role:     &roleAgen,
	})
	if err != nil {
		t.Fatalf("List filter gagal: %v", err)
	}
	if filteredHasMore || len(filtered) != 1 || filtered[0].Username != "citra.agen" {
		t.Fatalf("List filter = (%+v, hasMore=%v), ingin hanya citra.agen", filtered, filteredHasMore)
	}
}

func TestRefreshTokenRepository(t *testing.T) {
	pool := setupTestPool(t)
	userRepo := repository.NewUserRepository(pool)
	tokenRepo := repository.NewRefreshTokenRepository(pool)
	ctx := context.Background()

	user, err := userRepo.Create(ctx, model.UserCredential{
		Username:     "token.user",
		Email:        "token@kampus.ac.id",
		PasswordHash: "hash",
		Role:         model.RoleMahasiswa,
		IsActive:     true,
	})
	if err != nil {
		t.Fatalf("Create user gagal: %v", err)
	}

	expiresAt := time.Now().Add(24 * time.Hour).UTC().Truncate(time.Microsecond)
	err = tokenRepo.Create(ctx, model.RefreshToken{
		UserID:    user.ID,
		TokenHash: "hash-token-pertama",
		ExpiresAt: expiresAt,
	})
	if err != nil {
		t.Fatalf("Create refresh token gagal: %v", err)
	}

	// Duplikasi token_hash -> ErrDuplicate
	err = tokenRepo.Create(ctx, model.RefreshToken{
		UserID:    user.ID,
		TokenHash: "hash-token-pertama",
		ExpiresAt: expiresAt,
	})
	if !errors.Is(err, repository.ErrDuplicate) {
		t.Fatalf("duplikat token_hash error = %v, ingin ErrDuplicate", err)
	}

	// FindByHash
	found, err := tokenRepo.FindByHash(ctx, "hash-token-pertama")
	if err != nil {
		t.Fatalf("FindByHash gagal: %v", err)
	}
	if found.UserID != user.ID || found.RevokedAt != nil {
		t.Fatalf("RefreshToken tidak sesuai: %+v", found)
	}

	if _, err := tokenRepo.FindByHash(ctx, "hash-tidak-ada"); !errors.Is(err, repository.ErrNotFound) {
		t.Fatalf("FindByHash missing error = %v, ingin ErrNotFound", err)
	}

	// Revoke satuan
	if err := tokenRepo.Revoke(ctx, found.ID); err != nil {
		t.Fatalf("Revoke gagal: %v", err)
	}
	revoked, err := tokenRepo.FindByHash(ctx, "hash-token-pertama")
	if err != nil || revoked.RevokedAt == nil {
		t.Fatalf("token seharusnya memiliki RevokedAt: (%+v, %v)", revoked, err)
	}
	if err := tokenRepo.Revoke(ctx, 999999); !errors.Is(err, repository.ErrNotFound) {
		t.Fatalf("Revoke missing error = %v, ingin ErrNotFound", err)
	}

	// RevokeAllForUser
	for _, h := range []string{"hash-token-kedua", "hash-token-ketiga"} {
		if err := tokenRepo.Create(ctx, model.RefreshToken{
			UserID:    user.ID,
			TokenHash: h,
			ExpiresAt: expiresAt,
		}); err != nil {
			t.Fatalf("Create(%s) gagal: %v", h, err)
		}
	}

	if err := tokenRepo.RevokeAllForUser(ctx, user.ID); err != nil {
		t.Fatalf("RevokeAllForUser gagal: %v", err)
	}

	for _, h := range []string{"hash-token-kedua", "hash-token-ketiga"} {
		rt, err := tokenRepo.FindByHash(ctx, h)
		if err != nil || rt.RevokedAt == nil {
			t.Fatalf("token %s seharusnya ikut ter-revoke: (%+v, %v)", h, rt, err)
		}
	}
}
