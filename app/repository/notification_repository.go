package repository

import (
	"context"
	"time"

	"github.com/vyerru/lapor-kampus/app/model"
)

// NotificationRepository menyimpan notifikasi in-app. Claim WAJIB memakai
// ON CONFLICT (outbox_id, user_id) DO NOTHING agar retry task idempoten.
type NotificationRepository interface {
	Claim(ctx context.Context, notification model.Notification) (bool, error)
	List(ctx context.Context, query model.NotificationQuery) ([]model.Notification, bool, error)
	MarkRead(ctx context.Context, userID int, id int64, readAt time.Time) (bool, error)
	MarkAllRead(ctx context.Context, userID int, readAt time.Time) (int64, error)
	UnreadCount(ctx context.Context, userID int) (int, error)
}
