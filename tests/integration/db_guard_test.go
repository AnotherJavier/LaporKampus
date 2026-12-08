//go:build integration

package integration

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const envAllowNonTestDBTruncate = "ALLOW_NON_TEST_DB_TRUNCATE"

func isSafeTestDatabaseName(dbName, allowOverride string) bool {
	trimmed := strings.TrimSpace(dbName)
	if trimmed == "" {
		return false
	}
	if strings.HasSuffix(trimmed, "_test") {
		return true
	}
	return strings.TrimSpace(allowOverride) == "1"
}

// guardIntegrationDB memastikan koneksi PostgreSQL mengarah ke database
// berakhiran `_test` sebelum migrasi maupun TRUNCATE dijalankan, sehingga
// `make test-integration` tidak dapat menghapus data pada database dev.
func guardIntegrationDB(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var dbName string
	if err := pool.QueryRow(ctx, `SELECT current_database()`).Scan(&dbName); err != nil {
		t.Fatalf("gagal memeriksa nama database aktif: %v", err)
	}

	if !isSafeTestDatabaseName(dbName, os.Getenv(envAllowNonTestDBTruncate)) {
		t.Fatalf(
			"DITOLAK: integration test menolak TRUNCATE pada database %q (nama database harus berakhiran _test, mis. lapor_kampus_test; atau set %s=1 untuk override eksplisit)",
			dbName,
			envAllowNonTestDBTruncate,
		)
	}
}

// guardedTruncate memvalidasi nama database aktif sebelum mengeksekusi TRUNCATE.
func guardedTruncate(t *testing.T, pool *pgxpool.Pool, query string) {
	t.Helper()
	guardIntegrationDB(t, pool)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if _, err := pool.Exec(ctx, query); err != nil {
		t.Fatalf("gagal membersihkan tabel uji: %v", err)
	}
}

func TestIntegrationDBGuard_RejectsNonTestDatabase(t *testing.T) {
	if isSafeTestDatabaseName("lapor_kampus", "") {
		t.Fatal("database dev 'lapor_kampus' harus ditolak tanpa override")
	}
	if isSafeTestDatabaseName("", "") {
		t.Fatal("nama database kosong harus ditolak")
	}
	if !isSafeTestDatabaseName("lapor_kampus_test", "") {
		t.Fatal("database berakhiran '_test' harus diizinkan")
	}
	if !isSafeTestDatabaseName("lapor_kampus", "1") {
		t.Fatal("override eksplisit '1' harus mengizinkan database non-_test")
	}
}
