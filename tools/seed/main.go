// Command seed membuat akun admin awal dari variabel lingkungan
// SEED_ADMIN_USERNAME, SEED_ADMIN_EMAIL, dan SEED_ADMIN_PASSWORD.
//
// Contoh:
//
//	go run ./tools/seed
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/app/repository"
	"github.com/vyerru/lapor-kampus/config"
	"github.com/vyerru/lapor-kampus/database"
	"github.com/vyerru/lapor-kampus/helper"
)

func main() {
	config.LoadEnv()

	username := strings.TrimSpace(config.GetEnv("SEED_ADMIN_USERNAME", ""))
	email := strings.TrimSpace(config.GetEnv("SEED_ADMIN_EMAIL", ""))
	password := config.GetEnv("SEED_ADMIN_PASSWORD", "")

	if username == "" || email == "" || password == "" {
		fmt.Fprintln(os.Stderr, "SEED_ADMIN_USERNAME, SEED_ADMIN_EMAIL, dan SEED_ADMIN_PASSWORD wajib diisi")
		os.Exit(1)
	}

	req := model.CreateUserRequest{
		Username: username,
		Email:    email,
		Password: password,
		Role:     model.RoleAdmin,
	}
	if fields := helper.ValidateStruct(req); fields != nil {
		fmt.Fprintf(os.Stderr, "data admin tidak valid: %v\n", fields)
		os.Exit(1)
	}

	hashed, err := helper.HashPassword(password)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gagal mengenkripsi password: %v\n", err)
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	pool, err := database.NewPool(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gagal terhubung ke database: %v\n", err)
		os.Exit(1)
	}
	defer pool.Close()

	repo := repository.NewUserRepository(pool)
	created, err := repo.Create(ctx, model.UserCredential{
		Username:     username,
		Email:        email,
		PasswordHash: hashed,
		Role:         model.RoleAdmin,
		IsActive:     true,
	})
	if err != nil {
		if errors.Is(err, repository.ErrDuplicate) {
			fmt.Printf("admin awal (%s / %s) sudah terdaftar, melewati seed\n", username, email)
			return
		}
		fmt.Fprintf(os.Stderr, "gagal menyimpan admin awal: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("berhasil membuat admin awal: id=%d username=%s email=%s role=%s\n",
		created.ID, created.Username, created.Email, created.Role)
}
