package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/app/repository"
	"github.com/vyerru/lapor-kampus/helper"
)

const (
	defaultMessageLimit = 20
	maxMessageLimit     = 100
)

// MessageService mengelola utas pesan tiket. Akses dibatasi pada pemilik
// tiket dan agen yang saat ini ditugaskan; peran lain tidak otomatis boleh.
type MessageService struct {
	tickets  repository.TicketRepository
	messages repository.MessageRepository
	now      func() time.Time
}

// NewMessageService merakit service pesan tiket.
func NewMessageService(
	tickets repository.TicketRepository,
	messages repository.MessageRepository,
) *MessageService {
	return &MessageService{tickets: tickets, messages: messages, now: time.Now}
}

// List mengembalikan pesan satu tiket secara kronologis dengan keyset cursor.
func (s *MessageService) List(c *fiber.Ctx) error {
	user, ok := helper.CurrentUser(c)
	if !ok {
		return helper.Unauthorized("belum terautentikasi")
	}

	ticketID, ok := helper.ParamID(c)
	if !ok {
		return helper.NotFound("tiket tidak ditemukan")
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	if _, err := s.accessibleTicket(ctx, ticketID, user.UserID); err != nil {
		return err
	}

	limit := defaultMessageLimit
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > maxMessageLimit {
			return helper.BadRequest(fmt.Sprintf("limit harus antara 1 dan %d", maxMessageLimit))
		}
		limit = value
	}

	query := model.TicketMessageQuery{TicketID: ticketID, Limit: limit}
	if raw := c.Query("cursor"); raw != "" {
		cursor, err := helper.DecodeMessageCursor(raw)
		if err != nil {
			return helper.BadRequest("cursor tidak valid")
		}
		query.After = &cursor
	}

	messages, hasMore, err := s.messages.List(ctx, query)
	if err != nil {
		return helper.Internal(err)
	}

	meta := &model.CursorMeta{Limit: limit, HasMore: hasMore}
	if hasMore && len(messages) > 0 {
		last := messages[len(messages)-1]
		meta.NextCursor = helper.EncodeMessageCursor(last.CreatedAt, last.ID)
	}
	return helper.SuccessCursor(c, "daftar pesan tiket", messages, meta)
}

// Create menambahkan satu pesan. Tiket diverifikasi di PostgreSQL lebih dulu;
// tidak ada transaksi lintas database dengan MongoDB.
func (s *MessageService) Create(c *fiber.Ctx) error {
	user, ok := helper.CurrentUser(c)
	if !ok {
		return helper.Unauthorized("belum terautentikasi")
	}

	ticketID, ok := helper.ParamID(c)
	if !ok {
		return helper.NotFound("tiket tidak ditemukan")
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	if _, err := s.accessibleTicket(ctx, ticketID, user.UserID); err != nil {
		return err
	}

	var req model.CreateTicketMessageRequest
	if err := c.BodyParser(&req); err != nil {
		return helper.BadRequest("body JSON tidak valid")
	}
	req.Body = strings.TrimSpace(req.Body)
	for i := range req.Attachments {
		req.Attachments[i].Filename = strings.TrimSpace(req.Attachments[i].Filename)
		req.Attachments[i].URL = strings.TrimSpace(req.Attachments[i].URL)
		req.Attachments[i].MIMEType = strings.TrimSpace(req.Attachments[i].MIMEType)
	}
	if fields := helper.ValidateStruct(req); fields != nil {
		return helper.Validation(fields)
	}
	if req.Attachments == nil {
		req.Attachments = []model.Attachment{}
	}

	message := model.TicketMessage{
		TicketID:    ticketID,
		AuthorID:    user.UserID,
		Body:        req.Body,
		Attachments: req.Attachments,
		CreatedAt:   s.now().UTC(),
	}
	created, err := s.messages.Create(ctx, message)
	if err != nil {
		return helper.Internal(err)
	}

	location := fmt.Sprintf("/api/v1/tickets/%d/messages", ticketID)
	return helper.Created(c, "pesan berhasil dikirim", created, location)
}

// accessibleTicket menjawab 404 untuk tiket yang tidak ada maupun yang bukan
// milik pengguna. Respons seragam mencegah kebocoran keberadaan tiket.
func (s *MessageService) accessibleTicket(
	ctx context.Context,
	ticketID, userID int,
) (model.Ticket, error) {
	ticket, err := s.tickets.FindByID(ctx, ticketID)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return model.Ticket{}, helper.NotFound("tiket tidak ditemukan")
		}
		return model.Ticket{}, helper.Internal(err)
	}
	if ticket.RequesterID == userID {
		return ticket, nil
	}
	if ticket.AssigneeID != nil && *ticket.AssigneeID == userID {
		return ticket, nil
	}
	return model.Ticket{}, helper.NotFound("tiket tidak ditemukan")
}
