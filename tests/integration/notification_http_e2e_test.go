//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/app/repository"
	"github.com/vyerru/lapor-kampus/app/service"
	"github.com/vyerru/lapor-kampus/config"
	"github.com/vyerru/lapor-kampus/helper"
	"github.com/vyerru/lapor-kampus/route"
)

type notifHTTPActor struct {
	User  model.User
	Token string
}

type notifHTTPResponse struct {
	StatusCode int
	Body       []byte
}

type notifHTTPSuccess[T any] struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    T      `json:"data"`
}

type notifHTTPListEnvelope struct {
	Success bool                 `json:"success"`
	Message string               `json:"message"`
	Data    []model.Notification `json:"data"`
	Meta    model.CursorMeta     `json:"meta"`
}

func notifHTTPNewApp(t *testing.T, pool *pgxpool.Pool) *fiber.App {
	t.Helper()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	jwtManager := helper.NewJWTManager(
		"rahasia-uji-n3-notif-http-e2e-32karakter!",
		"lapor-kampus-test",
		15*time.Minute,
	)
	userRepo := repository.NewUserRepository(pool)
	tokenRepo := repository.NewRefreshTokenRepository(pool)
	jwtManager.SetTokenVersionChecker(userRepo)

	authSvc := service.NewAuthService(userRepo, tokenRepo, jwtManager, 168*time.Hour)
	notifSvc := service.NewNotificationService(repository.NewNotificationRepository(pool))

	return config.NewApp(logger, route.Dependencies{
		Pool:         pool,
		JWT:          jwtManager,
		Permissions:  helper.DefaultPermissionSet(),
		Auth:         authSvc,
		Notification: notifSvc,
		AppName:      "LaporKampus",
		Env:          "test",
		Version:      config.Version,
	})
}

func notifHTTPSeedAndLoginUser(
	t *testing.T,
	pool *pgxpool.Pool,
	app *fiber.App,
	username, role, secret string,
) notifHTTPActor {
	t.Helper()

	hash, err := helper.HashPassword(secret)
	if err != nil {
		t.Fatalf("HashPassword %s gagal: %v", username, err)
	}

	user, err := repository.NewUserRepository(pool).Create(context.Background(), model.UserCredential{
		Username:     username,
		Email:        username + "@kampus.ac.id",
		PasswordHash: hash,
		Role:         role,
		IsActive:     true,
	})
	if err != nil {
		t.Fatalf("seed user %s gagal: %v", username, err)
	}

	loginBody := fmt.Sprintf(`{"username":%q,"password":%q}`, username, secret)
	resp := notifHTTPRequest(t, app, http.MethodPost, "/api/v1/auth/login", "", loginBody)
	tokens := notifHTTPReadSuccess[model.TokenPair](t, resp, http.StatusOK)
	if tokens.AccessToken == "" {
		t.Fatalf("access_token login %s kosong", username)
	}

	return notifHTTPActor{
		User:  user,
		Token: tokens.AccessToken,
	}
}

func notifHTTPRequest(
	t *testing.T,
	app *fiber.App,
	method, path, bearerToken, body string,
) notifHTTPResponse {
	t.Helper()

	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequestWithContext(context.Background(), method, path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+bearerToken)
	}

	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatalf("request %s %s gagal: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("membaca body respons %s %s gagal: %v", method, path, err)
	}

	return notifHTTPResponse{
		StatusCode: resp.StatusCode,
		Body:       raw,
	}
}

func notifHTTPReadSuccess[T any](t *testing.T, resp notifHTTPResponse, wantStatus int) T {
	t.Helper()

	if resp.StatusCode != wantStatus {
		t.Fatalf("status = %d, ingin %d; body: %s", resp.StatusCode, wantStatus, strings.TrimSpace(string(resp.Body)))
	}

	var envelope notifHTTPSuccess[T]
	if err := json.Unmarshal(resp.Body, &envelope); err != nil {
		t.Fatalf("body bukan JSON valid: %v (%s)", err, strings.TrimSpace(string(resp.Body)))
	}
	if !envelope.Success {
		t.Fatalf("success harus true; body: %s", strings.TrimSpace(string(resp.Body)))
	}
	return envelope.Data
}

func notifHTTPReadList(t *testing.T, resp notifHTTPResponse) notifHTTPListEnvelope {
	t.Helper()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, ingin 200; body: %s", resp.StatusCode, strings.TrimSpace(string(resp.Body)))
	}

	var envelope notifHTTPListEnvelope
	if err := json.Unmarshal(resp.Body, &envelope); err != nil {
		t.Fatalf("body list bukan JSON valid: %v (%s)", err, strings.TrimSpace(string(resp.Body)))
	}
	if !envelope.Success {
		t.Fatalf("success list harus true; body: %s", strings.TrimSpace(string(resp.Body)))
	}
	return envelope
}

func notifHTTPExpectError(t *testing.T, resp notifHTTPResponse, wantStatus int, wantCode string) {
	t.Helper()

	if resp.StatusCode != wantStatus {
		t.Fatalf("status = %d, ingin %d; body: %s", resp.StatusCode, wantStatus, strings.TrimSpace(string(resp.Body)))
	}

	var errResp model.ErrorResponse
	if err := json.Unmarshal(resp.Body, &errResp); err != nil {
		t.Fatalf("body error bukan JSON valid: %v (%s)", err, strings.TrimSpace(string(resp.Body)))
	}
	if errResp.Code != wantCode {
		t.Fatalf("code = %q, ingin %q; body: %s", errResp.Code, wantCode, strings.TrimSpace(string(resp.Body)))
	}
}

func notifHTTPUnreadCount(t *testing.T, app *fiber.App, token string) int64 {
	t.Helper()

	resp := notifHTTPRequest(t, app, http.MethodGet, "/api/v1/notifications/unread-count", token, "")
	data := notifHTTPReadSuccess[struct {
		Count int64 `json:"count"`
	}](t, resp, http.StatusOK)
	return data.Count
}

func TestNotificationHTTP_E2EIsolationMarkReadAndPagination(t *testing.T) {
	pool := setupTestPool(t)
	app := notifHTTPNewApp(t, pool)
	ctx := context.Background()

	userPass := "Rahasia" + "123"
	mhsA := notifHTTPSeedAndLoginUser(t, pool, app, "mhs.notif.a", model.RoleMahasiswa, userPass)
	mhsB := notifHTTPSeedAndLoginUser(t, pool, app, "mhs.notif.b", model.RoleMahasiswa, userPass)
	agen := notifHTTPSeedAndLoginUser(t, pool, app, "agen.notif.e2e", model.RoleAgen, userPass)

	notifRepo := repository.NewNotificationRepository(pool)
	baseTime := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

	// Seed 3 notifikasi untuk user A (outbox_id berbeda) dan 1 untuk user B.
	for i := 1; i <= 3; i++ {
		claimed, err := notifRepo.Claim(ctx, model.Notification{
			OutboxID:  int64(1000 + i),
			UserID:    mhsA.User.ID,
			Type:      model.EventTicketStatusChanged,
			Title:     fmt.Sprintf("Notifikasi A #%d", i),
			Body:      fmt.Sprintf("Isi notifikasi A ke-%d", i),
			CreatedAt: baseTime.Add(time.Duration(i) * time.Minute),
		})
		if err != nil || !claimed {
			t.Fatalf("Claim notifikasi A #%d gagal (claimed=%v): %v", i, claimed, err)
		}
	}

	claimedB, err := notifRepo.Claim(ctx, model.Notification{
		OutboxID:  2001,
		UserID:    mhsB.User.ID,
		Type:      model.EventTicketCreated,
		Title:     "Notifikasi B #1",
		Body:      "Isi notifikasi milik B",
		CreatedAt: baseTime.Add(10 * time.Minute),
	})
	if err != nil || !claimedB {
		t.Fatalf("Claim notifikasi B gagal (claimed=%v): %v", claimedB, err)
	}

	// Ambil daftar awal untuk mengetahui ID masing-masing notifikasi milik A dan B.
	listAResp := notifHTTPRequest(t, app, http.MethodGet, "/api/v1/notifications", mhsA.Token, "")
	listA := notifHTTPReadList(t, listAResp)
	if len(listA.Data) != 3 {
		t.Fatalf("jumlah notifikasi A = %d, ingin 3", len(listA.Data))
	}
	for _, item := range listA.Data {
		if item.UserID != mhsA.User.ID {
			t.Fatalf("user A menerima notifikasi milik user %d", item.UserID)
		}
	}

	listBResp := notifHTTPRequest(t, app, http.MethodGet, "/api/v1/notifications", mhsB.Token, "")
	listB := notifHTTPReadList(t, listBResp)
	if len(listB.Data) != 1 || listB.Data[0].UserID != mhsB.User.ID {
		t.Fatalf("daftar notifikasi B tidak sesuai: %+v", listB.Data)
	}
	notifBID := listB.Data[0].ID

	listAgenResp := notifHTTPRequest(t, app, http.MethodGet, "/api/v1/notifications", agen.Token, "")
	listAgen := notifHTTPReadList(t, listAgenResp)
	if len(listAgen.Data) != 0 {
		t.Fatalf("agen seharusnya tidak memiliki notifikasi, dapat %d", len(listAgen.Data))
	}

	t.Run("tanpa token ditolak 401 UNAUTHORIZED", func(t *testing.T) {
		endpoints := []struct {
			method string
			path   string
		}{
			{http.MethodGet, "/api/v1/notifications"},
			{http.MethodGet, "/api/v1/notifications/unread-count"},
			{http.MethodPost, "/api/v1/notifications/read-all"},
			{http.MethodPost, fmt.Sprintf("/api/v1/notifications/%d/read", listA.Data[0].ID)},
		}
		for _, ep := range endpoints {
			resp := notifHTTPRequest(t, app, ep.method, ep.path, "", "")
			notifHTTPExpectError(t, resp, http.StatusUnauthorized, helper.CodeUnauthorized)
		}
	})

	t.Run("unread count awal per user", func(t *testing.T) {
		if got := notifHTTPUnreadCount(t, app, mhsA.Token); got != 3 {
			t.Fatalf("unread A = %d, ingin 3", got)
		}
		if got := notifHTTPUnreadCount(t, app, mhsB.Token); got != 1 {
			t.Fatalf("unread B = %d, ingin 1", got)
		}
		if got := notifHTTPUnreadCount(t, app, agen.Token); got != 0 {
			t.Fatalf("unread agen = %d, ingin 0", got)
		}
	})

	t.Run("anti-leak 404 saat user lain menandai notifikasi lewat id mana pun", func(t *testing.T) {
		// User A mencoba menandai notifikasi milik B -> 404 NOT_FOUND, unread B tetap 1.
		respAB := notifHTTPRequest(t, app, http.MethodPost, fmt.Sprintf("/api/v1/notifications/%d/read", notifBID), mhsA.Token, "")
		notifHTTPExpectError(t, respAB, http.StatusNotFound, helper.CodeNotFound)
		if got := notifHTTPUnreadCount(t, app, mhsB.Token); got != 1 {
			t.Fatalf("unread B berubah menjadi %d setelah percobaan A, ingin tetap 1", got)
		}

		// User B dan agen mencoba menandai seluruh notifikasi milik A -> 404 NOT_FOUND.
		for _, item := range listA.Data {
			for _, intruder := range []notifHTTPActor{mhsB, agen} {
				resp := notifHTTPRequest(t, app, http.MethodPost, fmt.Sprintf("/api/v1/notifications/%d/read", item.ID), intruder.Token, "")
				notifHTTPExpectError(t, resp, http.StatusNotFound, helper.CodeNotFound)
			}
		}

		// Agen mencoba menandai notifikasi milik B -> 404 NOT_FOUND.
		respAgenB := notifHTTPRequest(t, app, http.MethodPost, fmt.Sprintf("/api/v1/notifications/%d/read", notifBID), agen.Token, "")
		notifHTTPExpectError(t, respAgenB, http.StatusNotFound, helper.CodeNotFound)

		if got := notifHTTPUnreadCount(t, app, mhsA.Token); got != 3 {
			t.Fatalf("unread A berubah menjadi %d, ingin tetap 3", got)
		}
		if got := notifHTTPUnreadCount(t, app, mhsB.Token); got != 1 {
			t.Fatalf("unread B berubah menjadi %d, ingin tetap 1", got)
		}

		// ID tidak valid atau tidak ada -> 404 NOT_FOUND.
		respInvalidID := notifHTTPRequest(t, app, http.MethodPost, "/api/v1/notifications/bukan-angka/read", mhsA.Token, "")
		notifHTTPExpectError(t, respInvalidID, http.StatusNotFound, helper.CodeNotFound)
	})

	t.Run("validasi query parameter invalid -> 400 BAD_REQUEST", func(t *testing.T) {
		invalidPaths := []string{
			"/api/v1/notifications?limit=0",
			"/api/v1/notifications?limit=101",
			"/api/v1/notifications?cursor=bukan-cursor-valid",
			"/api/v1/notifications?unread=bukanbool",
		}
		for _, path := range invalidPaths {
			resp := notifHTTPRequest(t, app, http.MethodGet, path, mhsA.Token, "")
			notifHTTPExpectError(t, resp, http.StatusBadRequest, helper.CodeBadRequest)
		}
	})

	t.Run("paginasi limit=2 memakai next_cursor tanpa duplikat", func(t *testing.T) {
		p1Resp := notifHTTPRequest(t, app, http.MethodGet, "/api/v1/notifications?limit=2", mhsA.Token, "")
		p1 := notifHTTPReadList(t, p1Resp)
		if len(p1.Data) != 2 {
			t.Fatalf("halaman 1 len = %d, ingin 2", len(p1.Data))
		}
		if !p1.Meta.HasMore || p1.Meta.NextCursor == "" {
			t.Fatalf("meta halaman 1 = %+v, ingin has_more=true dan next_cursor terisi", p1.Meta)
		}

		p2Path := "/api/v1/notifications?limit=2&cursor=" + url.QueryEscape(p1.Meta.NextCursor)
		p2Resp := notifHTTPRequest(t, app, http.MethodGet, p2Path, mhsA.Token, "")
		p2 := notifHTTPReadList(t, p2Resp)
		if len(p2.Data) != 1 {
			t.Fatalf("halaman 2 len = %d, ingin 1", len(p2.Data))
		}
		if p2.Meta.HasMore {
			t.Fatalf("meta halaman 2 has_more = true, ingin false")
		}

		seen := make(map[int64]bool, 3)
		for _, item := range append(p1.Data, p2.Data...) {
			if item.UserID != mhsA.User.ID {
				t.Fatalf("item paginasi bukan milik A: %+v", item)
			}
			if seen[item.ID] {
				t.Fatalf("duplikat notifikasi ID %d pada paginasi", item.ID)
			}
			seen[item.ID] = true
		}
		if len(seen) != 3 {
			t.Fatalf("total item unik paginasi = %d, ingin 3", len(seen))
		}
	})

	t.Run("mark-read idempoten dan menurunkan unread A satu", func(t *testing.T) {
		targetID := listA.Data[0].ID
		path := fmt.Sprintf("/api/v1/notifications/%d/read", targetID)

		firstResp := notifHTTPRequest(t, app, http.MethodPost, path, mhsA.Token, "")
		firstData := notifHTTPReadSuccess[struct {
			ID int64 `json:"id"`
		}](t, firstResp, http.StatusOK)
		if firstData.ID != targetID {
			t.Fatalf("mark-read id = %d, ingin %d", firstData.ID, targetID)
		}

		// Ulangi mark-read pada ID yang sama -> tetap 200 OK (idempoten).
		secondResp := notifHTTPRequest(t, app, http.MethodPost, path, mhsA.Token, "")
		secondData := notifHTTPReadSuccess[struct {
			ID int64 `json:"id"`
		}](t, secondResp, http.StatusOK)
		if secondData.ID != targetID {
			t.Fatalf("mark-read ulang id = %d, ingin %d", secondData.ID, targetID)
		}

		if got := notifHTTPUnreadCount(t, app, mhsA.Token); got != 2 {
			t.Fatalf("unread A setelah 1 mark-read = %d, ingin 2", got)
		}

		unreadResp := notifHTTPRequest(t, app, http.MethodGet, "/api/v1/notifications?unread=true", mhsA.Token, "")
		unreadList := notifHTTPReadList(t, unreadResp)
		if len(unreadList.Data) != 2 {
			t.Fatalf("daftar unread=true A = %d, ingin 2", len(unreadList.Data))
		}
		for _, item := range unreadList.Data {
			if item.ID == targetID {
				t.Fatalf("notifikasi %d yang sudah dibaca masih muncul di unread=true", targetID)
			}
		}
	})

	t.Run("read-all menandai sisa unread A dan menjaga unread B tetap 1", func(t *testing.T) {
		readAllResp := notifHTTPRequest(t, app, http.MethodPost, "/api/v1/notifications/read-all", mhsA.Token, "")
		readAllData := notifHTTPReadSuccess[struct {
			Updated int64 `json:"updated"`
		}](t, readAllResp, http.StatusOK)
		if readAllData.Updated != 2 {
			t.Fatalf("read-all updated = %d, ingin 2", readAllData.Updated)
		}

		if got := notifHTTPUnreadCount(t, app, mhsA.Token); got != 0 {
			t.Fatalf("unread A setelah read-all = %d, ingin 0", got)
		}
		if got := notifHTTPUnreadCount(t, app, mhsB.Token); got != 1 {
			t.Fatalf("unread B setelah read-all A = %d, ingin tetap 1", got)
		}

		// Ulangi read-all saat sisa unread 0 -> tetap 200 dengan updated = 0.
		againResp := notifHTTPRequest(t, app, http.MethodPost, "/api/v1/notifications/read-all", mhsA.Token, "")
		againData := notifHTTPReadSuccess[struct {
			Updated int64 `json:"updated"`
		}](t, againResp, http.StatusOK)
		if againData.Updated != 0 {
			t.Fatalf("read-all kedua updated = %d, ingin 0", againData.Updated)
		}
	})
}
