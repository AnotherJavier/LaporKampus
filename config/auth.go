package config

import (
	"errors"
	"fmt"
	"os"
	"time"
)

const minJWTSecretLen = 32

// JWTConfig memuat parameter JWT sesuai PRD (FR-02): access 15 menit,
// refresh 7 hari, dan issuer lapor-kampus.
type JWTConfig struct {
	Secret     string
	Issuer     string
	AccessTTL  time.Duration
	RefreshTTL time.Duration
}

// LoadJWTConfig membaca konfigurasi JWT dari lingkungan dan memvalidasi
// JWT_SECRET minimal 32 karakter. TTL tidak valid jatuh ke nilai default;
// TTL yang sah tetapi tidak positif (mis. "0s", "-1h") ditolak.
// Pemanggil diharapkan sudah memanggil LoadEnv lebih dulu.
func LoadJWTConfig() (*JWTConfig, error) {
	cfg := &JWTConfig{
		Secret:     os.Getenv("JWT_SECRET"),
		Issuer:     GetEnv("JWT_ISSUER", "lapor-kampus"),
		AccessTTL:  GetEnvDuration("JWT_ACCESS_TTL", 15*time.Minute),
		RefreshTTL: GetEnvDuration("JWT_REFRESH_TTL", 168*time.Hour),
	}

	if len(cfg.Secret) < minJWTSecretLen {
		return nil, fmt.Errorf("JWT_SECRET wajib minimal %d karakter, yang diberikan %d", minJWTSecretLen, len(cfg.Secret))
	}

	if cfg.AccessTTL <= 0 {
		return nil, errors.New("JWT_ACCESS_TTL harus positif")
	}
	if cfg.RefreshTTL <= 0 {
		return nil, errors.New("JWT_REFRESH_TTL harus positif")
	}

	return cfg, nil
}
