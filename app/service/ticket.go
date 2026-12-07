package service

import (
	"time"

	"github.com/vyerru/lapor-kampus/app/repository"
)

// TicketService adalah satu-satunya tipe service domain tiket. Struct dan
// konstruktornya dibekukan lebih dulu (F1c) supaya fitur tiket inti, penugasan,
// dan mesin status dapat dikerjakan bersamaan tanpa membuat tipe sendiri-sendiri.
//
// Method handler dipisah per file sesuai pemilik fitur:
//
//	ticket_query.go   List, Create, Detail   (Javier)
//	ticket_assign.go  Assign                 (Pablo)
//	ticket_status.go  UpdateStatus           (Irshad)
//
// Kelima method tersebut bersama-sama memenuhi route.TicketHandler. Sampai
// semuanya ada, service ini belum dipasang di route sehingga build tetap hijau.
type TicketService struct {
	tx             *repository.TxManager
	categories     repository.CategoryRepository
	tickets        repository.TicketRepository
	events         repository.TicketEventRepository
	outbox         repository.TicketOutboxRepository
	agentMaxActive int
	now            func() time.Time
}

// NewTicketService merakit service tiket. agentMaxActive berasal dari
// config.LoadTicketConfig().AgentMaxActiveTickets; service tidak mengimpor
// paket config agar tetap berada di lapisan service.
func NewTicketService(
	tx *repository.TxManager,
	categories repository.CategoryRepository,
	tickets repository.TicketRepository,
	events repository.TicketEventRepository,
	outbox repository.TicketOutboxRepository,
	agentMaxActive int,
) *TicketService {
	return &TicketService{
		tx:             tx,
		categories:     categories,
		tickets:        tickets,
		events:         events,
		outbox:         outbox,
		agentMaxActive: agentMaxActive,
		now:            time.Now,
	}
}
