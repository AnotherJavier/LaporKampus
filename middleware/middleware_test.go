package middleware_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"

	"github.com/vyerru/lapor-kampus/helper"
	"github.com/vyerru/lapor-kampus/middleware"
)

func TestRequestLoggerMencatatStatusError(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))

	app := fiber.New()
	app.Use(middleware.RequestLogger(logger))
	app.Get("/app-error", func(c *fiber.Ctx) error {
		return helper.Validation(map[string]string{"email": "tidak valid"})
	})
	app.Get("/fiber-error", func(c *fiber.Ctx) error {
		return fiber.ErrNotFound
	})
	app.Get("/unknown", func(c *fiber.Ctx) error {
		return errors.New("boom")
	})

	cases := []struct {
		name string
		path string
		want float64
	}{
		{name: "app error", path: "/app-error", want: 422},
		{name: "fiber error", path: "/fiber-error", want: 404},
		{name: "unknown error", path: "/unknown", want: 500},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			buf.Reset()

			resp, err := app.Test(httptest.NewRequestWithContext(
				context.Background(), http.MethodGet, tc.path, nil), -1)
			if err != nil {
				t.Fatalf("request gagal: %v", err)
			}
			defer func() { _ = resp.Body.Close() }()

			lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
			if len(lines) == 0 {
				t.Fatal("tidak ada log yang tercatat")
			}

			var record map[string]any
			if err := json.Unmarshal([]byte(lines[len(lines)-1]), &record); err != nil {
				t.Fatalf("log bukan JSON: %v", err)
			}
			if record["status"] != tc.want {
				t.Fatalf("status log = %v, ingin %v", record["status"], tc.want)
			}
		})
	}
}
