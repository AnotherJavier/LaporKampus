package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v2"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/app/repository"
	"github.com/vyerru/lapor-kampus/helper"
)

const (
	defaultTicketLimit = 20
	maxTicketLimit     = 100
)

// Create membuat tiket baru atas nama pengguna yang login. Kode tiket
// dihasilkan DEFAULT database, due_at dihitung dari SLA kategori, dan event
// audit serta outbox ditulis dalam transaksi yang sama dengan tiket.
func (s *TicketService) Create(c *fiber.Ctx) error {
	user, ok := helper.CurrentUser(c)
	if !ok {
		return helper.Unauthorized("belum terautentikasi")
	}

	var req model.CreateTicketRequest
	if err := c.BodyParser(&req); err != nil {
		return helper.BadRequest("body JSON tidak valid")
	}
	if fields := helper.ValidateStruct(req); fields != nil {
		return helper.Validation(fields)
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	category, err := s.categories.FindByID(ctx, req.CategoryID)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return helper.Validation(map[string]string{"category_id": "kategori tidak ditemukan"})
		}
		return helper.Internal(err)
	}
	if !category.IsActive {
		return helper.Validation(map[string]string{"category_id": "kategori tidak aktif"})
	}

	priority := req.Priority
	if priority == "" {
		priority = model.PriorityNormal
	}

	now := s.now().UTC()
	ticket := model.Ticket{
		CategoryID:  req.CategoryID,
		RequesterID: user.UserID,
		Priority:    priority,
		Status:      model.TicketStatusOpen,
		Subject:     req.Subject,
		Description: req.Description,
		DueAt:       DueAt(now, category.SLAHours),
		CreatedAt:   now,
		UpdatedAt:   now,
	}

	err = s.runTx(ctx, func(tx TicketTxRepos) error {
		created, err := tx.Tickets.Create(ctx, ticket)
		if err != nil {
			return err
		}
		ticket = created

		if err := tx.Events.Create(ctx, model.TicketEvent{
			TicketID: created.ID,
			ActorID:  user.UserID,
			ToStatus: model.TicketStatusOpen,
		}); err != nil {
			return err
		}

		payload, err := ticketEventPayload(created, "ticket.created")
		if err != nil {
			return err
		}
		return tx.Outbox.Create(ctx, created.ID, "ticket.created", payload)
	})
	if err != nil {
		return helper.Internal(err)
	}

	return helper.Created(c, "tiket berhasil dibuat", ticket,
		fmt.Sprintf("/api/v1/tickets/%d", ticket.ID))
}

// List mengembalikan tiket dengan paginasi kursor. Mahasiswa selalu dibatasi
// pada tiket miliknya, apa pun filter yang dikirim.
func (s *TicketService) List(c *fiber.Ctx) error {
	user, ok := helper.CurrentUser(c)
	if !ok {
		return helper.Unauthorized("belum terautentikasi")
	}

	filter, err := parseTicketFilter(c)
	if err != nil {
		return err
	}
	if user.Role == model.RoleMahasiswa {
		requesterID := user.UserID
		filter.RequesterID = &requesterID
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	tickets, hasMore, err := s.tickets.List(ctx, filter)
	if err != nil {
		return helper.Internal(err)
	}

	meta := &model.CursorMeta{Limit: filter.Limit, HasMore: hasMore}
	if hasMore && len(tickets) > 0 {
		last := tickets[len(tickets)-1]
		meta.NextCursor = helper.EncodeCursor(last.CreatedAt, last.ID)
	}
	return helper.SuccessCursor(c, "daftar tiket", tickets, meta)
}

// Detail menampilkan satu tiket. Selain pemilik, hanya peran dengan akses baca
// menyeluruh yang boleh melihat. Tiket milik orang lain dijawab 404.
func (s *TicketService) Detail(c *fiber.Ctx) error {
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

	ticket, err := s.tickets.FindByID(ctx, ticketID)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return helper.NotFound("tiket tidak ditemukan")
		}
		return helper.Internal(err)
	}
	if user.Role == model.RoleMahasiswa && ticket.RequesterID != user.UserID {
		return helper.NotFound("tiket tidak ditemukan")
	}

	return helper.Success(c, fiber.StatusOK, "detail tiket", ticket)
}

// parseTicketFilter membaca query string daftar tiket. Query yang tidak valid
// dijawab 400 agar tidak diam-diam diabaikan.
func parseTicketFilter(c *fiber.Ctx) (model.TicketFilter, error) {
	filter := model.TicketFilter{
		Limit:  c.QueryInt("limit", defaultTicketLimit),
		Search: strings.TrimSpace(c.Query("search")),
	}
	if filter.Limit < 1 {
		filter.Limit = defaultTicketLimit
	}
	if filter.Limit > maxTicketLimit {
		filter.Limit = maxTicketLimit
	}

	if raw := c.Query("cursor"); raw != "" {
		cursor, err := helper.DecodeCursor(raw)
		if err != nil {
			return filter, helper.BadRequest("cursor tidak valid")
		}
		filter.After = &cursor
	}

	if raw := c.Query("status"); raw != "" {
		status := model.TicketStatus(strings.ToUpper(raw))
		if !validTicketStatus(status) {
			return filter, helper.BadRequest("status tidak valid")
		}
		filter.Status = &status
	}

	if raw := c.Query("priority"); raw != "" {
		priority := model.TicketPriority(strings.ToUpper(raw))
		if !validTicketPriority(priority) {
			return filter, helper.BadRequest("priority tidak valid")
		}
		filter.Priority = &priority
	}

	for _, field := range []struct {
		query  string
		target **int
	}{
		{"category_id", &filter.CategoryID},
		{"assignee_id", &filter.AssigneeID},
		{"requester_id", &filter.RequesterID},
	} {
		id, err := parsePositiveQueryInt(c, field.query)
		if err != nil {
			return filter, err
		}
		if id != nil {
			*field.target = id
		}
	}

	return filter, nil
}

func parsePositiveQueryInt(c *fiber.Ctx, name string) (*int, error) {
	raw := strings.TrimSpace(c.Query(name))
	if raw == "" {
		return nil, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < 1 {
		return nil, helper.BadRequest(name + " harus berupa angka positif")
	}
	return &value, nil
}

// ticketEventPayload menyusun isi outbox yang ringkas dan stabil. Payload
// selalu JSON valid dan tidak memuat deskripsi tiket.
func ticketEventPayload(ticket model.Ticket, event string) ([]byte, error) {
	return json.Marshal(map[string]any{
		"event":       event,
		"ticket_id":   ticket.ID,
		"code":        ticket.Code,
		"status":      ticket.Status,
		"assignee_id": ticket.AssigneeID,
		"due_at":      ticket.DueAt.UTC(),
	})
}
