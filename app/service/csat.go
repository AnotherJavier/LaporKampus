package service

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/app/repository"
	"github.com/vyerru/lapor-kampus/helper"
)

const codeCSATAlreadySubmitted = "CSAT_ALREADY_SUBMITTED"

// CSATService menangani pengisian survei kepuasan (CSAT) untuk tiket yang
// telah selesai ditangani (FR-12).
type CSATService struct {
	tickets repository.TicketRepository
	csat    repository.CSATRepository
	now     func() time.Time
}

// NewCSATService merakit service CSAT.
func NewCSATService(tickets repository.TicketRepository, csat repository.CSATRepository) *CSATService {
	return &CSATService{
		tickets: tickets,
		csat:    csat,
		now:     time.Now,
	}
}

// Create menerima review CSAT satu kali dari pemilik tiket berstatus RESOLVED
// atau CLOSED (POST /tickets/:id/csat).
func (s *CSATService) Create(c *fiber.Ctx) error {
	user, ok := helper.CurrentUser(c)
	if !ok {
		return helper.Unauthorized("belum terautentikasi")
	}

	ticketID, ok := helper.ParamID(c)
	if !ok {
		return helper.NotFound("tiket tidak ditemukan")
	}

	var req model.CreateCSATRequest
	if err := c.BodyParser(&req); err != nil {
		return helper.BadRequest("body JSON tidak valid")
	}
	req.Comment = strings.TrimSpace(req.Comment)
	if fields := helper.ValidateStruct(req); fields != nil {
		return helper.Validation(fields)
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

	// Anti-leak: mahasiswa lain dijawab 404 agar keberadaan tiket orang lain
	// tidak dapat ditebak; staf dengan akses baca global dijawab 403.
	if ticket.RequesterID != user.UserID {
		if user.Role == model.RoleMahasiswa {
			return helper.NotFound("tiket tidak ditemukan")
		}
		return helper.Forbidden("hanya pemilik tiket yang dapat mengisi CSAT")
	}

	if ticket.Status != model.TicketStatusResolved && ticket.Status != model.TicketStatusClosed {
		return helper.Validation(map[string]string{
			"status": "CSAT hanya dapat diisi untuk tiket berstatus RESOLVED atau CLOSED",
		})
	}

	created, err := s.csat.Create(ctx, model.CSATReview{
		TicketID:  ticketID,
		Score:     req.Score,
		Comment:   req.Comment,
		CreatedAt: s.now().UTC(),
	})
	if err != nil {
		if errors.Is(err, repository.ErrDuplicate) {
			return helper.NewError(
				fiber.StatusConflict,
				codeCSATAlreadySubmitted,
				"review CSAT untuk tiket ini sudah dikirim",
			)
		}
		return helper.Internal(err)
	}

	return helper.Created(
		c,
		"review CSAT berhasil dikirim",
		created,
		fmt.Sprintf("/api/v1/tickets/%d/csat", ticketID),
	)
}
