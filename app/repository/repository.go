// Package repository berisi kontrak akses data dan implementasinya.
//
// Gaya modul: kontrak dan implementasi berada di paket yang sama
// (repository.go + <entitas>_repository.go), sehingga service cukup
// bergantung pada interface di sini dan dapat diuji dengan fake.
package repository

import (
	"context"
	"errors"

	"github.com/vyerru/lapor-kampus/app/model"
)

var (
	// ErrNotFound dikembalikan ketika data yang dicari tidak ditemukan di penyimpanan.
	ErrNotFound = errors.New("data tidak ditemukan")
	// ErrDuplicate dikembalikan ketika terjadi pelanggaran keunikan data.
	ErrDuplicate = errors.New("data sudah terdaftar")
)

// UserRepository mendefinisikan kontrak akses data pengguna.
type UserRepository interface {
	Create(ctx context.Context, user model.UserCredential) (model.User, error)
	FindByID(ctx context.Context, id int) (model.UserCredential, error)
	FindByUsername(ctx context.Context, username string) (model.UserCredential, error)
	FindByEmail(ctx context.Context, email string) (model.UserCredential, error)
	UpdateRole(ctx context.Context, id int, role string) (model.User, error)
	SetActive(ctx context.Context, id int, isActive bool) (model.User, error)
	List(ctx context.Context, query model.ListQuery) ([]model.User, int, error)
}

// RefreshTokenRepository mendefinisikan kontrak akses data refresh token.
type RefreshTokenRepository interface {
	Create(ctx context.Context, token model.RefreshToken) error
	FindByHash(ctx context.Context, hash string) (model.RefreshToken, error)
	Revoke(ctx context.Context, id int64) error
	RevokeAllForUser(ctx context.Context, userID int) error
}
