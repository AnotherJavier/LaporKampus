package service

import (
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/app/repository"
	"github.com/vyerru/lapor-kampus/helper"
)

const (
	defaultNotificationLimit = 20
	maxNotificationLimit     = 100
)

// NotificationService melayani endpoint notifikasi in-app milik user yang
// sedang login (FR-10). Semua kueri dibatasi user_id dari token; tidak ada
// parameter yang dapat meminta notifikasi user lain.
type NotificationService struct {
	notifications repository.NotificationRepository
	now           func() time.Time
}

// NewNotificationService merakit service notifikasi.
func NewNotificationService(notifications repository.NotificationRepository) *NotificationService {
	return &NotificationService{
		notifications: notifications,
		now:           time.Now,
	}
}

// List mengembalikan notifikasi user secara menurun dengan keyset cursor.
func (s *NotificationService) List(c *fiber.Ctx) error {
	user, ok := helper.CurrentUser(c)
	if !ok {
		return helper.Unauthorized("belum terautentikasi")
	}

	limit := defaultNotificationLimit
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > maxNotificationLimit {
			return helper.BadRequest("limit harus antara 1 dan " + strconv.Itoa(maxNotificationLimit))
		}
		limit = value
	}

	query := model.NotificationQuery{UserID: user.UserID, Limit: limit}
	if raw := strings.TrimSpace(c.Query("unread")); raw != "" {
		unread, err := strconv.ParseBool(raw)
		if err != nil {
			return helper.BadRequest("unread harus berupa true atau false")
		}
		query.UnreadOnly = unread
	}
	if raw := c.Query("cursor"); raw != "" {
		cursor, err := helper.DecodeNotificationCursor(raw)
		if err != nil {
			return helper.BadRequest("cursor tidak valid")
		}
		query.After = &cursor
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	items, hasMore, err := s.notifications.List(ctx, query)
	if err != nil {
		return helper.Internal(err)
	}

	meta := &model.CursorMeta{Limit: limit, HasMore: hasMore}
	if hasMore && len(items) > 0 {
		last := items[len(items)-1]
		meta.NextCursor = helper.EncodeNotificationCursor(last.CreatedAt, last.ID)
	}
	return helper.SuccessCursor(c, "daftar notifikasi", items, meta)
}

// UnreadCount mengembalikan jumlah notifikasi belum dibaca user.
func (s *NotificationService) UnreadCount(c *fiber.Ctx) error {
	user, ok := helper.CurrentUser(c)
	if !ok {
		return helper.Unauthorized("belum terautentikasi")
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	count, err := s.notifications.UnreadCount(ctx, user.UserID)
	if err != nil {
		return helper.Internal(err)
	}

	return helper.Success(c, fiber.StatusOK, "jumlah notifikasi belum dibaca",
		fiber.Map{"count": count})
}

// MarkRead menandai satu notifikasi milik user. Idempoten; baris milik user
// lain dijawab 404, bukan 403, agar keberadaannya tidak bocor.
func (s *NotificationService) MarkRead(c *fiber.Ctx) error {
	user, ok := helper.CurrentUser(c)
	if !ok {
		return helper.Unauthorized("belum terautentikasi")
	}

	id, ok := helper.ParamInt64(c)
	if !ok {
		return helper.NotFound("notifikasi tidak ditemukan")
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	found, err := s.notifications.MarkRead(ctx, user.UserID, id, s.now().UTC())
	if err != nil {
		return helper.Internal(err)
	}
	if !found {
		return helper.NotFound("notifikasi tidak ditemukan")
	}

	return helper.Success(c, fiber.StatusOK, "notifikasi ditandai dibaca",
		fiber.Map{"id": id})
}

// MarkAllRead menandai semua notifikasi belum dibaca milik user.
func (s *NotificationService) MarkAllRead(c *fiber.Ctx) error {
	user, ok := helper.CurrentUser(c)
	if !ok {
		return helper.Unauthorized("belum terautentikasi")
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	updated, err := s.notifications.MarkAllRead(ctx, user.UserID, s.now().UTC())
	if err != nil {
		return helper.Internal(err)
	}

	return helper.Success(c, fiber.StatusOK, "semua notifikasi ditandai dibaca",
		fiber.Map{"updated": updated})
}
