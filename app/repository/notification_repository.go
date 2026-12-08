package repository

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/vyerru/lapor-kampus/app/model"
)

// NotificationRepository menyimpan notifikasi in-app. Claim WAJIB memakai
// ON CONFLICT (outbox_id, user_id) DO NOTHING agar retry task idempoten.
type NotificationRepository interface {
	// Claim mengembalikan true hanya bila baris baru benar-benar ditulis.
	Claim(ctx context.Context, notification model.Notification) (bool, error)
	List(ctx context.Context, query model.NotificationQuery) ([]model.Notification, bool, error)
	// MarkRead idempoten dan hanya menyentuh baris milik userID.
	MarkRead(ctx context.Context, userID int, id int64, readAt time.Time) (bool, error)
	MarkAllRead(ctx context.Context, userID int, readAt time.Time) (int64, error)
	UnreadCount(ctx context.Context, userID int) (int, error)
}

const notificationColumns = `id, outbox_id, ticket_id, user_id, type, title, body, read_at, created_at`

type notificationRepository struct {
	db DBTX
}

// NewNotificationRepository membuat implementasi PostgreSQL untuk NotificationRepository.
func NewNotificationRepository(db DBTX) *notificationRepository {
	return &notificationRepository{db: db}
}

func (r *notificationRepository) Claim(ctx context.Context, notification model.Notification) (bool, error) {
	const query = `
		INSERT INTO notifications (outbox_id, user_id, ticket_id, type, title, body, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, COALESCE($7, NOW()))
		ON CONFLICT (outbox_id, user_id) DO NOTHING
	`

	tag, err := r.db.Exec(ctx, query,
		notification.OutboxID,
		notification.UserID,
		notification.TicketID,
		notification.Type,
		notification.Title,
		notification.Body,
		nullTime(notification.CreatedAt),
	)
	if err != nil {
		return false, fmt.Errorf("simpan notifikasi: %w", err)
	}

	return tag.RowsAffected() == 1, nil
}

func (r *notificationRepository) List(
	ctx context.Context,
	query model.NotificationQuery,
) ([]model.Notification, bool, error) {
	limit := normalizeCursorLimit(query.Limit)

	conditions := []string{"user_id = $1"}
	args := []any{query.UserID}

	if query.UnreadOnly {
		conditions = append(conditions, "read_at IS NULL")
	}
	if query.After != nil {
		args = append(args, query.After.CreatedAt.UTC(), query.After.ID)
		conditions = append(conditions, fmt.Sprintf(
			"(created_at, id) < ($%d, $%d)", len(args)-1, len(args)))
	}

	listQuery := `SELECT ` + notificationColumns + ` FROM notifications WHERE ` +
		strings.Join(conditions, " AND ") + ` ORDER BY created_at DESC, id DESC LIMIT $` +
		strconv.Itoa(len(args)+1)
	args = append(args, limit+1)

	rows, err := r.db.Query(ctx, listQuery, args...)
	if err != nil {
		return nil, false, fmt.Errorf("daftar notifikasi: %w", err)
	}
	defer rows.Close()

	items := make([]model.Notification, 0, limit)
	for rows.Next() {
		var n model.Notification
		if err := rows.Scan(
			&n.ID,
			&n.OutboxID,
			&n.TicketID,
			&n.UserID,
			&n.Type,
			&n.Title,
			&n.Body,
			&n.ReadAt,
			&n.CreatedAt,
		); err != nil {
			return nil, false, fmt.Errorf("scan notifikasi: %w", err)
		}
		items = append(items, n)
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("iterasi notifikasi: %w", err)
	}

	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}

	return items, hasMore, nil
}

func (r *notificationRepository) MarkRead(
	ctx context.Context,
	userID int,
	id int64,
	readAt time.Time,
) (bool, error) {
	// COALESCE menjaga idempotensi: baris yang sudah dibaca tetap cocok,
	// sedangkan baris milik user lain tidak pernah tersentuh.
	const query = `
		UPDATE notifications
		SET read_at = COALESCE(read_at, $3)
		WHERE id = $1 AND user_id = $2
	`

	tag, err := r.db.Exec(ctx, query, id, userID, readAt)
	if err != nil {
		return false, fmt.Errorf("tandai notifikasi dibaca: %w", err)
	}

	return tag.RowsAffected() == 1, nil
}

func (r *notificationRepository) MarkAllRead(
	ctx context.Context,
	userID int,
	readAt time.Time,
) (int64, error) {
	const query = `
		UPDATE notifications
		SET read_at = $2
		WHERE user_id = $1 AND read_at IS NULL
	`

	tag, err := r.db.Exec(ctx, query, userID, readAt)
	if err != nil {
		return 0, fmt.Errorf("tandai semua notifikasi dibaca: %w", err)
	}

	return tag.RowsAffected(), nil
}

func (r *notificationRepository) UnreadCount(ctx context.Context, userID int) (int, error) {
	const query = `SELECT COUNT(*) FROM notifications WHERE user_id = $1 AND read_at IS NULL`

	var count int
	if err := r.db.QueryRow(ctx, query, userID).Scan(&count); err != nil {
		return 0, fmt.Errorf("hitung notifikasi belum dibaca: %w", err)
	}

	return count, nil
}

func nullTime(value time.Time) any {
	if value.IsZero() {
		return nil
	}
	return value.UTC()
}
