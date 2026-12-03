package route_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/config"
	"github.com/vyerru/lapor-kampus/helper"
	"github.com/vyerru/lapor-kampus/route"
)

func newTestApp() *fiber.App {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return config.NewApp(logger, route.Dependencies{
		AppName: "LaporKampus",
		Env:     "test",
		Version: "1.2.3",
		Commit:  "abc1234",
	})
}

func TestHealthContract(t *testing.T) {
	app := newTestApp()

	resp, err := app.Test(httptest.NewRequestWithContext(
		context.Background(), http.MethodGet, "/api/v1/health", nil), -1)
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
	if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q, ingin %q", got, "nosniff")
	}

	var body struct {
		Success bool           `json:"success"`
		Message string         `json:"message"`
		Data    map[string]any `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("body bukan JSON: %v", err)
	}
	if !body.Success {
		t.Fatal("success harus true")
	}
	if body.Message != "aplikasi sehat" {
		t.Fatalf("message = %q, ingin %q", body.Message, "aplikasi sehat")
	}
	if body.Data["service"] != "LaporKampus" {
		t.Fatalf("data.service = %v, ingin %q", body.Data["service"], "LaporKampus")
	}
	if body.Data["version"] != "1.2.3" {
		t.Fatalf("data.version = %v, ingin %q", body.Data["version"], "1.2.3")
	}
	if body.Data["commit"] != "abc1234" {
		t.Fatalf("data.commit = %v, ingin %q", body.Data["commit"], "abc1234")
	}
}

func TestReadyzTanpaDependency(t *testing.T) {
	app := newTestApp()

	resp, err := app.Test(httptest.NewRequestWithContext(
		context.Background(), http.MethodGet, "/api/v1/readyz", nil), -1)
	if err != nil {
		t.Fatalf("request gagal: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, ingin %d", resp.StatusCode, http.StatusOK)
	}

	var body struct {
		Success bool           `json:"success"`
		Data    map[string]any `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("body bukan JSON: %v", err)
	}
	if !body.Success {
		t.Fatal("success harus true")
	}
	if body.Data["postgres"] != false || body.Data["mongodb"] != false {
		t.Fatalf("dependency nil harus dilaporkan false: %v", body.Data)
	}
}

func TestUnknownRouteEnvelope(t *testing.T) {
	app := newTestApp()

	resp, err := app.Test(httptest.NewRequestWithContext(
		context.Background(), http.MethodGet, "/api/v1/tidak-ada", nil), -1)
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
	if body.RequestID != resp.Header.Get("X-Request-Id") {
		t.Fatalf("request_id body %q beda dengan header %q",
			body.RequestID, resp.Header.Get("X-Request-Id"))
	}
}

func TestMethodNotAllowedTetapEnvelope(t *testing.T) {
	app := newTestApp()

	resp, err := app.Test(httptest.NewRequestWithContext(
		context.Background(), http.MethodPost, "/api/v1/health", nil), -1)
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
}

func TestCORSPreflight(t *testing.T) {
	app := newTestApp()
	origin := "http://localhost:5173"

	req := httptest.NewRequestWithContext(
		context.Background(), http.MethodOptions, "/api/v1/health", nil)
	req.Header.Set("Origin", origin)
	req.Header.Set("Access-Control-Request-Method", http.MethodGet)

	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatalf("request gagal: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d, ingin %d", resp.StatusCode, http.StatusNoContent)
	}
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != origin {
		t.Fatalf("Access-Control-Allow-Origin = %q, ingin %q", got, origin)
	}
}
