package config

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/helper"
	"github.com/vyerru/lapor-kampus/route"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestNewAppServesHealthAndNotFound(t *testing.T) {
	app := NewApp(discardLogger(), route.Dependencies{
		AppName: "LaporKampus",
		Env:     "test",
		Version: "test",
	})

	t.Run("health", func(t *testing.T) {
		resp, err := app.Test(httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/v1/health", nil), -1)
		if err != nil {
			t.Fatalf("request gagal: %v", err)
		}
		defer func() { _ = resp.Body.Close() }()

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, ingin %d", resp.StatusCode, http.StatusOK)
		}
		if resp.Header.Get("X-Request-Id") == "" {
			t.Fatal("header X-Request-Id kosong")
		}

		var body model.WebResponse
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatalf("body bukan JSON: %v", err)
		}
		if !body.Success {
			t.Fatal("success harus true")
		}
	})

	t.Run("not found", func(t *testing.T) {
		resp, err := app.Test(httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/v1/tidak-ada", nil), -1)
		if err != nil {
			t.Fatalf("request gagal: %v", err)
		}
		defer func() { _ = resp.Body.Close() }()

		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("status = %d, ingin %d", resp.StatusCode, http.StatusNotFound)
		}

		var body model.ErrorResponse
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatalf("body bukan JSON: %v", err)
		}
		if body.Code != helper.CodeNotFound {
			t.Fatalf("code = %q, ingin %q", body.Code, helper.CodeNotFound)
		}
		if body.RequestID == "" {
			t.Fatal("request_id harus terisi")
		}
	})
}

func TestErrorHandlerMapsAppError(t *testing.T) {
	app := fiber.New(fiber.Config{ErrorHandler: newErrorHandler(discardLogger())})
	app.Use(func(c *fiber.Ctx) error {
		c.Locals("requestid", "req-test")
		return c.Next()
	})
	app.Get("/validasi", func(c *fiber.Ctx) error {
		return helper.Validation(map[string]string{"email": "tidak valid"})
	})
	app.Get("/internal", func(c *fiber.Ctx) error {
		return helper.Internal(errors.New("detail rahasia"))
	})

	t.Run("validation", func(t *testing.T) {
		resp, err := app.Test(httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/validasi", nil), -1)
		if err != nil {
			t.Fatalf("request gagal: %v", err)
		}
		defer func() { _ = resp.Body.Close() }()

		if resp.StatusCode != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, ingin %d", resp.StatusCode, http.StatusUnprocessableEntity)
		}

		var body model.ErrorResponse
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatalf("body bukan JSON: %v", err)
		}
		if body.Code != helper.CodeValidation {
			t.Fatalf("code = %q, ingin %q", body.Code, helper.CodeValidation)
		}
		if body.Fields["email"] == "" {
			t.Fatal("fields.email harus terisi")
		}
		if body.RequestID != "req-test" {
			t.Fatalf("request_id = %q, ingin %q", body.RequestID, "req-test")
		}
	})

	t.Run("internal tidak membocorkan cause", func(t *testing.T) {
		resp, err := app.Test(httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/internal", nil), -1)
		if err != nil {
			t.Fatalf("request gagal: %v", err)
		}
		defer func() { _ = resp.Body.Close() }()

		if resp.StatusCode != http.StatusInternalServerError {
			t.Fatalf("status = %d, ingin %d", resp.StatusCode, http.StatusInternalServerError)
		}

		var body model.ErrorResponse
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatalf("body bukan JSON: %v", err)
		}
		if body.Code != helper.CodeInternal {
			t.Fatalf("code = %q, ingin %q", body.Code, helper.CodeInternal)
		}
		if body.Message == "detail rahasia" {
			t.Fatal("pesan internal tidak boleh membocorkan cause")
		}
	})

	t.Run("method not allowed tetap envelope", func(t *testing.T) {
		resp, err := app.Test(httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/validasi", nil), -1)
		if err != nil {
			t.Fatalf("request gagal: %v", err)
		}
		defer func() { _ = resp.Body.Close() }()

		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("status = %d, ingin %d", resp.StatusCode, http.StatusMethodNotAllowed)
		}

		var body model.ErrorResponse
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatalf("body bukan JSON: %v", err)
		}
		if body.Code != helper.CodeBadRequest {
			t.Fatalf("code = %q, ingin %q", body.Code, helper.CodeBadRequest)
		}
	})
}
