package service

import (
	"errors"
	"fmt"

	"github.com/gofiber/fiber/v2"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/app/repository"
	"github.com/vyerru/lapor-kampus/helper"
)

// CategoryService mengelola kategori laporan beserta kebijakan SLA-nya.
// Kategori tidak pernah dihapus keras: Delete hanya menonaktifkan agar tiket
// lama tetap memiliki kategori.
type CategoryService struct {
	categories repository.CategoryRepository
}

// NewCategoryService merakit service kategori.
func NewCategoryService(categories repository.CategoryRepository) *CategoryService {
	return &CategoryService{categories: categories}
}

// List mengembalikan kategori dengan paginasi kursor.
func (s *CategoryService) List(c *fiber.Ctx) error {
	query, err := helper.ParseCursorQuery(c)
	if err != nil {
		return err
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	categories, hasMore, err := s.categories.List(ctx, query)
	if err != nil {
		return helper.Internal(err)
	}

	meta := &model.CursorMeta{Limit: query.Limit, HasMore: hasMore}
	if hasMore && len(categories) > 0 {
		last := categories[len(categories)-1]
		meta.NextCursor = helper.EncodeCursor(last.CreatedAt, last.ID)
	}
	return helper.SuccessCursor(c, "daftar kategori", categories, meta)
}

// Create menambah kategori baru yang langsung aktif.
func (s *CategoryService) Create(c *fiber.Ctx) error {
	var req model.CreateCategoryRequest
	if err := c.BodyParser(&req); err != nil {
		return helper.BadRequest("body JSON tidak valid")
	}
	if fields := helper.ValidateStruct(req); fields != nil {
		return helper.Validation(fields)
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	category, err := s.categories.Create(ctx, model.Category{
		Name:        req.Name,
		Description: req.Description,
		SLAHours:    req.SLAHours,
		IsActive:    true,
	})
	if err != nil {
		if errors.Is(err, repository.ErrDuplicate) {
			return helper.Conflict("nama kategori sudah digunakan")
		}
		return helper.Internal(err)
	}

	return helper.Created(c, "kategori berhasil dibuat", category,
		fmt.Sprintf("/api/v1/categories/%d", category.ID))
}

// Update mengganti seluruh field kategori (PUT).
func (s *CategoryService) Update(c *fiber.Ctx) error {
	categoryID, ok := helper.ParamID(c)
	if !ok {
		return helper.NotFound("kategori tidak ditemukan")
	}

	var req model.ReplaceCategoryRequest
	if err := c.BodyParser(&req); err != nil {
		return helper.BadRequest("body JSON tidak valid")
	}
	if fields := helper.ValidateStruct(req); fields != nil {
		return helper.Validation(fields)
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	updated, err := s.categories.Update(ctx, model.Category{
		ID:          categoryID,
		Name:        req.Name,
		Description: req.Description,
		SLAHours:    req.SLAHours,
		IsActive:    req.IsActive,
	})
	if err != nil {
		return categoryWriteError(err)
	}

	return helper.Success(c, fiber.StatusOK, "kategori berhasil diperbarui", updated)
}

// Patch mengubah sebagian field kategori; field yang tidak dikirim dipertahankan.
func (s *CategoryService) Patch(c *fiber.Ctx) error {
	categoryID, ok := helper.ParamID(c)
	if !ok {
		return helper.NotFound("kategori tidak ditemukan")
	}

	var req model.PatchCategoryRequest
	if err := c.BodyParser(&req); err != nil {
		return helper.BadRequest("body JSON tidak valid")
	}
	if fields := helper.ValidateStruct(req); fields != nil {
		return helper.Validation(fields)
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	existing, err := s.categories.FindByID(ctx, categoryID)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return helper.NotFound("kategori tidak ditemukan")
		}
		return helper.Internal(err)
	}

	if req.Name != nil {
		existing.Name = *req.Name
	}
	if req.Description != nil {
		existing.Description = *req.Description
	}
	if req.SLAHours != nil {
		existing.SLAHours = *req.SLAHours
	}
	if req.IsActive != nil {
		existing.IsActive = *req.IsActive
	}

	updated, err := s.categories.Update(ctx, existing)
	if err != nil {
		return categoryWriteError(err)
	}

	return helper.Success(c, fiber.StatusOK, "kategori berhasil diperbarui", updated)
}

// Delete menonaktifkan kategori tanpa menghapus barisnya.
func (s *CategoryService) Delete(c *fiber.Ctx) error {
	categoryID, ok := helper.ParamID(c)
	if !ok {
		return helper.NotFound("kategori tidak ditemukan")
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	if _, err := s.categories.SetActive(ctx, categoryID, false); err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return helper.NotFound("kategori tidak ditemukan")
		}
		return helper.Internal(err)
	}

	return helper.NoContent(c)
}

func categoryWriteError(err error) error {
	switch {
	case errors.Is(err, repository.ErrNotFound):
		return helper.NotFound("kategori tidak ditemukan")
	case errors.Is(err, repository.ErrDuplicate):
		return helper.Conflict("nama kategori sudah digunakan")
	default:
		return helper.Internal(err)
	}
}
