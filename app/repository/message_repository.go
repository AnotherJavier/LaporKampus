package repository

import (
	"context"

	"github.com/vyerru/lapor-kampus/app/model"
)

// MessageRepository menyimpan dan membaca utas pesan tiket di MongoDB.
// Implementasi menyusul; kontrak ini tidak menambah endpoint/field lain.
type MessageRepository interface {
	EnsureIndexes(ctx context.Context) error
	Create(ctx context.Context, message model.TicketMessage) (model.TicketMessage, error)
	List(ctx context.Context, query model.TicketMessageQuery) ([]model.TicketMessage, bool, error)
}
