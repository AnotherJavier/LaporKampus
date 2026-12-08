package service_test

import (
	"github.com/vyerru/lapor-kampus/app/service"
	"github.com/vyerru/lapor-kampus/route"
)

// Pastikan service tiket dan kategori memenuhi kontrak route yang sudah
// dibekukan di F1a, sehingga wiring di main tidak menemukan kejutan.
var (
	_ route.TicketHandler       = (*service.TicketService)(nil)
	_ route.CategoryHandler     = (*service.CategoryService)(nil)
	_ route.UserHandler         = (*service.UserService)(nil)
	_ route.MessageHandler      = (*service.MessageService)(nil)
	_ route.NotificationHandler = (*service.NotificationService)(nil)
)
