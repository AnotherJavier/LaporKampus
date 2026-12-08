package service

import (
	"context"
	"time"

	"github.com/vyerru/lapor-kampus/app/repository"
)

// TicketTxRepos mengelompokkan repository yang terikat pada satu transaksi
// database, sehingga service dapat menulis tiket, event audit, dan outbox
// secara atomik tanpa menyentuh pgx.Tx.
type TicketTxRepos struct {
	Tickets     repository.TicketRepository
	Events      repository.TicketEventRepository
	Outbox      repository.TicketOutboxRepository
	Escalations repository.EscalationRepository
}

// TicketTxRunner menjalankan fn di dalam satu transaksi. Implementasi nyata
// dirakit di main (composition root); unit test memakai runner palsu yang
// langsung memanggil fn dengan repository fake.
type TicketTxRunner func(ctx context.Context, fn func(TicketTxRepos) error) error

// TicketService adalah satu-satunya tipe service domain tiket. Method handler
// dipisah per tanggung jawab agar tiap file tetap kecil:
//
//	ticket_query.go   List, Create, Detail
//	ticket_assign.go  Assign
//	ticket_status.go  UpdateStatus
//
// Kelima method tersebut bersama-sama memenuhi route.TicketHandler; pemasangan
// ke route dan perakitan transaksi nyata dilakukan pada blok wiring M2-6.
type TicketService struct {
	runTx          TicketTxRunner
	categories     repository.CategoryRepository
	tickets        repository.TicketRepository
	recipients     repository.RecipientRepository
	agentMaxActive int
	now            func() time.Time
}

// NewTicketService merakit service tiket. agentMaxActive berasal dari
// config.LoadTicketConfig().AgentMaxActiveTickets; service tidak mengimpor
// paket config agar tetap berada di lapisan service.
func NewTicketService(
	runTx TicketTxRunner,
	categories repository.CategoryRepository,
	tickets repository.TicketRepository,
	recipients repository.RecipientRepository,
	agentMaxActive int,
) *TicketService {
	return &TicketService{
		runTx:          runTx,
		categories:     categories,
		tickets:        tickets,
		recipients:     recipients,
		agentMaxActive: agentMaxActive,
		now:            time.Now,
	}
}
