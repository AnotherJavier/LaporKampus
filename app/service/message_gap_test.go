package service

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/config"
	"github.com/vyerru/lapor-kampus/helper"
	"github.com/vyerru/lapor-kampus/route"
)

type stubMessageRecipients struct {
	byRolesFn func(ctx context.Context, roles ...string) ([]int, error)
	byIDsFn   func(ctx context.Context, ids []int) ([]int, error)
}

func (s *stubMessageRecipients) ActiveByRoles(ctx context.Context, roles ...string) ([]int, error) {
	if s.byRolesFn != nil {
		return s.byRolesFn(ctx, roles...)
	}
	return nil, nil
}

func (s *stubMessageRecipients) ActiveByIDs(ctx context.Context, ids []int) ([]int, error) {
	if s.byIDsFn != nil {
		return s.byIDsFn(ctx, ids)
	}
	return ids, nil
}

func TestCreateMessage_OutboxRoutingAndDegradation(t *testing.T) {
	t.Run("tiket tanpa assignee fallback notifikasi ke supervisor aktif", func(t *testing.T) {
		f := newMessageFixture(t)
		recipients := &stubMessageRecipients{
			byRolesFn: func(_ context.Context, roles ...string) ([]int, error) {
				if len(roles) != 1 || roles[0] != model.RoleSupervisor {
					t.Fatalf("roles = %v, ingin [supervisor]", roles)
				}
				return []int{21, 22}, nil
			},
		}
		logger := slog.New(slog.NewTextHandler(io.Discard, nil))
		svc := NewMessageService(f.tickets, f.messages, recipients, f.outbox, logger)
		svc.now = func() time.Time { return f.now }

		app := config.NewApp(logger, route.Dependencies{})
		app.Post("/tickets/:id/messages", func(c *fiber.Ctx) error {
			c.Locals(helper.LocalsAuthUser, f.user)
			return c.Next()
		}, svc.Create)
		f.app = app

		f.tickets.findByIDFn = func(_ context.Context, id int) (model.Ticket, error) {
			return model.Ticket{
				ID: id, Code: "TKT-0005", RequesterID: 7, AssigneeID: nil,
				Status: model.TicketStatusOpen, Subject: "Butuh bantuan",
			}, nil
		}

		resp := f.request(t, http.MethodPost, "/tickets/5/messages", `{"body":"halo supervisor"}`)
		f.expectStatus(resp, http.StatusCreated)
		if len(f.outbox.entries) != 1 {
			t.Fatalf("outbox entries = %d, ingin 1", len(f.outbox.entries))
		}
	})

	t.Run("pesan dari assignee mengirim outbox ke requester", func(t *testing.T) {
		f := newMessageFixture(t)
		var capturedIDs []int
		recipients := &stubMessageRecipients{
			byIDsFn: func(_ context.Context, ids []int) ([]int, error) {
				capturedIDs = ids
				return ids, nil
			},
		}
		logger := slog.New(slog.NewTextHandler(io.Discard, nil))
		svc := NewMessageService(f.tickets, f.messages, recipients, f.outbox, logger)
		svc.now = func() time.Time { return f.now }

		app := config.NewApp(logger, route.Dependencies{})
		app.Post("/tickets/:id/messages", func(c *fiber.Ctx) error {
			c.Locals(helper.LocalsAuthUser, model.AuthUser{UserID: 4, Role: model.RoleAgen})
			return c.Next()
		}, svc.Create)
		f.app = app

		resp := f.request(t, http.MethodPost, "/tickets/5/messages", `{"body":"sudah kami tindak lanjuti"}`)
		f.expectStatus(resp, http.StatusCreated)
		if len(capturedIDs) != 1 || capturedIDs[0] != 7 || len(f.outbox.entries) != 1 {
			t.Fatalf("target ids = %v, outbox = %d; ingin [7] dan 1", capturedIDs, len(f.outbox.entries))
		}
	})

	t.Run("kegagalan outbox dan recipient lookup tidak membatalkan 201 Created", func(t *testing.T) {
		f := newMessageFixture(t)
		recipients := &stubMessageRecipients{
			byIDsFn: func(_ context.Context, ids []int) ([]int, error) {
				return ids, nil
			},
		}
		f.outbox.err = errors.New("outbox insert error")

		logger := slog.New(slog.NewTextHandler(io.Discard, nil))
		svc := NewMessageService(f.tickets, f.messages, recipients, f.outbox, logger)
		app := config.NewApp(logger, route.Dependencies{})
		app.Post("/tickets/:id/messages", func(c *fiber.Ctx) error {
			c.Locals(helper.LocalsAuthUser, f.user)
			return c.Next()
		}, svc.Create)
		f.app = app

		resp := f.request(t, http.MethodPost, "/tickets/5/messages", `{"body":"pesan tetap tersimpan"}`)
		f.expectStatus(resp, http.StatusCreated)

		// ActiveByIDs error juga dicatat tanpa gagal
		recipients.byIDsFn = func(context.Context, []int) ([]int, error) {
			return nil, errors.New("recipient query error")
		}
		resp2 := f.request(t, http.MethodPost, "/tickets/5/messages", `{"body":"pesan kedua tetap tersimpan"}`)
		f.expectStatus(resp2, http.StatusCreated)
	})
}

func TestMessageService_AuthParamAndRepoErrors(t *testing.T) {
	f := newMessageFixture(t)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	unauthSvc := NewMessageService(f.tickets, f.messages, &stubMessageRecipients{}, f.outbox, logger)

	f.app.Get("/unauth/tickets/:id/messages", unauthSvc.List)
	f.app.Post("/unauth/tickets/:id/messages", unauthSvc.Create)

	f.expectStatus(f.request(t, http.MethodGet, "/unauth/tickets/5/messages", ""), http.StatusUnauthorized)
	f.expectStatus(f.request(t, http.MethodPost, "/unauth/tickets/5/messages", `{"body":"tes"}`), http.StatusUnauthorized)

	// ID tiket tidak valid -> 404
	f.expectStatus(f.request(t, http.MethodGet, "/tickets/abc/messages", ""), http.StatusNotFound)
	f.expectStatus(f.request(t, http.MethodPost, "/tickets/abc/messages", `{"body":"tes"}`), http.StatusNotFound)

	// Error internal repository tiket -> 500
	f.tickets.findByIDFn = func(context.Context, int) (model.Ticket, error) {
		return model.Ticket{}, errors.New("postgres down")
	}
	f.expectStatus(f.request(t, http.MethodGet, "/tickets/5/messages", ""), http.StatusInternalServerError)

	// Error internal repository message -> 500
	f.tickets.findByIDFn = func(_ context.Context, id int) (model.Ticket, error) {
		return model.Ticket{ID: id, RequesterID: 7}, nil
	}
	f.messages.listFn = func(context.Context, model.TicketMessageQuery) ([]model.TicketMessage, bool, error) {
		return nil, false, errors.New("mongo down")
	}
	f.messages.createFn = func(context.Context, model.TicketMessage) (model.TicketMessage, error) {
		return model.TicketMessage{}, errors.New("mongo write down")
	}
	f.expectStatus(f.request(t, http.MethodGet, "/tickets/5/messages", ""), http.StatusInternalServerError)
	f.expectStatus(f.request(t, http.MethodPost, "/tickets/5/messages", `{"body":"tes"}`), http.StatusInternalServerError)
}
