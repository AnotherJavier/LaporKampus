package repository

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vyerru/lapor-kampus/app/model"
)

type userRepository struct {
	pool *pgxpool.Pool
}

// NewUserRepository membuat implementasi PostgreSQL untuk UserRepository.
func NewUserRepository(pool *pgxpool.Pool) *userRepository {
	return &userRepository{pool: pool}
}

func (r *userRepository) Create(ctx context.Context, user model.UserCredential) (model.User, error) {
	role := user.Role
	if role == "" {
		role = model.RoleMahasiswa
	}

	const query = `
		INSERT INTO users (username, email, password, role, is_active)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, username, email, role, is_active, created_at
	`

	var created model.User
	err := r.pool.QueryRow(ctx, query,
		user.Username,
		user.Email,
		user.PasswordHash,
		role,
		user.IsActive,
	).Scan(
		&created.ID,
		&created.Username,
		&created.Email,
		&created.Role,
		&created.IsActive,
		&created.CreatedAt,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return model.User{}, ErrDuplicate
		}
		return model.User{}, fmt.Errorf("create user: %w", err)
	}

	return created, nil
}

func (r *userRepository) FindByID(ctx context.Context, id int) (model.UserCredential, error) {
	const query = `
		SELECT id, username, email, password, role, is_active, token_version, created_at
		FROM users
		WHERE id = $1
	`
	return r.scanCredential(ctx, query, id)
}

func (r *userRepository) FindByUsername(ctx context.Context, username string) (model.UserCredential, error) {
	const query = `
		SELECT id, username, email, password, role, is_active, token_version, created_at
		FROM users
		WHERE username = $1
	`
	return r.scanCredential(ctx, query, username)
}

func (r *userRepository) FindByEmail(ctx context.Context, email string) (model.UserCredential, error) {
	const query = `
		SELECT id, username, email, password, role, is_active, token_version, created_at
		FROM users
		WHERE email = $1
	`
	return r.scanCredential(ctx, query, email)
}

func (r *userRepository) scanCredential(ctx context.Context, query string, arg any) (model.UserCredential, error) {
	var cred model.UserCredential
	err := r.pool.QueryRow(ctx, query, arg).Scan(
		&cred.ID,
		&cred.Username,
		&cred.Email,
		&cred.PasswordHash,
		&cred.Role,
		&cred.IsActive,
		&cred.TokenVersion,
		&cred.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return model.UserCredential{}, ErrNotFound
		}
		return model.UserCredential{}, fmt.Errorf("find user: %w", err)
	}
	return cred, nil
}

func (r *userRepository) UpdateRole(ctx context.Context, id int, role string) (model.User, error) {
	const query = `
		UPDATE users
		SET role = $1, token_version = token_version + 1
		WHERE id = $2
		RETURNING id, username, email, role, is_active, created_at
	`

	var updated model.User
	err := r.pool.QueryRow(ctx, query, role, id).Scan(
		&updated.ID,
		&updated.Username,
		&updated.Email,
		&updated.Role,
		&updated.IsActive,
		&updated.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return model.User{}, ErrNotFound
		}
		return model.User{}, fmt.Errorf("update user role: %w", err)
	}

	return updated, nil
}

func (r *userRepository) SetActive(ctx context.Context, id int, isActive bool) (model.User, error) {
	const query = `
		UPDATE users
		SET is_active = $1, token_version = token_version + 1
		WHERE id = $2
		RETURNING id, username, email, role, is_active, created_at
	`

	var updated model.User
	err := r.pool.QueryRow(ctx, query, isActive, id).Scan(
		&updated.ID,
		&updated.Username,
		&updated.Email,
		&updated.Role,
		&updated.IsActive,
		&updated.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return model.User{}, ErrNotFound
		}
		return model.User{}, fmt.Errorf("set user active: %w", err)
	}

	return updated, nil
}

// UpdateGuarded menjalankan update profil dalam satu transaksi. Seluruh baris
// admin aktif dikunci lebih dulu; dengan begitu dua request yang sama-sama
// menurunkan admin terakhir akan berjalan bergiliran, dan yang kedua melihat
// keadaan setelah commit pertama.
func (r *userRepository) UpdateGuarded(ctx context.Context, user model.UserCredential) (model.User, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return model.User{}, fmt.Errorf("mulai transaksi user: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	adminRows, err := tx.Query(ctx,
		`SELECT id FROM users WHERE role = 'admin' AND is_active ORDER BY id FOR UPDATE`)
	if err != nil {
		return model.User{}, fmt.Errorf("kunci admin aktif: %w", err)
	}
	activeAdmins := 0
	for adminRows.Next() {
		activeAdmins++
	}
	if err := adminRows.Err(); err != nil {
		adminRows.Close()
		return model.User{}, fmt.Errorf("hitung admin aktif: %w", err)
	}
	adminRows.Close()

	var currentRole string
	var currentActive bool
	err = tx.QueryRow(ctx,
		`SELECT role, is_active FROM users WHERE id = $1 FOR UPDATE`, user.ID).
		Scan(&currentRole, &currentActive)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return model.User{}, ErrNotFound
		}
		return model.User{}, fmt.Errorf("baca user: %w", err)
	}

	removesActiveAdmin := currentRole == model.RoleAdmin && currentActive &&
		(user.Role != model.RoleAdmin || !user.IsActive)
	if removesActiveAdmin && activeAdmins <= 1 {
		return model.User{}, ErrLastAdmin
	}

	const query = `
		UPDATE users
		SET username = $1,
		    email = $2,
		    role = $3,
		    is_active = $4,
		    token_version = token_version +
		        CASE WHEN role <> $3 OR is_active <> $4 THEN 1 ELSE 0 END
		WHERE id = $5
		RETURNING id, username, email, role, is_active, created_at
	`

	var updated model.User
	err = tx.QueryRow(ctx, query,
		user.Username, user.Email, user.Role, user.IsActive, user.ID,
	).Scan(
		&updated.ID,
		&updated.Username,
		&updated.Email,
		&updated.Role,
		&updated.IsActive,
		&updated.CreatedAt,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return model.User{}, ErrDuplicate
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return model.User{}, ErrNotFound
		}
		return model.User{}, fmt.Errorf("update user: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return model.User{}, fmt.Errorf("commit user: %w", err)
	}
	return updated, nil
}

func (r *userRepository) TokenVersion(ctx context.Context, id int) (int, error) {
	var version int
	err := r.pool.QueryRow(ctx,
		`SELECT token_version FROM users WHERE id = $1`, id).Scan(&version)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, ErrNotFound
		}
		return 0, fmt.Errorf("baca token version: %w", err)
	}
	return version, nil
}

// List memakai keyset (created_at, id) agar urutan stabil saat pengguna baru
// dibuat. Query mengambil limit+1 baris untuk menentukan has_more.
func (r *userRepository) List(ctx context.Context, query model.CursorQuery) ([]model.User, bool, error) {
	limit := query.Limit
	if limit < 1 {
		limit = 10
	}
	if limit > 100 {
		limit = 100
	}

	var conditions []string
	args := make([]any, 0, 5)

	if search := strings.TrimSpace(query.Search); search != "" {
		args = append(args, "%"+search+"%")
		conditions = append(conditions,
			fmt.Sprintf("(username ILIKE $%d OR email ILIKE $%d)", len(args), len(args)))
	}
	if query.IsActive != nil {
		args = append(args, *query.IsActive)
		conditions = append(conditions, fmt.Sprintf("is_active = $%d", len(args)))
	}
	if query.Role != nil {
		args = append(args, *query.Role)
		conditions = append(conditions, fmt.Sprintf("role = $%d", len(args)))
	}
	if query.After != nil {
		args = append(args, query.After.CreatedAt.UTC(), query.After.ID)
		conditions = append(conditions,
			fmt.Sprintf("(created_at, id) > ($%d, $%d)", len(args)-1, len(args)))
	}

	whereSQL := ""
	if len(conditions) > 0 {
		whereSQL = " WHERE " + strings.Join(conditions, " AND ")
	}

	args = append(args, limit+1)
	listQuery := `SELECT id, username, email, role, is_active, created_at FROM users` +
		whereSQL + ` ORDER BY created_at ASC, id ASC ` +
		fmt.Sprintf("LIMIT $%d", len(args))

	rows, err := r.pool.Query(ctx, listQuery, args...)
	if err != nil {
		return nil, false, fmt.Errorf("list users: %w", err)
	}
	defer rows.Close()

	users := make([]model.User, 0, limit+1)
	for rows.Next() {
		var u model.User
		if err := rows.Scan(
			&u.ID,
			&u.Username,
			&u.Email,
			&u.Role,
			&u.IsActive,
			&u.CreatedAt,
		); err != nil {
			return nil, false, fmt.Errorf("scan user: %w", err)
		}
		users = append(users, u)
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("iterate users: %w", err)
	}

	hasMore := len(users) > limit
	if hasMore {
		users = users[:limit]
	}
	return users, hasMore, nil
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
