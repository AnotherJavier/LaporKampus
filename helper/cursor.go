package helper

import (
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/vyerru/lapor-kampus/app/model"
)

var ErrInvalidCursor = errors.New("cursor tidak valid")

// EncodeCursor menyusun cursor opaque dari (created_at, id) — kunci gabungan
// yang stabil untuk pagination berbasis keyset.
func EncodeCursor(createdAt time.Time, id int) string {
	raw := strconv.FormatInt(createdAt.UTC().UnixNano(), 10) +
		"|" + strconv.Itoa(id)
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func DecodeCursor(encoded string) (model.Cursor, error) {
	if strings.TrimSpace(encoded) == "" {
		return model.Cursor{}, ErrInvalidCursor
	}

	decoded, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return model.Cursor{}, ErrInvalidCursor
	}

	parts := strings.Split(string(decoded), "|")
	if len(parts) != 2 {
		return model.Cursor{}, ErrInvalidCursor
	}

	nanos, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return model.Cursor{}, ErrInvalidCursor
	}

	id, err := strconv.Atoi(parts[1])
	if err != nil || id < 1 {
		return model.Cursor{}, ErrInvalidCursor
	}

	return model.Cursor{CreatedAt: time.Unix(0, nanos).UTC(), ID: id}, nil
}

// EncodeNotificationCursor menyusun cursor notifikasi. ID notifikasi adalah
// BIGSERIAL, jadi bagian kedua cursor memakai int64 agar tidak bergantung
// pada lebar `int` platform.
func EncodeNotificationCursor(createdAt time.Time, id int64) string {
	raw := strconv.FormatInt(createdAt.UTC().UnixNano(), 10) +
		"|" + strconv.FormatInt(id, 10)
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func DecodeNotificationCursor(encoded string) (model.NotificationCursor, error) {
	if strings.TrimSpace(encoded) == "" {
		return model.NotificationCursor{}, ErrInvalidCursor
	}

	decoded, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return model.NotificationCursor{}, ErrInvalidCursor
	}

	parts := strings.Split(string(decoded), "|")
	if len(parts) != 2 {
		return model.NotificationCursor{}, ErrInvalidCursor
	}

	nanos, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return model.NotificationCursor{}, ErrInvalidCursor
	}

	id, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || id < 1 {
		return model.NotificationCursor{}, ErrInvalidCursor
	}

	return model.NotificationCursor{
		CreatedAt: time.Unix(0, nanos).UTC(),
		ID:        id,
	}, nil
}

// EncodeMessageCursor menyusun cursor pesan tiket. Kuncinya tetap
// (created_at,id), tetapi ID pesan berupa ObjectID MongoDB sehingga bagian
// kedua cursor adalah string, bukan angka.
func EncodeMessageCursor(createdAt time.Time, id string) string {
	raw := strconv.FormatInt(createdAt.UTC().UnixNano(), 10) + "|" + id
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// DecodeMessageCursor memvalidasi bentuk cursor sebelum menyentuh MongoDB.
// ID pesan harus ObjectID hex 24 karakter agar repository tidak perlu
// membedakan cursor rusak dari kegagalan database.
func DecodeMessageCursor(encoded string) (model.TicketMessageCursor, error) {
	if strings.TrimSpace(encoded) == "" {
		return model.TicketMessageCursor{}, ErrInvalidCursor
	}

	decoded, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return model.TicketMessageCursor{}, ErrInvalidCursor
	}

	parts := strings.Split(string(decoded), "|")
	if len(parts) != 2 {
		return model.TicketMessageCursor{}, ErrInvalidCursor
	}

	nanos, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return model.TicketMessageCursor{}, ErrInvalidCursor
	}

	id := parts[1]
	if len(id) != 24 {
		return model.TicketMessageCursor{}, ErrInvalidCursor
	}
	if _, err := hex.DecodeString(id); err != nil {
		return model.TicketMessageCursor{}, ErrInvalidCursor
	}

	return model.TicketMessageCursor{
		CreatedAt: time.Unix(0, nanos).UTC(),
		ID:        strings.ToLower(id),
	}, nil
}
