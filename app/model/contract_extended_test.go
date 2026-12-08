package model_test

import (
	"testing"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/helper"
)

func TestEscalateTicketRequestContract(t *testing.T) {
	valid := helper.ValidateStruct(model.EscalateTicketRequest{
		Reason: "Tidak ada respons lebih dari 24 jam",
	})
	if valid != nil {
		t.Fatalf("eskalasi valid ditolak: %v", valid)
	}

	if fields := helper.ValidateStruct(model.EscalateTicketRequest{Reason: "pendek"}); fields == nil {
		t.Fatal("reason kurang dari 10 karakter harus invalid")
	}

	priority := model.PriorityUrgent
	if fields := helper.ValidateStruct(model.EscalateTicketRequest{
		Reason:   "Tidak ada respons lebih dari 24 jam",
		Priority: &priority,
	}); fields != nil {
		t.Fatalf("prioritas URGENT harus valid: %v", fields)
	}

	invalid := model.TicketPriority("KRITIS")
	if fields := helper.ValidateStruct(model.EscalateTicketRequest{
		Reason:   "Tidak ada respons lebih dari 24 jam",
		Priority: &invalid,
	}); fields == nil {
		t.Fatal("prioritas di luar empat nilai harus invalid")
	}
}

func TestNotificationContracts(t *testing.T) {
	if model.TaskSendNotification == "" || model.TaskScanSLA == "" {
		t.Fatal("nama task tidak boleh kosong")
	}
	if model.EventTicketEscalated != "ticket.escalated" {
		t.Fatalf("event eskalasi = %q", model.EventTicketEscalated)
	}

	notification := model.Notification{
		ID:       1,
		OutboxID: 2,
		UserID:   3,
		Type:     model.EventTicketAssigned,
		Title:    "Tiket ditugaskan",
		Body:     "Tiket TKT-00000001 ditugaskan kepada Anda.",
	}
	if notification.OutboxID == 0 || notification.UserID == 0 {
		t.Fatal("field wajib notifikasi tidak boleh nol")
	}
}
