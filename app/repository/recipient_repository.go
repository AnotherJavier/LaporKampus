package repository

import (
	"context"
	"fmt"
)

// RecipientRepository menghitung penerima notifikasi dari tabel users.
// Dipakai producer saat menyusun payload outbox, bukan relay, agar daftar
// penerima beku sesuai keadaan ketika event terjadi.
type RecipientRepository interface {
	// ActiveByRoles mengembalikan id user aktif dengan peran tertentu.
	ActiveByRoles(ctx context.Context, roles ...string) ([]int, error)
	// ActiveByIDs mengembalikan id dari daftar yang benar-benar ada dan aktif.
	ActiveByIDs(ctx context.Context, ids []int) ([]int, error)
}

type recipientRepository struct {
	db DBTX
}

// NewRecipientRepository membuat implementasi PostgreSQL untuk RecipientRepository.
func NewRecipientRepository(db DBTX) *recipientRepository {
	return &recipientRepository{db: db}
}

func (r *recipientRepository) ActiveByRoles(ctx context.Context, roles ...string) ([]int, error) {
	if len(roles) == 0 {
		return nil, nil
	}

	const query = `SELECT id FROM users WHERE is_active AND role = ANY($1) ORDER BY id`

	rows, err := r.db.Query(ctx, query, roles)
	if err != nil {
		return nil, fmt.Errorf("cari penerima berdasarkan peran: %w", err)
	}
	defer rows.Close()

	return scanIDs(rows)
}

func (r *recipientRepository) ActiveByIDs(ctx context.Context, ids []int) ([]int, error) {
	if len(ids) == 0 {
		return nil, nil
	}

	// pgx mengirim []int32 sebagai int4[], sama dengan tipe kolom users.id,
	// sehingga tidak butuh cast tambahan. users.id adalah int4 (32-bit) di
	// skema, jadi nilai yang masuk selalu di kisaran aman int32.
	values := make([]int32, 0, len(ids))
	for _, id := range ids {
		values = append(values, int32(id)) //nolint:gosec // G115: users.id int4
	}

	const query = `SELECT id FROM users WHERE is_active AND id = ANY($1) ORDER BY id`

	rows, err := r.db.Query(ctx, query, values)
	if err != nil {
		return nil, fmt.Errorf("saring penerima aktif: %w", err)
	}
	defer rows.Close()

	return scanIDs(rows)
}

func scanIDs(rows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
}) ([]int, error) {
	ids := make([]int, 0, 8)
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan penerima: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterasi penerima: %w", err)
	}

	return ids, nil
}
