package service

import (
	"errors"
	"fmt"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/app/repository"
	"github.com/vyerru/lapor-kampus/helper"
)

// transitionKey adalah pasangan status awal dan tujuan pada mesin status.
type transitionKey struct {
	from model.TicketStatus
	to   model.TicketStatus
}

// allowedTransitions mengikuti tabel PRD §7 apa adanya. Admin tidak muncul di
// tabel itu, tetapi PRD §3 memberinya hak "Ubah status"; karena itu admin
// diperlakukan setara supervisor, bukan setara agen. WAITING_USER -> IN_PROGRESS
// tetap hanya untuk mahasiswa karena pemicunya adalah balasan pemohon.
var allowedTransitions = map[transitionKey][]string{
	{model.TicketStatusOpen, model.TicketStatusAssigned}:       {model.RoleAgen, model.RoleSupervisor, model.RoleAdmin},
	{model.TicketStatusAssigned, model.TicketStatusInProgress}: {model.RoleAgen},
	{model.TicketStatusInProgress, model.TicketStatusWaiting}:  {model.RoleAgen},
	{model.TicketStatusWaiting, model.TicketStatusInProgress}:  {model.RoleMahasiswa},
	{model.TicketStatusInProgress, model.TicketStatusResolved}: {model.RoleAgen},
	{model.TicketStatusResolved, model.TicketStatusClosed}:     {model.RoleMahasiswa, model.RoleSupervisor, model.RoleAdmin},
	{model.TicketStatusResolved, model.TicketStatusOpen}:       {model.RoleMahasiswa},
	{model.TicketStatusOpen, model.TicketStatusClosed}:         {model.RoleSupervisor, model.RoleAdmin},
	{model.TicketStatusAssigned, model.TicketStatusClosed}:     {model.RoleSupervisor, model.RoleAdmin},
}

// CanTransition adalah fungsi murni tanpa database yang memutuskan apakah
// peran tertentu boleh memindahkan tiket dari satu status ke status lain.
// Transisi di luar tabel PRD §7 ditolak dengan INVALID_TRANSITION.
func CanTransition(from, to model.TicketStatus, role string) error {
	roles, ok := allowedTransitions[transitionKey{from: from, to: to}]
	if !ok {
		return helper.InvalidTransition(fmt.Sprintf("transisi %s ke %s tidak diizinkan", from, to))
	}
	for _, allowed := range roles {
		if role == allowed {
			return nil
		}
	}
	return helper.InvalidTransition(fmt.Sprintf("peran %s tidak boleh memindahkan tiket dari %s ke %s", role, from, to))
}

// DueAt menghitung tenggat SLA dari waktu pembuatan tiket dan sla_hours
// kategori. Semua waktu disimpan dalam UTC sesuai PRD §7.
func DueAt(created time.Time, slaHours int) time.Time {
	return created.UTC().Add(time.Duration(slaHours) * time.Hour)
}

func validTicketStatus(status model.TicketStatus) bool {
	switch status {
	case model.TicketStatusOpen, model.TicketStatusAssigned, model.TicketStatusInProgress,
		model.TicketStatusWaiting, model.TicketStatusResolved, model.TicketStatusClosed:
		return true
	default:
		return false
	}
}

func validTicketPriority(priority model.TicketPriority) bool {
	switch priority {
	case model.PriorityLow, model.PriorityNormal, model.PriorityHigh, model.PriorityUrgent:
		return true
	default:
		return false
	}
}

// UpdateStatus memindahkan status tiket sesuai mesin status, lalu mencatat
// event audit dan outbox dalam transaksi yang sama.
func (s *TicketService) UpdateStatus(c *fiber.Ctx) error {
	user, ok := helper.CurrentUser(c)
	if !ok {
		return helper.Unauthorized("belum terautentikasi")
	}

	ticketID, ok := helper.ParamID(c)
	if !ok {
		return helper.NotFound("tiket tidak ditemukan")
	}

	var req model.UpdateTicketStatusRequest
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

	// Mahasiswa hanya boleh menyentuh tiket miliknya. Jawab 404 agar keberadaan
	// tiket orang lain tidak bisa ditebak.
	if user.Role == model.RoleMahasiswa && ticket.RequesterID != user.UserID {
		return helper.NotFound("tiket tidak ditemukan")
	}

	from := ticket.Status
	to := req.Status
	if err := CanTransition(from, to, user.Role); err != nil {
		return err
	}

	// resolved_at hanya berubah pada dua transisi: diisi saat tiket menjadi
	// RESOLVED, dan dikosongkan saat pemohon membuka kembali tiket. Transisi
	// lain (mis. RESOLVED -> CLOSED) harus mempertahankan waktu penyelesaian.
	resolvedAt := ticket.ResolvedAt
	occurredAt := s.now().UTC()
	switch {
	case to == model.TicketStatusResolved:
		resolvedAt = &occurredAt
	case from == model.TicketStatusResolved && to == model.TicketStatusOpen:
		resolvedAt = nil
	}

	// Penerima: requester + assignee, kecuali aktor. Assignee kosong saat tiket
	// belum pernah ditugaskan, jadi kelompoknya disusun kondisional.
	var assignees []int
	if ticket.AssigneeID != nil {
		assignees = []int{*ticket.AssigneeID}
	}
	active, err := s.recipients.ActiveByIDs(ctx, append([]int{ticket.RequesterID}, assignees...))
	if err != nil {
		return helper.Internal(err)
	}
	recipients := notificationRecipients(user.UserID, active)

	var updated model.Ticket
	err = s.runTx(ctx, func(tx TicketTxRepos) error {
		next, err := tx.Tickets.UpdateStatus(ctx, ticketID, from, to, resolvedAt)
		if err != nil {
			return err
		}
		updated = next

		if err := tx.Events.Create(ctx, model.TicketEvent{
			TicketID:   ticketID,
			ActorID:    user.UserID,
			FromStatus: &from,
			ToStatus:   to,
		}); err != nil {
			return err
		}

		payload, err := ticketEventPayload(next, model.EventTicketStatusChanged, user.UserID, recipients, occurredAt)
		if err != nil {
			return err
		}
		return tx.Outbox.Create(ctx, ticketID, model.EventTicketStatusChanged, payload)
	})
	if err != nil {
		if errors.Is(err, repository.ErrStateConflict) {
			return helper.InvalidTransition("status tiket sudah berubah, muat ulang data")
		}
		return helper.Internal(err)
	}

	return helper.Success(c, fiber.StatusOK, "status tiket diperbarui", updated)
}
