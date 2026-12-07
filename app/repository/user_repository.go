package repository

import (
	"context"
	"errors"
	"fmt"
	"strconv"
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
		SELECT id, username, email, password, role, is_active, created_at
		FROM users
		WHERE id = $1
	`
	return r.scanCredential(ctx, query, id)
}

func (r *userRepository) FindByUsername(ctx context.Context, username string) (model.UserCredential, error) {
	const query = `
		SELECT id, username, email, password, role, is_active, created_at
		FROM users
		WHERE username = $1
	`
	return r.scanCredential(ctx, query, username)
}

func (r *userRepository) FindByEmail(ctx context.Context, email string) (model.UserCredential, error) {
	const query = `
		SELECT id, username, email, password, role, is_active, created_at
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
		SET role = $1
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
		SET is_active = $1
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

func (r *userRepository) List(ctx context.Context, query model.ListQuery) ([]model.User, int, error) {
	limit := query.Limit
	if limit < 1 {
		limit = 10
	}
	if limit > 100 {
		limit = 100
	}

	page := query.Page
	if page < 1 {
		page = 1
	}
	offset := (page - 1) * limit

	whereSQL, args := buildUserListFilter(query)
	orderSQL := buildUserListOrder(query)

	countQuery := "SELECT COUNT(*) FROM users" + whereSQL
	var total int
	if err := r.pool.QueryRow(ctx, countQuery, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count users: %w", err)
	}

	limitPlaceholder := strconv.Itoa(len(args) + 1)
	offsetPlaceholder := strconv.Itoa(len(args) + 2)
	listQuery := "SELECT id, username, email, role, is_active, created_at FROM users" +
		whereSQL + " " + orderSQL +
		" LIMIT $" + limitPlaceholder + " OFFSET $" + offsetPlaceholder

	listArgs := append(append([]any{}, args...), limit, offset)
	rows, err := r.pool.Query(ctx, listQuery, listArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("list users: %w", err)
	}
	defer rows.Close()

	users := make([]model.User, 0)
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
			return nil, 0, fmt.Errorf("scan user: %w", err)
		}
		users = append(users, u)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate users: %w", err)
	}

	return users, total, nil
}

func buildUserListFilter(query model.ListQuery) (string, []any) {
	search := strings.TrimSpace(query.Search)

	switch {
	case search != "" && query.IsActive != nil:
		return " WHERE (username ILIKE $1 OR email ILIKE $1) AND is_active = $2",
			[]any{"%" + search + "%", *query.IsActive}
	case search != "":
		return " WHERE (username ILIKE $1 OR email ILIKE $1)",
			[]any{"%" + search + "%"}
	case query.IsActive != nil:
		return " WHERE is_active = $1",
			[]any{*query.IsActive}
	default:
		return "", nil
	}
}

func buildUserListOrder(query model.ListQuery) string {
	desc := strings.EqualFold(query.Order, "desc")
	switch query.Sort {
	case "created_at":
		if desc {
			return "ORDER BY created_at DESC"
		}
		return "ORDER BY created_at ASC"
	default:
		if desc {
			return "ORDER BY id DESC"
		}
		return "ORDER BY id ASC"
	}
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
