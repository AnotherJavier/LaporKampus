package middleware

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/helper"
)

func newRateLimitTestApp() *fiber.App {
	return fiber.New(fiber.Config{
		ErrorHandler: func(c *fiber.Ctx, err error) error {
			var appErr *helper.AppError
			if errors.As(err, &appErr) {
				return c.Status(appErr.Status).JSON(fiber.Map{
					"success": false,
					"code":    appErr.Code,
				})
			}
			return fiber.DefaultErrorHandler(c, err)
		},
	})
}

func newRateLimitTestLimiter(t *testing.T, cfg RateLimitConfig) *RateLimiter {
	t.Helper()

	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	return NewRateLimiter(
		client, nil,
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		cfg,
	)
}

// rateLimitResponse hanya membawa bagian respons yang diperiksa pengujian.
// Body ditutup di helper agar tidak ada kebocoran.
type rateLimitResponse struct {
	StatusCode int
	Header     http.Header
	Code       string
}

func doRateLimitRequest(
	t *testing.T,
	app *fiber.App,
	method, path, remoteAddr string,
	headers map[string]string,
) rateLimitResponse {
	t.Helper()

	req := httptest.NewRequestWithContext(context.Background(), method, path, nil)
	if remoteAddr != "" {
		req.RemoteAddr = remoteAddr
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}

	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatalf("request gagal: %v", err)
	}
	result := rateLimitResponse{StatusCode: resp.StatusCode, Header: resp.Header}
	var payload struct {
		Code string `json:"code"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&payload)
	result.Code = payload.Code
	_ = resp.Body.Close()
	return result
}

func TestGlobalRateLimitMembatasiUnauthPerIP(t *testing.T) {
	limiter := newRateLimitTestLimiter(t, RateLimitConfig{
		Enabled:            true,
		GlobalUnauthPerMin: 2,
	})

	app := newRateLimitTestApp()
	app.Use(limiter.Global())
	app.Get("/api/v1/items", func(c *fiber.Ctx) error {
		return c.SendStatus(fiber.StatusOK)
	})

	first := doRateLimitRequest(t, app, http.MethodGet, "/api/v1/items", "203.0.113.10:1234", nil)
	if first.StatusCode != http.StatusOK {
		t.Fatalf("request pertama = %d, ingin 200", first.StatusCode)
	}
	if got := first.Header.Get("X-RateLimit-Limit"); got != "2" {
		t.Fatalf("X-RateLimit-Limit = %q, ingin 2", got)
	}
	if got := first.Header.Get("X-RateLimit-Remaining"); got != "1" {
		t.Fatalf("X-RateLimit-Remaining = %q, ingin 1", got)
	}

	second := doRateLimitRequest(t, app, http.MethodGet, "/api/v1/items", "203.0.113.10:1234", nil)
	if second.StatusCode != http.StatusOK {
		t.Fatalf("request kedua = %d, ingin 200", second.StatusCode)
	}

	third := doRateLimitRequest(t, app, http.MethodGet, "/api/v1/items", "203.0.113.10:1234", nil)
	if third.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("request ketiga = %d, ingin 429", third.StatusCode)
	}
	if got := third.Header.Get("X-RateLimit-Remaining"); got != "0" {
		t.Fatalf("X-RateLimit-Remaining = %q, ingin 0", got)
	}
	if third.Header.Get("Retry-After") == "" {
		t.Fatal("Retry-After wajib ada pada 429")
	}
	if third.Header.Get("X-RateLimit-Reset") == "" {
		t.Fatal("X-RateLimit-Reset wajib ada")
	}
	if third.Code != helper.CodeRateLimited {
		t.Fatalf("code = %q, ingin %q", third.Code, helper.CodeRateLimited)
	}
}

func TestGlobalRateLimitMemisahkanUserDariJWT(t *testing.T) {
	jwt := helper.NewJWTManager("rahasia-tes-yang-cukup-panjang-32", "lapor-kampus", time.Hour)
	limiter := NewRateLimiter(
		newTestRedisClient(t), jwt,
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		RateLimitConfig{
			Enabled:            true,
			GlobalAuthPerMin:   1,
			GlobalUnauthPerMin: 100,
		},
	)

	app := newRateLimitTestApp()
	app.Use(limiter.Global())
	app.Get("/api/v1/items", func(c *fiber.Ctx) error {
		return c.SendStatus(fiber.StatusOK)
	})

	user7, err := jwt.GenerateAccess(7, "user7", model.RoleMahasiswa)
	if err != nil {
		t.Fatalf("GenerateAccess user7: %v", err)
	}
	user8, err := jwt.GenerateAccess(8, "user8", model.RoleMahasiswa)
	if err != nil {
		t.Fatalf("GenerateAccess user8: %v", err)
	}

	first := doRateLimitRequest(t, app, http.MethodGet, "/api/v1/items", "203.0.113.20:1234",
		map[string]string{"Authorization": "Bearer " + user7})
	if first.StatusCode != http.StatusOK {
		t.Fatalf("user 7 request pertama = %d, ingin 200", first.StatusCode)
	}

	second := doRateLimitRequest(t, app, http.MethodGet, "/api/v1/items", "203.0.113.20:1234",
		map[string]string{"Authorization": "Bearer " + user7})
	if second.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("user 7 request kedua = %d, ingin 429", second.StatusCode)
	}

	other := doRateLimitRequest(t, app, http.MethodGet, "/api/v1/items", "203.0.113.20:1234",
		map[string]string{"Authorization": "Bearer " + user8})
	if other.StatusCode != http.StatusOK {
		t.Fatalf("user 8 = %d, ingin 200 (counter terpisah)", other.StatusCode)
	}
}

func newTestRedisClient(t *testing.T) redis.UniversalClient {
	t.Helper()

	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func TestPolicyRateLimitResetDiBatasWindow(t *testing.T) {
	limiter := newRateLimitTestLimiter(t, RateLimitConfig{
		Enabled:            true,
		NotificationPerMin: 2,
	})

	now := time.Date(2026, 12, 8, 10, 15, 30, 0, time.UTC)
	limiter.now = func() time.Time { return now }

	app := newRateLimitTestApp()
	app.Use(func(c *fiber.Ctx) error {
		c.Locals(helper.LocalsAuthUser, model.AuthUser{UserID: 7, Role: model.RoleMahasiswa})
		return c.Next()
	})
	app.Get("/notifications", limiter.Policy(RateLimitNotification), func(c *fiber.Ctx) error {
		return c.SendStatus(fiber.StatusOK)
	})

	for i := 0; i < 2; i++ {
		resp := doRateLimitRequest(t, app, http.MethodGet, "/notifications", "203.0.113.30:1234", nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("request %d = %d, ingin 200", i+1, resp.StatusCode)
		}
	}

	blocked := doRateLimitRequest(t, app, http.MethodGet, "/notifications", "203.0.113.30:1234", nil)
	if blocked.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("request ketiga = %d, ingin 429", blocked.StatusCode)
	}
	wantReset := now.Truncate(time.Minute).Add(time.Minute).Unix()
	if got := blocked.Header.Get("X-RateLimit-Reset"); got != strconv.FormatInt(wantReset, 10) {
		t.Fatalf("X-RateLimit-Reset = %q, ingin %d", got, wantReset)
	}

	now = now.Add(time.Minute)
	nextWindow := doRateLimitRequest(t, app, http.MethodGet, "/notifications", "203.0.113.30:1234", nil)
	if nextWindow.StatusCode != http.StatusOK {
		t.Fatalf("request di window baru = %d, ingin 200", nextWindow.StatusCode)
	}
}

func TestPolicyRateLimitIsolasiAntarUser(t *testing.T) {
	limiter := newRateLimitTestLimiter(t, RateLimitConfig{
		Enabled:       true,
		MessagePerMin: 1,
	})

	app := newRateLimitTestApp()
	app.Use(func(c *fiber.Ctx) error {
		id, _ := strconv.Atoi(c.Get("X-Test-User"))
		c.Locals(helper.LocalsAuthUser, model.AuthUser{UserID: id, Role: model.RoleMahasiswa})
		return c.Next()
	})
	app.Get("/messages", limiter.Policy(RateLimitMessage), func(c *fiber.Ctx) error {
		return c.SendStatus(fiber.StatusOK)
	})

	user7 := map[string]string{"X-Test-User": "7"}
	if resp := doRateLimitRequest(t, app, http.MethodGet, "/messages", "203.0.113.40:1234", user7); resp.StatusCode != http.StatusOK {
		t.Fatalf("user 7 pertama = %d, ingin 200", resp.StatusCode)
	}
	if resp := doRateLimitRequest(t, app, http.MethodGet, "/messages", "203.0.113.40:1234", user7); resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("user 7 kedua = %d, ingin 429", resp.StatusCode)
	}
	if resp := doRateLimitRequest(t, app, http.MethodGet, "/messages", "203.0.113.40:1234",
		map[string]string{"X-Test-User": "8"}); resp.StatusCode != http.StatusOK {
		t.Fatalf("user 8 = %d, ingin 200 (counter terpisah)", resp.StatusCode)
	}
}

func TestRateLimitFailOpenSaatRedisError(t *testing.T) {
	client := redis.NewClient(&redis.Options{
		Addr:         "127.0.0.1:1",
		DialTimeout:  20 * time.Millisecond,
		ReadTimeout:  20 * time.Millisecond,
		WriteTimeout: 20 * time.Millisecond,
		MaxRetries:   -1,
	})
	t.Cleanup(func() { _ = client.Close() })

	limiter := NewRateLimiter(
		client, nil,
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		RateLimitConfig{
			Enabled:            true,
			GlobalUnauthPerMin: 1,
			RedisTimeout:       30 * time.Millisecond,
		},
	)

	app := newRateLimitTestApp()
	app.Use(limiter.Global())
	app.Get("/api/v1/items", func(c *fiber.Ctx) error {
		return c.SendStatus(fiber.StatusOK)
	})

	for i := 0; i < 3; i++ {
		resp := doRateLimitRequest(t, app, http.MethodGet, "/api/v1/items", "203.0.113.50:1234", nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("request %d = %d, ingin 200 (fail-open)", i+1, resp.StatusCode)
		}
	}
}

func TestRateLimitHealthDikecualikan(t *testing.T) {
	limiter := newRateLimitTestLimiter(t, RateLimitConfig{
		Enabled:            true,
		GlobalUnauthPerMin: 1,
	})

	app := newRateLimitTestApp()
	app.Use(limiter.Global())
	for _, path := range []string{"/api/v1/health", "/api/v1/readyz"} {
		app.Get(path, func(c *fiber.Ctx) error {
			return c.SendStatus(fiber.StatusOK)
		})
	}

	for _, path := range []string{"/api/v1/health", "/api/v1/readyz"} {
		for i := 0; i < 2; i++ {
			resp := doRateLimitRequest(t, app, http.MethodGet, path, "203.0.113.60:1234", nil)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("%s request %d = %d, ingin 200 (dikecualikan)", path, i+1, resp.StatusCode)
			}
		}
	}
}

func TestRateLimitMenghormatiTrustedProxy(t *testing.T) {
	t.Run("proxy dipercaya", func(t *testing.T) {
		limiter := newRateLimitTestLimiter(t, RateLimitConfig{
			Enabled:            true,
			GlobalUnauthPerMin: 1,
			TrustedProxies:     []string{"10.0.0.0/8"},
		})

		app := newRateLimitTestApp()
		app.Use(func(c *fiber.Ctx) error {
			c.Context().SetRemoteAddr(&net.TCPAddr{IP: net.ParseIP("10.1.2.3"), Port: 1234})
			return c.Next()
		})
		app.Use(limiter.Global())
		app.Get("/api/v1/items", func(c *fiber.Ctx) error {
			return c.SendStatus(fiber.StatusOK)
		})

		first := doRateLimitRequest(t, app, http.MethodGet, "/api/v1/items", "",
			map[string]string{"X-Forwarded-For": "203.0.113.71"})
		if first.StatusCode != http.StatusOK {
			t.Fatalf("IP XFF pertama = %d, ingin 200", first.StatusCode)
		}
		second := doRateLimitRequest(t, app, http.MethodGet, "/api/v1/items", "",
			map[string]string{"X-Forwarded-For": "203.0.113.72"})
		if second.StatusCode != http.StatusOK {
			t.Fatalf("IP XFF kedua = %d, ingin 200 (identitas berbeda)", second.StatusCode)
		}
	})

	t.Run("proxy tidak dipercaya", func(t *testing.T) {
		limiter := newRateLimitTestLimiter(t, RateLimitConfig{
			Enabled:            true,
			GlobalUnauthPerMin: 1,
		})

		app := newRateLimitTestApp()
		app.Use(func(c *fiber.Ctx) error {
			c.Context().SetRemoteAddr(&net.TCPAddr{IP: net.ParseIP("10.1.2.3"), Port: 1234})
			return c.Next()
		})
		app.Use(limiter.Global())
		app.Get("/api/v1/items", func(c *fiber.Ctx) error {
			return c.SendStatus(fiber.StatusOK)
		})

		first := doRateLimitRequest(t, app, http.MethodGet, "/api/v1/items", "",
			map[string]string{"X-Forwarded-For": "203.0.113.71"})
		if first.StatusCode != http.StatusOK {
			t.Fatalf("request pertama = %d, ingin 200", first.StatusCode)
		}
		second := doRateLimitRequest(t, app, http.MethodGet, "/api/v1/items", "",
			map[string]string{"X-Forwarded-For": "203.0.113.72"})
		if second.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("request kedua = %d, ingin 429 (XFF diabaikan)", second.StatusCode)
		}
	})
}
