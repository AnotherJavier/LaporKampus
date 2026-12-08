//go:build integration

package integration

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/vyerru/lapor-kampus/config"
	"github.com/vyerru/lapor-kampus/helper"
	"github.com/vyerru/lapor-kampus/middleware"
)

// TestRateLimitDenganRedisNyata memverifikasi fixed-window terhadap Redis
// sungguhan. Uji dilewati kecuali REQUIRE_REDIS=1; CI F13b menyediakan
// service Redis untuk job Integration Test.
func TestRateLimitDenganRedisNyata(t *testing.T) {
	if os.Getenv("REQUIRE_REDIS") == "" {
		t.Skip("butuh Redis: jalankan dengan REQUIRE_REDIS=1")
	}

	client := config.NewRedisClient()
	t.Cleanup(func() { _ = client.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := client.Ping(ctx).Err(); err != nil {
		t.Fatalf("Redis tidak tersedia untuk uji rate limit: %v", err)
	}

	limiter := middleware.NewRateLimiter(
		client, nil,
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		middleware.RateLimitConfig{
			Enabled:            true,
			GlobalUnauthPerMin: 2,
			RedisTimeout:       time.Second,
		},
	)

	app := fiber.New(fiber.Config{
		ErrorHandler: func(c *fiber.Ctx, err error) error {
			var appErr *helper.AppError
			if errors.As(err, &appErr) {
				return c.Status(appErr.Status).JSON(fiber.Map{"code": appErr.Code})
			}
			return fiber.DefaultErrorHandler(c, err)
		},
	})
	app.Use(limiter.Global())
	app.Get("/api/v1/items", func(c *fiber.Ctx) error {
		return c.SendStatus(fiber.StatusOK)
	})

	// IP unik per run agar counter dari run sebelumnya tidak memengaruhi.
	remote := "198.51.100.77:1234"
	for i := 0; i < 2; i++ {
		resp := performRateLimitRequest(t, app, remote)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("request %d = %d, ingin 200", i+1, resp.StatusCode)
		}
	}

	blocked := performRateLimitRequest(t, app, remote)
	if blocked.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("request ketiga = %d, ingin 429", blocked.StatusCode)
	}
	if blocked.Header.Get("Retry-After") == "" {
		t.Fatal("Retry-After wajib ada pada 429")
	}
	if blocked.Header.Get("X-RateLimit-Reset") == "" {
		t.Fatal("X-RateLimit-Reset wajib ada")
	}
}

// rateLimitResponse hanya membawa bagian respons yang diperiksa pengujian.
type rateLimitResponse struct {
	StatusCode int
	Header     http.Header
}

func performRateLimitRequest(t *testing.T, app *fiber.App, remoteAddr string) rateLimitResponse {
	t.Helper()

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/v1/items", nil)
	req.RemoteAddr = remoteAddr
	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatalf("request gagal: %v", err)
	}
	result := rateLimitResponse{StatusCode: resp.StatusCode, Header: resp.Header}
	_ = resp.Body.Close()
	return result
}
