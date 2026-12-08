package service

import (
	"context"
	"errors"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/app/repository"
	"github.com/vyerru/lapor-kampus/helper"
)

const refreshTokenIDBytes = 16

// AuthService menangani registrasi, login, rotasi refresh token, logout, dan
// profil pengguna. Seperti service lain, method-nya sekaligus handler Fiber.
type AuthService struct {
	users      repository.UserRepository
	tokens     repository.RefreshTokenRepository
	jwt        *helper.JWTManager
	refreshTTL time.Duration
	now        func() time.Time
}

func NewAuthService(
	users repository.UserRepository,
	tokens repository.RefreshTokenRepository,
	jwt *helper.JWTManager,
	refreshTTL time.Duration,
) *AuthService {
	return &AuthService{
		users:      users,
		tokens:     tokens,
		jwt:        jwt,
		refreshTTL: refreshTTL,
		now:        time.Now,
	}
}

// Register membuat akun mahasiswa baru. Peran tidak diambil dari body agar
// pendaftaran publik tidak bisa menaikkan hak akses.
func (s *AuthService) Register(c *fiber.Ctx) error {
	var req model.RegisterRequest
	if err := c.BodyParser(&req); err != nil {
		return helper.BadRequest("body JSON tidak valid")
	}
	if fields := helper.ValidateStruct(req); fields != nil {
		return helper.Validation(fields)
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
		Role:         model.RoleMahasiswa,
		IsActive:     true,
	})
	if err != nil {
		if errors.Is(err, repository.ErrDuplicate) {
			return helper.Conflict("username atau email sudah terdaftar")
		}
		return helper.Internal(err)
	}

	return helper.Success(c, fiber.StatusCreated, "registrasi berhasil", user)
}

// Login memverifikasi kredensial lalu menerbitkan access dan refresh token.
func (s *AuthService) Login(c *fiber.Ctx) error {
	var req model.LoginRequest
	if err := c.BodyParser(&req); err != nil {
		return helper.BadRequest("body JSON tidak valid")
	}
	if fields := helper.ValidateStruct(req); fields != nil {
		return helper.Validation(fields)
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	credential, err := s.users.FindByUsername(ctx, req.Username)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			// Samakan waktu respons agar keberadaan akun tidak bisa ditebak.
			helper.VerifyDummyPassword(req.Password)
			return helper.Unauthorized("username atau password salah")
		}
		return helper.Internal(err)
	}

	if !helper.VerifyPassword(credential.PasswordHash, req.Password) {
		return helper.Unauthorized("username atau password salah")
	}
	if !credential.IsActive {
		return helper.Forbidden("akun tidak aktif")
	}

	pair, err := s.issueTokens(ctx, credential)
	if err != nil {
		return helper.Internal(err)
	}
	return helper.Success(c, fiber.StatusOK, "login berhasil", pair)
}

// Refresh memutar refresh token: token lama dicabut, pasangan baru diterbitkan.
func (s *AuthService) Refresh(c *fiber.Ctx) error {
	var req model.RefreshRequest
	if err := c.BodyParser(&req); err != nil {
		return helper.BadRequest("body JSON tidak valid")
	}
	if fields := helper.ValidateStruct(req); fields != nil {
		return helper.Validation(fields)
	}

	userID, _, err := s.jwt.ParseRefresh(req.RefreshToken)
	if err != nil {
		return helper.Unauthorized("refresh token tidak valid")
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	stored, err := s.tokens.FindByHash(ctx, helper.SHA256Hex(req.RefreshToken))
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return helper.Unauthorized("refresh token tidak valid")
		}
		return helper.Internal(err)
	}
	if stored.UserID != userID || stored.RevokedAt != nil || !s.now().Before(stored.ExpiresAt) {
		return helper.Unauthorized("refresh token tidak valid")
	}

	credential, err := s.users.FindByID(ctx, userID)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return helper.Unauthorized("refresh token tidak valid")
		}
		return helper.Internal(err)
	}
	if !credential.IsActive {
		return helper.Forbidden("akun tidak aktif")
	}

	if err := s.tokens.Revoke(ctx, stored.ID); err != nil {
		return helper.Internal(err)
	}

	pair, err := s.issueTokens(ctx, credential)
	if err != nil {
		return helper.Internal(err)
	}
	return helper.Success(c, fiber.StatusOK, "token diperbarui", pair)
}

// Logout mencabut seluruh refresh token milik pengguna yang sedang login.
func (s *AuthService) Logout(c *fiber.Ctx) error {
	user, ok := helper.CurrentUser(c)
	if !ok {
		return helper.Unauthorized("belum terautentikasi")
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	if err := s.tokens.RevokeAllForUser(ctx, user.UserID); err != nil {
		return helper.Internal(err)
	}
	return helper.NoContent(c)
}

// Me mengembalikan data pengguna terkini, bukan klaim token yang mungkin usang.
func (s *AuthService) Me(c *fiber.Ctx) error {
	user, ok := helper.CurrentUser(c)
	if !ok {
		return helper.Unauthorized("belum terautentikasi")
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	credential, err := s.users.FindByID(ctx, user.UserID)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return helper.Unauthorized("sesi tidak valid")
		}
		return helper.Internal(err)
	}
	if !credential.IsActive {
		return helper.Forbidden("akun tidak aktif")
	}

	return helper.Success(c, fiber.StatusOK, "profil pengguna", model.User{
		ID:        credential.ID,
		Username:  credential.Username,
		Email:     credential.Email,
		Role:      credential.Role,
		IsActive:  credential.IsActive,
		CreatedAt: credential.CreatedAt,
	})
}

func (s *AuthService) issueTokens(ctx context.Context, credential model.UserCredential) (model.TokenPair, error) {
	accessToken, err := s.jwt.GenerateAccess(credential.ID, credential.Username, credential.Role,
		credential.TokenVersion)
	if err != nil {
		return model.TokenPair{}, err
	}

	tokenID, err := helper.RandomToken(refreshTokenIDBytes)
	if err != nil {
		return model.TokenPair{}, err
	}
	refreshToken, err := s.jwt.GenerateRefresh(credential.ID, tokenID, s.refreshTTL)
	if err != nil {
		return model.TokenPair{}, err
	}

	if err := s.tokens.Create(ctx, model.RefreshToken{
		UserID:    credential.ID,
		TokenHash: helper.SHA256Hex(refreshToken),
		ExpiresAt: s.now().Add(s.refreshTTL),
	}); err != nil {
		return model.TokenPair{}, err
	}

	return model.TokenPair{
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		TokenType:    "Bearer",
		ExpiresIn:    int(s.jwt.AccessTTL().Seconds()),
	}, nil
}
