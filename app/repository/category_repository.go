package repository

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/vyerru/lapor-kampus/app/model"
)

type categoryRepository struct {
	db DBTX
}

// NewCategoryRepository membuat implementasi PostgreSQL untuk CategoryRepository.
func NewCategoryRepository(db DBTX) *categoryRepository {
	return &categoryRepository{db: db}
}

func (r *categoryRepository) Create(ctx context.Context, category model.Category) (model.Category, error) {
	const query = `
		INSERT INTO categories (name, description, sla_hours, is_active)
		VALUES ($1, $2, $3, $4)
		RETURNING id, name, description, sla_hours, is_active, created_at
	`

	var created model.Category
	err := r.db.QueryRow(ctx, query,
		category.Name,
		category.Description,
		category.SLAHours,
		category.IsActive,
	).Scan(
		&created.ID,
		&created.Name,
		&created.Description,
		&created.SLAHours,
		&created.IsActive,
		&created.CreatedAt,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return model.Category{}, ErrDuplicate
		}
		return model.Category{}, fmt.Errorf("create category: %w", err)
	}

	return created, nil
}

func (r *categoryRepository) FindByID(ctx context.Context, id int) (model.Category, error) {
	const query = `
		SELECT id, name, description, sla_hours, is_active, created_at
		FROM categories
		WHERE id = $1
	`

	var cat model.Category
	err := r.db.QueryRow(ctx, query, id).Scan(
		&cat.ID,
		&cat.Name,
		&cat.Description,
		&cat.SLAHours,
		&cat.IsActive,
		&cat.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return model.Category{}, ErrNotFound
		}
		return model.Category{}, fmt.Errorf("find category by id: %w", err)
	}

	return cat, nil
}

func (r *categoryRepository) Update(ctx context.Context, category model.Category) (model.Category, error) {
	const query = `
		UPDATE categories
		SET name = $1, description = $2, sla_hours = $3, is_active = $4
		WHERE id = $5
		RETURNING id, name, description, sla_hours, is_active, created_at
	`

	var updated model.Category
	err := r.db.QueryRow(ctx, query,
		category.Name,
		category.Description,
		category.SLAHours,
		category.IsActive,
		category.ID,
	).Scan(
		&updated.ID,
		&updated.Name,
		&updated.Description,
		&updated.SLAHours,
		&updated.IsActive,
		&updated.CreatedAt,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return model.Category{}, ErrDuplicate
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return model.Category{}, ErrNotFound
		}
		return model.Category{}, fmt.Errorf("update category: %w", err)
	}

	return updated, nil
}

func (r *categoryRepository) SetActive(ctx context.Context, id int, isActive bool) (model.Category, error) {
	const query = `
		UPDATE categories
		SET is_active = $1
		WHERE id = $2
		RETURNING id, name, description, sla_hours, is_active, created_at
	`

	var updated model.Category
	err := r.db.QueryRow(ctx, query, isActive, id).Scan(
		&updated.ID,
		&updated.Name,
		&updated.Description,
		&updated.SLAHours,
		&updated.IsActive,
		&updated.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return model.Category{}, ErrNotFound
		}
		return model.Category{}, fmt.Errorf("set category active: %w", err)
	}

	return updated, nil
}

func (r *categoryRepository) List(ctx context.Context, query model.CursorQuery) ([]model.Category, bool, error) {
	limit := normalizeCursorLimit(query.Limit)

	conditions := make([]string, 0, 3)
	args := make([]any, 0, 4)

	if query.IsActive != nil {
		args = append(args, *query.IsActive)
		conditions = append(conditions, "is_active = $"+strconv.Itoa(len(args)))
	}

	if search := strings.TrimSpace(query.Search); search != "" {
		args = append(args, "%"+escapeLike(search)+"%")
		placeholder := "$" + strconv.Itoa(len(args))
		conditions = append(conditions, "(name ILIKE "+placeholder+" ESCAPE '\\' OR description ILIKE "+placeholder+" ESCAPE '\\')")
	}

	if query.After != nil {
		args = append(args, query.After.CreatedAt, query.After.ID)
		pCreated := "$" + strconv.Itoa(len(args)-1)
		pID := "$" + strconv.Itoa(len(args))
		conditions = append(conditions, "(created_at, id) < ("+pCreated+", "+pID+")")
	}

	var sb strings.Builder
	sb.WriteString("SELECT id, name, description, sla_hours, is_active, created_at FROM categories")
	if len(conditions) > 0 {
		sb.WriteString(" WHERE ")
		sb.WriteString(strings.Join(conditions, " AND "))
	}
	args = append(args, limit+1)
	sb.WriteString(" ORDER BY created_at DESC, id DESC LIMIT $")
	sb.WriteString(strconv.Itoa(len(args)))

	rows, err := r.db.Query(ctx, sb.String(), args...)
	if err != nil {
		return nil, false, fmt.Errorf("list categories: %w", err)
	}
	defer rows.Close()

	categories := make([]model.Category, 0, limit)
	for rows.Next() {
		var cat model.Category
		if err := rows.Scan(
			&cat.ID,
			&cat.Name,
			&cat.Description,
			&cat.SLAHours,
			&cat.IsActive,
			&cat.CreatedAt,
		); err != nil {
			return nil, false, fmt.Errorf("scan category: %w", err)
		}
		categories = append(categories, cat)
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("iterate categories: %w", err)
	}

	hasMore := len(categories) > limit
	if hasMore {
		categories = categories[:limit]
	}

	return categories, hasMore, nil
}

func normalizeCursorLimit(limit int) int {
	if limit < 1 {
		return 20
	}
	if limit > 100 {
		return 100
	}
	return limit
}

func escapeLike(input string) string {
	replacer := strings.NewReplacer(
		`\`, `\\`,
		`%`, `\%`,
		`_`, `\_`,
	)
	return replacer.Replace(input)
}
