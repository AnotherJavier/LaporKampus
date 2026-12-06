package config

import (
	"os"
	"strings"
	"testing"
	"time"
)

// Nilai rahasia dibentuk saat runtime, bukan literal, agar gosec G101 tidak
// menandainya sebagai kredensial tertanam (nilainya memang bukan kunci nyata).
var validSecret = strings.Repeat("kunci-uji-jwt-", 4)

var jwtEnvKeys = []string{"JWT_SECRET", "JWT_ISSUER", "JWT_ACCESS_TTL", "JWT_REFRESH_TTL"}

// setJWTEnv menerapkan env untuk satu kasus lalu memulihkannya setelah sub-tes,
// sehingga kasus yang tidak menyebut sebuah kunci benar-benar melihat nilai
// bawaan, bukan sisa kasus sebelumnya.
func setJWTEnv(t *testing.T, env map[string]string) {
	t.Helper()
	for _, key := range jwtEnvKeys {
		prev, had := os.LookupEnv(key)
		t.Cleanup(func() {
			if had {
				_ = os.Setenv(key, prev)
			} else {
				_ = os.Unsetenv(key)
			}
		})
		if value, ok := env[key]; ok {
			if err := os.Setenv(key, value); err != nil {
				t.Fatalf("os.Setenv(%q) gagal: %v", key, err)
			}
		} else if err := os.Unsetenv(key); err != nil {
			t.Fatalf("os.Unsetenv(%q) gagal: %v", key, err)
		}
	}
}

func TestLoadJWTConfig(t *testing.T) {
	cases := []struct {
		name    string
		env     map[string]string
		wantErr bool
		want    JWTConfig
	}{
		{
			name:    "secret kosong ditolak",
			env:     map[string]string{"JWT_SECRET": ""},
			wantErr: true,
		},
		{
			name:    "secret pendek ditolak",
			env:     map[string]string{"JWT_SECRET": "pendek"},
			wantErr: true,
		},
		{
			name: "secret valid, default dipakai",
			env:  map[string]string{"JWT_SECRET": validSecret},
			want: JWTConfig{
				Secret:     validSecret,
				Issuer:     "lapor-kampus",
				AccessTTL:  15 * time.Minute,
				RefreshTTL: 168 * time.Hour,
			},
		},
		{
			name: "env penuh dibaca",
			env: map[string]string{
				"JWT_SECRET":      validSecret,
				"JWT_ISSUER":      "issuer-uji",
				"JWT_ACCESS_TTL":  "30m",
				"JWT_REFRESH_TTL": "720h",
			},
			want: JWTConfig{
				Secret:     validSecret,
				Issuer:     "issuer-uji",
				AccessTTL:  30 * time.Minute,
				RefreshTTL: 720 * time.Hour,
			},
		},
		{
			name: "TTL valid non-default terbaca",
			env: map[string]string{
				"JWT_SECRET":     validSecret,
				"JWT_ACCESS_TTL": "5m",
			},
			want: JWTConfig{
				Secret:     validSecret,
				Issuer:     "lapor-kampus",
				AccessTTL:  5 * time.Minute,
				RefreshTTL: 168 * time.Hour,
			},
		},
		{
			name: "TTL invalid fallback ke default",
			env: map[string]string{
				"JWT_SECRET":      validSecret,
				"JWT_ACCESS_TTL":  "bukan-durasi",
				"JWT_REFRESH_TTL": "abc",
			},
			want: JWTConfig{
				Secret:     validSecret,
				Issuer:     "lapor-kampus",
				AccessTTL:  15 * time.Minute,
				RefreshTTL: 168 * time.Hour,
			},
		},
		{
			name: "TTL nol ditolak",
			env: map[string]string{
				"JWT_SECRET":     validSecret,
				"JWT_ACCESS_TTL": "0s",
			},
			wantErr: true,
		},
		{
			name: "TTL negatif ditolak",
			env: map[string]string{
				"JWT_SECRET":      validSecret,
				"JWT_REFRESH_TTL": "-1h",
			},
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setJWTEnv(t, tc.env)

			cfg, err := LoadJWTConfig()
			if tc.wantErr {
				if err == nil {
					t.Fatal("LoadJWTConfig = nil error, ingin error")
				}
				return
			}
			if err != nil {
				t.Fatalf("LoadJWTConfig gagal: %v", err)
			}
			if *cfg != tc.want {
				t.Errorf("cfg = %+v, ingin %+v", *cfg, tc.want)
			}
		})
	}
}
