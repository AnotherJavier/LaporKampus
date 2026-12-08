package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/hibiken/asynq"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/app/repository"
	"github.com/vyerru/lapor-kampus/helper"
)

const (
	// automaticCooldown adalah jeda minimum eskalasi otomatis per tiket.
	automaticCooldown = 24 * time.Hour
	// manualCooldown mencegah supervisor membanjiri riwayat eskalasi.
	manualCooldown = time.Hour
	// slaScanBatch membatasi satu putaran task `sla:scan` (kontrak §2).
	slaScanBatch = 100
)

var (
	// errTicketFinished terjadi bila eskalasi diminta untuk tiket yang sudah
	// RESOLVED/CLOSED; pemanggil memetakannya ke 422 INVALID_TRANSITION.
	errTicketFinished = errors.New("tiket sudah selesai")
	// errEscalationCooldown dipetakan ke 409 ESCALATION_COOLDOWN.
	errEscalationCooldown = errors.New("eskalasi masih dalam cooldown")
)

// priorityRank dipakai membandingkan prioritas agar request tidak menurunkan
// prioritas yang sudah lebih tinggi.
var priorityRank = map[model.TicketPriority]int{
	model.PriorityLow:    1,
	model.PriorityNormal: 2,
	model.PriorityHigh:   3,
	model.PriorityUrgent: 4,
}

func nextPriority(current model.TicketPriority) model.TicketPriority {
	switch current {
	case model.PriorityLow:
		return model.PriorityNormal
	case model.PriorityNormal:
		return model.PriorityHigh
	default:
		return model.PriorityUrgent
	}
}

func isActiveTicketStatus(status model.TicketStatus) bool {
	switch status {
	case model.TicketStatusOpen, model.TicketStatusAssigned,
		model.TicketStatusInProgress, model.TicketStatusWaiting:
		return true
	default:
		return false
	}
}

// EscalationService menjalankan eskalasi manual (HTTP) dan otomatis (task
// `sla:scan`). Keduanya berbagi inti yang sama agar efek satu eskalasi —
// prioritas, assignee, catatan, dan outbox — identik di kedua jalur.
type EscalationService struct {
	runTx       TicketTxRunner
	escalations repository.EscalationRepository
	recipients  repository.RecipientRepository
	now         func() time.Time
	logger      *slog.Logger
}

// NewEscalationService merakit service eskalasi. `escalations` dipakai untuk
// query pemindaian (di luar transaksi); perubahan tiket memakai repository
// transaksi dari TicketTxRunner.
func NewEscalationService(
	runTx TicketTxRunner,
	escalations repository.EscalationRepository,
	recipients repository.RecipientRepository,
	logger *slog.Logger,
) *EscalationService {
	return &EscalationService{
		runTx:       runTx,
		escalations: escalations,
		recipients:  recipients,
		now:         time.Now,
		logger:      logger,
	}
}

// escalationIntent adalah parameter yang berbeda antara jalur manual dan
// otomatis. actorID nil berarti sistem (pemantau SLA).
type escalationIntent struct {
	ticketID int
	actorID  *int
	priority *model.TicketPriority
	reason   string
	cooldown time.Duration
}

// Escalate menangani POST /tickets/:id/escalate.
func (s *EscalationService) Escalate(c *fiber.Ctx) error {
	user, ok := helper.CurrentUser(c)
	if !ok {
		return helper.Unauthorized("belum terautentikasi")
	}

	ticketID, ok := helper.ParamID(c)
	if !ok {
		return helper.NotFound("tiket tidak ditemukan")
	}

	var req model.EscalateTicketRequest
	if err := c.BodyParser(&req); err != nil {
		return helper.BadRequest("body JSON tidak valid")
	}
	req.Reason = strings.TrimSpace(req.Reason)
	if fields := helper.ValidateStruct(req); fields != nil {
		return helper.Validation(fields)
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	actorID := user.UserID
	result, err := s.escalate(ctx, escalationIntent{
		ticketID: ticketID,
		actorID:  &actorID,
		priority: req.Priority,
		reason:   req.Reason,
		cooldown: manualCooldown,
	})
	if err != nil {
		switch {
		case errors.Is(err, repository.ErrNotFound):
			return helper.NotFound("tiket tidak ditemukan")
		case errors.Is(err, errTicketFinished):
			return helper.InvalidTransition("hanya tiket aktif yang dapat dieskalasi")
		case errors.Is(err, repository.ErrStateConflict):
			return helper.InvalidTransition("prioritas tiket sudah berubah, muat ulang data")
		case errors.Is(err, errEscalationCooldown):
			return helper.EscalationCooldown("tiket baru saja dieskalasi, coba lagi nanti")
		default:
			return helper.Internal(err)
		}
	}

	return helper.Success(c, fiber.StatusOK, "tiket berhasil dieskalasi", result)
}

// HandleScan menangani task Asynq `sla:scan` yang dijalankan scheduler tiap
// menit. Satu tiket gagal tidak menghentikan batch: kegagalan dicatat dan
// scan berikutnya mencoba lagi karena baris eskalasi belum tertulis.
func (s *EscalationService) HandleScan(ctx context.Context, _ *asynq.Task) error {
	now := s.now().UTC()
	due, err := s.escalations.FindDue(ctx, now, now.Add(-automaticCooldown), slaScanBatch)
	if err != nil {
		s.logger.Error("sla_scan_gagal", slog.String("error", err.Error()))
		return err
	}

	escalated := 0
	for _, ticket := range due {
		_, err := s.escalate(ctx, escalationIntent{
			ticketID: ticket.ID,
			reason:   fmt.Sprintf("SLA terlampaui: due_at < %s", ticket.DueAt.UTC().Format(time.RFC3339)),
			cooldown: automaticCooldown,
		})
		switch {
		case err == nil:
			escalated++
		case errors.Is(err, errTicketFinished),
			errors.Is(err, errEscalationCooldown),
			errors.Is(err, repository.ErrNotFound),
			errors.Is(err, repository.ErrStateConflict):
			// Tiket berubah sejak FindDue (mis. baru dieskalasi manual atau
			// ditutup). Bukan kegagalan scan.
		default:
			s.logger.Error("sla_eskalasi_gagal",
				slog.Int("ticket_id", ticket.ID),
				slog.String("error", err.Error()))
		}
	}

	if len(due) > 0 {
		s.logger.Info("sla_scan_selesai",
			slog.Int("due", len(due)),
			slog.Int("escalated", escalated))
	}
	return nil
}

// escalate menjalankan satu eskalasi secara atomik: baca tiket, periksa
// cooldown, naikkan prioritas, pilih supervisor, catat riwayat, dan tulis
// outbox dalam satu transaksi.
func (s *EscalationService) escalate(
	ctx context.Context,
	intent escalationIntent,
) (model.EscalationResult, error) {
	occurredAt := s.now().UTC()
	var result model.EscalationResult

	err := s.runTx(ctx, func(tx TicketTxRepos) error {
		// FOR UPDATE mengunci baris tiket sehingga eskalasi paralel
		// (dua supervisor, dua worker SLA yang nyaris bersamaan) diserialkan:
		// eskalasi yang kedua menunggu commit lalu melihat cooldown dari
		// eskalasi pertama, bukan lolos karena membaca kondisi basi.
		ticket, err := tx.Tickets.FindByForUpdate(ctx, intent.ticketID)
		if err != nil {
			return err
		}
		if !isActiveTicketStatus(ticket.Status) {
			return errTicketFinished
		}

		last, err := tx.Escalations.LastEscalationAt(ctx, ticket.ID)
		if err != nil {
			return err
		}
		if last != nil && occurredAt.Sub(last.UTC()) < intent.cooldown {
			return errEscalationCooldown
		}

		// Request boleh memilih prioritas tujuan, tetapi tidak boleh menurunkan
		// prioritas saat ini (kontrak §2 butir 1).
		from := ticket.Priority
		to := nextPriority(from)
		if intent.priority != nil {
			to = *intent.priority
			if priorityRank[to] < priorityRank[from] {
				to = from
			}
		}

		// Tanpa supervisor aktif eskalasi tetap dicatat; repository melaporkan
		// ketiadaan itu sebagai ErrNotFound, bukan error.
		var supervisorID *int
		chosen, err := tx.Escalations.FindLeastLoadedSupervisor(ctx)
		if err == nil {
			supervisorID = &chosen
		} else if !errors.Is(err, repository.ErrNotFound) {
			return err
		}

		updated, err := tx.Tickets.UpdateOnEscalation(ctx, ticket.ID, from, to, supervisorID)
		if err != nil {
			return err
		}

		actorID := 0
		if intent.actorID != nil {
			actorID = *intent.actorID
		}
		// Penerima dihitung dari tiket SEBELUM reassignment: agen yang
		// pekerjaannya dieskalasi tetap diberi tahu bahwa supervisor mengambil
		// alih. Supervisor tujuan sudah tercakup dalam kelompok supervisor.
		recipients, err := s.escalationRecipients(ctx, ticket, actorID)
		if err != nil {
			return err
		}

		escalation, err := tx.Escalations.Create(ctx, model.TicketEscalation{
			TicketID:     ticket.ID,
			EscalatedBy:  intent.actorID,
			Reason:       intent.reason,
			FromPriority: from,
			ToPriority:   to,
			AssigneeID:   supervisorID,
			CreatedAt:    occurredAt,
		})
		if err != nil {
			return err
		}

		payload, err := ticketEscalationPayload(updated, actorID, from, to, recipients, occurredAt)
		if err != nil {
			return err
		}
		if err := tx.Outbox.Create(ctx, updated.ID, model.EventTicketEscalated, payload); err != nil {
			return err
		}

		result = model.EscalationResult{Ticket: updated, Escalation: escalation}
		return nil
	})
	if err != nil {
		return model.EscalationResult{}, err
	}

	return result, nil
}

// escalationRecipients mengikuti kontrak §1: assignee SEBELUM reassignment
// (agen pemegang tiket yang pekerjaannya dieskalasi) + seluruh supervisor +
// seluruh admin. Membaca tabel users saja, sehingga aman dipanggil saat
// transaksi masih memegang lock baris tiket.
func (s *EscalationService) escalationRecipients(
	ctx context.Context,
	ticket model.Ticket,
	actorID int,
) ([]int, error) {
	var assignees []int
	if ticket.AssigneeID != nil {
		assignees = []int{*ticket.AssigneeID}
	}

	activeAssignees, err := s.recipients.ActiveByIDs(ctx, assignees)
	if err != nil {
		return nil, err
	}
	supervisors, err := s.recipients.ActiveByRoles(ctx, model.RoleSupervisor)
	if err != nil {
		return nil, err
	}
	admins, err := s.recipients.ActiveByRoles(ctx, model.RoleAdmin)
	if err != nil {
		return nil, err
	}

	return notificationRecipients(actorID, activeAssignees, supervisors, admins), nil
}

// ticketEscalationPayload mengisi from/to priority, satu-satunya perbedaan
// dengan ticketEventPayload biasa; worker memakai keduanya untuk menyusun isi
// notifikasi tanpa query tambahan.
func ticketEscalationPayload(
	ticket model.Ticket,
	actorID int,
	from, to model.TicketPriority,
	recipients []int,
	occurredAt time.Time,
) ([]byte, error) {
	return json.Marshal(model.OutboxPayload{
		Event:        model.EventTicketEscalated,
		TicketID:     ticket.ID,
		TicketCode:   ticket.Code,
		ActorID:      actorID,
		RecipientIDs: recipients,
		OccurredAt:   occurredAt.UTC(),
		Status:       ticket.Status,
		Subject:      ticket.Subject,
		FromPriority: from,
		ToPriority:   to,
	})
}
