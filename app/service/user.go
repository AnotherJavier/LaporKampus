package service

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/gofiber/fiber/v2"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/app/repository"
	"github.com/vyerru/lapor-kampus/helper"
)

// UserService mengelola pengguna dari sisi admin. Semua metode dijalankan
// hanya setelah middleware menegakkan permission user:manage.
type UserService struct {
	users  repository.UserRepository
	tokens repository.RefreshTokenRepository
}

// NewUserService merakit service admin pengguna.
func NewUserService(
	users repository.UserRepository,
	tokens repository.RefreshTokenRepository,
) *UserService {
	return &UserService{users: users, tokens: tokens}
}

// List mengembalikan pengguna dengan keyset pagination dan filter role.
func (s *UserService) List(c *fiber.Ctx) error {
	query, err := helper.ParseCursorQuery(c)
	if err != nil {
		return err
	}
	if raw := strings.TrimSpace(c.Query("role")); raw != "" {
		if !model.IsValidRole(raw) {
			return helper.Validation(map[string]string{
				"role": "role harus salah satu: mahasiswa, agen, supervisor, admin",
			})
		}
		query.Role = &raw
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	users, hasMore, err := s.users.List(ctx, query)
	if err != nil {
		return helper.Internal(err)
	}

	meta := &model.CursorMeta{Limit: query.Limit, HasMore: hasMore}
	if hasMore && len(users) > 0 {
		last := users[len(users)-1]
		meta.NextCursor = helper.EncodeCursor(last.CreatedAt, last.ID)
	}
	return helper.SuccessCursor(c, "daftar pengguna", users, meta)
}

// Get mengembalikan satu pengguna tanpa hash password.
func (s *UserService) Get(c *fiber.Ctx) error {
	id, ok := helper.ParamID(c)
	if !ok {
		return helper.BadRequest("id pengguna tidak valid")
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	credential, err := s.users.FindByID(ctx, id)
	if err != nil {
		return userError(err)
	}
	return helper.Success(c, fiber.StatusOK, "detail pengguna", userFromCredential(credential))
}

// Create menambah pengguna baru. Password di-hash; is_active default true.
func (s *UserService) Create(c *fiber.Ctx) error {
	var req model.CreateUserRequest
	if err := c.BodyParser(&req); err != nil {
		return helper.BadRequest("body JSON tidak valid")
	}
	req.Username = strings.TrimSpace(req.Username)
	req.Email = strings.TrimSpace(req.Email)
	if fields := helper.ValidateStruct(req); fields != nil {
		return helper.Validation(fields)
	}

	role := req.Role
	if role == "" {
		role = model.RoleMahasiswa
	}
	isActive := true
	if req.IsActive != nil {
		isActive = *req.IsActive
	}

	hash, err := helper.HashPassword(req.Password)
	if err != nil {
		return helper.Internal(err)
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	user, err := s.users.Create(ctx, model.UserCredential{
		Username:     req.Username,
		Email:        req.Email,
		PasswordHash: hash,
		Role:         role,
		IsActive:     isActive,
	})
	if err != nil {
		return userError(err)
	}

	return helper.Created(c, "pengguna berhasil dibuat", user,
		fmt.Sprintf("/api/v1/users/%d", user.ID))
}

// Replace mengganti seluruh field yang dapat diedit (PUT).
func (s *UserService) Replace(c *fiber.Ctx) error {
	id, ok := helper.ParamID(c)
	if !ok {
		return helper.BadRequest("id pengguna tidak valid")
	}

	var req model.ReplaceUserRequest
	if err := c.BodyParser(&req); err != nil {
		return helper.BadRequest("body JSON tidak valid")
	}
	req.Username = strings.TrimSpace(req.Username)
	req.Email = strings.TrimSpace(req.Email)
	if fields := helper.ValidateStruct(req); fields != nil {
		return helper.Validation(fields)
	}

	return s.updateUser(c, id, func(user *model.UserCredential) {
		user.Username = req.Username
		user.Email = req.Email
		user.Role = req.Role
		user.IsActive = req.IsActive
	})
}

// Patch mengubah sebagian field. Patch kosong ditolak 400.
func (s *UserService) Patch(c *fiber.Ctx) error {
	id, ok := helper.ParamID(c)
	if !ok {
		return helper.BadRequest("id pengguna tidak valid")
	}

	var req model.PatchUserRequest
	if err := c.BodyParser(&req); err != nil {
		return helper.BadRequest("body JSON tidak valid")
	}
	if req.Username == nil && req.Email == nil && req.Role == nil && req.IsActive == nil {
		return helper.BadRequest("tidak ada field yang diubah")
	}

	return s.updateUser(c, id, func(user *model.UserCredential) {
		if req.Username != nil {
			user.Username = strings.TrimSpace(*req.Username)
		}
		if req.Email != nil {
			user.Email = strings.TrimSpace(*req.Email)
		}
		if req.Role != nil {
			user.Role = *req.Role
		}
		if req.IsActive != nil {
			user.IsActive = *req.IsActive
		}
	})
}

// AssignRole mengubah peran tanpa menyentuh field lain.
func (s *UserService) AssignRole(c *fiber.Ctx) error {
	id, ok := helper.ParamID(c)
	if !ok {
		return helper.BadRequest("id pengguna tidak valid")
	}

	var req model.AssignRoleRequest
	if err := c.BodyParser(&req); err != nil {
		return helper.BadRequest("body JSON tidak valid")
	}
	if fields := helper.ValidateStruct(req); fields != nil {
		return helper.Validation(fields)
	}

	return s.updateUser(c, id, func(user *model.UserCredential) {
		user.Role = req.Role
	})
}

// SetActive menonaktifkan atau mengaktifkan akun tanpa menghapus baris.
func (s *UserService) SetActive(c *fiber.Ctx) error {
	id, ok := helper.ParamID(c)
	if !ok {
		return helper.BadRequest("id pengguna tidak valid")
	}

	var req model.SetActiveRequest
	if err := c.BodyParser(&req); err != nil {
		return helper.BadRequest("body JSON tidak valid")
	}
	if fields := helper.ValidateStruct(req); fields != nil {
		return helper.Validation(fields)
	}

	return s.updateUser(c, id, func(user *model.UserCredential) {
		user.IsActive = *req.IsActive
	})
}

// updateUser memuat keadaan terkini, menerapkan perubahan, lalu menyimpan
// lewat repository yang mengunci baris admin. Self-modification dan last-admin
// adalah aturan bisnis, bukan sekadar validasi form.
func (s *UserService) updateUser(c *fiber.Ctx, id int, mutate func(*model.UserCredential)) error {
	actor, ok := helper.CurrentUser(c)
	if !ok {
		return helper.Unauthorized("belum terautentikasi")
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	current, err := s.users.FindByID(ctx, id)
	if err != nil {
		return userError(err)
	}

	oldRole, oldActive := current.Role, current.IsActive
	mutate(&current)
	current.Username = strings.TrimSpace(current.Username)
	current.Email = strings.TrimSpace(current.Email)

	if fields := helper.ValidateStruct(model.ReplaceUserRequest{
		Username: current.Username,
		Email:    current.Email,
		Role:     current.Role,
		IsActive: current.IsActive,
	}); fields != nil {
		return helper.Validation(fields)
	}

	roleChanged := current.Role != oldRole
	activeChanged := current.IsActive != oldActive
	if id == actor.UserID && (roleChanged || activeChanged) {
		return helper.NewError(fiber.StatusForbidden, "CANNOT_MODIFY_SELF",
			"admin tidak boleh mengubah peran atau menonaktifkan dirinya sendiri")
	}

	updated, err := s.users.UpdateGuarded(ctx, current)
	if err != nil {
		return userError(err)
	}

	if roleChanged || activeChanged {
		if s.tokens != nil {
			if err := s.tokens.RevokeAllForUser(ctx, id); err != nil {
				return helper.Internal(err)
			}
		}
		if roleChanged {
			slog.Info("user.role_changed",
				slog.Int("actor_id", actor.UserID),
				slog.Int("target_id", id),
				slog.String("old_role", oldRole),
				slog.String("new_role", current.Role),
			)
		}
		if activeChanged {
			event := "user.activated"
			if !current.IsActive {
				event = "user.deactivated"
			}
			slog.Info(event,
				slog.Int("actor_id", actor.UserID),
				slog.Int("target_id", id),
			)
		}
	}

	return helper.Success(c, fiber.StatusOK, "pengguna berhasil diperbarui", updated)
}

func userFromCredential(credential model.UserCredential) model.User {
	return model.User{
		ID:        credential.ID,
		Username:  credential.Username,
		Email:     credential.Email,
		Role:      credential.Role,
		IsActive:  credential.IsActive,
		CreatedAt: credential.CreatedAt,
	}
}

func userError(err error) error {
	switch {
	case errors.Is(err, repository.ErrNotFound):
		return helper.NotFound("pengguna tidak ditemukan")
	case errors.Is(err, repository.ErrDuplicate):
		return helper.Conflict("username atau email sudah digunakan")
	case errors.Is(err, repository.ErrLastAdmin):
		return helper.NewError(fiber.StatusConflict, "LAST_ADMIN_PROTECTED",
			"tidak boleh menonaktifkan atau menurunkan admin aktif terakhir")
	default:
		return helper.Internal(err)
	}
}
