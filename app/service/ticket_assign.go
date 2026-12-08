package service

import (
	"errors"

	"github.com/gofiber/fiber/v2"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/app/repository"
	"github.com/vyerru/lapor-kampus/helper"
)

// Assign menugaskan tiket OPEN kepada agen, menghormati kuota tiket aktif.
// Pemeriksaan kuota dan perubahan status dilakukan repository di dalam satu
// transaksi dengan penguncian baris, sehingga dua permintaan bersamaan tidak
// dapat melewati batas.
func (s *TicketService) Assign(c *fiber.Ctx) error {
	user, ok := helper.CurrentUser(c)
	if !ok {
		return helper.Unauthorized("belum terautentikasi")
	}

	ticketID, ok := helper.ParamID(c)
	if !ok {
		return helper.NotFound("tiket tidak ditemukan")
	}

	var req model.AssignTicketRequest
	if err := c.BodyParser(&req); err != nil {
		return helper.BadRequest("body JSON tidak valid")
	}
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
	if ticket.Status != model.TicketStatusOpen {
		return helper.InvalidTransition("hanya tiket berstatus OPEN yang dapat ditugaskan")
	}

	from := model.TicketStatusOpen

	// Penerima dihitung sebelum transaksi. Agen nonaktif tidak menggagalkan
	// penugasan; repository kuota tetap penentu apakah agen ada.
	active, err := s.recipients.ActiveByIDs(ctx, []int{req.AssigneeID})
	if err != nil {
		return helper.Internal(err)
	}
	recipients := notificationRecipients(user.UserID, active)
	occurredAt := s.now().UTC()

	var updated model.Ticket
	err = s.runTx(ctx, func(tx TicketTxRepos) error {
		assigned, err := tx.Tickets.AssignWithQuota(ctx, ticketID, req.AssigneeID, s.agentMaxActive)
		if err != nil {
			return err
		}
		updated = assigned

		if err := tx.Events.Create(ctx, model.TicketEvent{
			TicketID:   ticketID,
			ActorID:    user.UserID,
			FromStatus: &from,
			ToStatus:   model.TicketStatusAssigned,
		}); err != nil {
			return err
		}

		payload, err := ticketEventPayload(assigned, model.EventTicketAssigned, user.UserID, recipients, occurredAt)
		if err != nil {
			return err
		}
		return tx.Outbox.Create(ctx, ticketID, model.EventTicketAssigned, payload)
	})
	if err != nil {
		switch {
		case errors.Is(err, repository.ErrAgentCapacity):
			return helper.AgentCapacityExceeded("agen sudah mencapai batas tiket aktif")
		case errors.Is(err, repository.ErrStateConflict):
			return helper.InvalidTransition("status tiket sudah berubah, muat ulang data")
		case errors.Is(err, repository.ErrNotFound):
			return helper.NotFound("tiket atau agen tidak ditemukan")
		default:
			return helper.Internal(err)
		}
	}

	return helper.Success(c, fiber.StatusOK, "tiket berhasil ditugaskan", updated)
}
