// Package repository berisi kontrak akses data dan implementasinya.
//
// Gaya modul: kontrak dan implementasi berada di paket yang sama
// (repository.go + <entitas>_repository.go), sehingga service cukup
// bergantung pada interface di sini dan dapat diuji dengan fake.
package repository

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/vyerru/lapor-kampus/app/model"
)

var (
	// ErrNotFound dikembalikan ketika data yang dicari tidak ditemukan di penyimpanan.
	ErrNotFound = errors.New("data tidak ditemukan")
	// ErrDuplicate dikembalikan ketika terjadi pelanggaran keunikan data.
	ErrDuplicate = errors.New("data sudah terdaftar")
	// ErrAgentCapacity dikembalikan ketika jumlah tiket aktif agen sudah mencapai batas kuota.
	ErrAgentCapacity = errors.New("kapasitas tiket aktif agen penuh")
	// ErrStateConflict dikembalikan ketika transisi status tiket tidak sesuai dengan status saat ini.
	ErrStateConflict = errors.New("konflik status tiket")
	// ErrLastAdmin dikembalikan ketika perubahan akan menyisakan nol admin aktif.
	ErrLastAdmin = errors.New("admin aktif terakhir tidak boleh dihapus")
)

// DBTX menyatukan eksekusi query pada *pgxpool.Pool dan pgx.Tx sehingga
// repository yang sama dapat dipakai di luar maupun di dalam transaksi.
//
// Contoh pemakaian bersama TxManager:
//
//	err := txManager.WithTx(ctx, func(tx pgx.Tx) error {
//		tickets := repository.NewTicketRepository(tx)
//		events := repository.NewTicketEventRepository(tx)
//		outbox := repository.NewTicketOutboxRepository(tx)
//		// ... operasi tulis lintas tabel dalam satu transaksi ...
//		return nil
//	})
type DBTX interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// UserRepository mendefinisikan kontrak akses data pengguna.
type UserRepository interface {
	Create(ctx context.Context, user model.UserCredential) (model.User, error)
	FindByID(ctx context.Context, id int) (model.UserCredential, error)
	FindByUsername(ctx context.Context, username string) (model.UserCredential, error)
	FindByEmail(ctx context.Context, email string) (model.UserCredential, error)
	UpdateRole(ctx context.Context, id int, role string) (model.User, error)
	SetActive(ctx context.Context, id int, isActive bool) (model.User, error)
	// UpdateGuarded mengganti field profil dan menolak perubahan yang
	// menyisakan nol admin aktif. Implementasi PostgreSQL mengunci baris admin
	// sehingga dua request paralel tidak sama-sama lolos.
	UpdateGuarded(ctx context.Context, user model.UserCredential) (model.User, error)
	// TokenVersion dipakai middleware untuk mencabut access token lama.
	TokenVersion(ctx context.Context, id int) (int, error)
	List(ctx context.Context, query model.CursorQuery) ([]model.User, bool, error)
}

// RefreshTokenRepository mendefinisikan kontrak akses data refresh token.
type RefreshTokenRepository interface {
	Create(ctx context.Context, token model.RefreshToken) error
	FindByHash(ctx context.Context, hash string) (model.RefreshToken, error)
	Revoke(ctx context.Context, id int64) error
	RevokeAllForUser(ctx context.Context, userID int) error
}

// CategoryRepository mendefinisikan kontrak akses data kategori laporan.
// Implementasi menerima DBTX melalui konstruktor NewCategoryRepository(db DBTX).
type CategoryRepository interface {
	Create(ctx context.Context, category model.Category) (model.Category, error)
	FindByID(ctx context.Context, id int) (model.Category, error)
	Update(ctx context.Context, category model.Category) (model.Category, error)
	SetActive(ctx context.Context, id int, isActive bool) (model.Category, error)
	List(ctx context.Context, query model.CursorQuery) ([]model.Category, bool, error)
}

// TicketRepository mendefinisikan kontrak akses data tiket laporan.
// Implementasi menerima DBTX melalui konstruktor NewTicketRepository(db DBTX).
type TicketRepository interface {
	// Create menyimpan tiket baru; nilai kolom code dihasilkan dari DEFAULT database.
	Create(ctx context.Context, ticket model.Ticket) (model.Ticket, error)
	FindByID(ctx context.Context, id int) (model.Ticket, error)
	// FindByForUpdate membaca tiket sambil mengunci barisnya (SELECT ... FOR
	// UPDATE). Jalur eskalasi memakainya agar dua eskalasi paralel pada tiket
	// yang sama diserialkan: yang kedua menunggu commit lalu melihat cooldown
	// dari eskalasi pertama, bukan lolos dengan pembacaan basi.
	FindByForUpdate(ctx context.Context, id int) (model.Ticket, error)
	// List mengembalikan daftar tiket terfilter beserta penanda hasMore untuk keyset pagination.
	List(ctx context.Context, filter model.TicketFilter) ([]model.Ticket, bool, error)
	AssignWithQuota(ctx context.Context, ticketID, assigneeID, maxActive int) (model.Ticket, error)
	UpdateStatus(ctx context.Context, ticketID int, from, to model.TicketStatus, resolvedAt *time.Time) (model.Ticket, error)
	// UpdateOnEscalation menerapkan efek eskalasi secara atomik: prioritas
	// berubah, dan assignee diganti ke supervisorID hanya bila assignee saat
	// ini bukan supervisor (kontrak N1 §2 butir 3). Guard fromPriority membuat
	// dua eskalasi bersamaan tidak saling menimpa; ketidakcocokan status atau
	// prioritas dilaporkan sebagai ErrStateConflict.
	UpdateOnEscalation(
		ctx context.Context,
		ticketID int,
		fromPriority, toPriority model.TicketPriority,
		supervisorID *int,
	) (model.Ticket, error)
}

// TicketEventRepository mendefinisikan kontrak pencatatan riwayat perubahan status tiket.
// Implementasi menerima DBTX melalui konstruktor NewTicketEventRepository(db DBTX).
type TicketEventRepository interface {
	Create(ctx context.Context, event model.TicketEvent) error
}

// TicketOutboxRepository mendefinisikan kontrak penyimpanan event outbox tiket.
// Implementasi menerima DBTX melalui konstruktor NewTicketOutboxRepository(db DBTX).
type TicketOutboxRepository interface {
	Create(ctx context.Context, ticketID int, event string, payload []byte) error
}
