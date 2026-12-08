package repository

import (
	"context"

	"github.com/vyerru/lapor-kampus/app/model"
)

// CSATRepository menyimpan satu CSAT review per ticket di MongoDB.
// `ErrDuplicate` dipetakan dari unique violation; `ErrNotFound` dipakai bila
// implementasi read-only membutuhkan lookup.
type CSATRepository interface {
	EnsureIndexes(ctx context.Context) error
	Create(ctx context.Context, review model.CSATReview) (model.CSATReview, error)
	FindByTicketID(ctx context.Context, ticketID int) (model.CSATReview, error)
}
