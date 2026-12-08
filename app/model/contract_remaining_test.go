package model_test

import (
	"testing"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/helper"
)

func TestSetActiveRequestRequiresBooleanValue(t *testing.T) {
	if fields := helper.ValidateStruct(model.SetActiveRequest{}); fields == nil {
		t.Fatal("field kosong harus invalid")
	}

	inactive := false
	if fields := helper.ValidateStruct(model.SetActiveRequest{IsActive: &inactive}); fields != nil {
		t.Fatalf("false eksplisit harus valid: %v", fields)
	}

	active := true
	if fields := helper.ValidateStruct(model.SetActiveRequest{IsActive: &active}); fields != nil {
		t.Fatalf("true eksplisit harus valid: %v", fields)
	}
}

func TestRemainingRoleContracts(t *testing.T) {
	for _, role := range []string{
		model.RoleMahasiswa,
		model.RoleAgen,
		model.RoleSupervisor,
		model.RoleAdmin,
	} {
		if fields := helper.ValidateStruct(model.AssignRoleRequest{Role: role}); fields != nil {
			t.Fatalf("role %q harus valid: %v", role, fields)
		}
	}

	if fields := helper.ValidateStruct(model.AssignRoleRequest{Role: "guru"}); fields == nil {
		t.Fatal("role di luar empat peran harus invalid")
	}
}

func TestTicketMessageAndCSATContracts(t *testing.T) {
	if fields := helper.ValidateStruct(model.CreateTicketMessageRequest{
		Body: "Halo",
		Attachments: []model.Attachment{{
			Filename: "screenshot.png",
			URL:      "https://example.invalid/screenshot.png",
			MIMEType: "image/png",
			Size:     123,
		}},
	}); fields != nil {
		t.Fatalf("pesan valid ditolak: %v", fields)
	}

	if fields := helper.ValidateStruct(model.CreateCSATRequest{Score: 5}); fields != nil {
		t.Fatalf("score 5 harus valid: %v", fields)
	}
	if fields := helper.ValidateStruct(model.CreateCSATRequest{Score: 6}); fields == nil {
		t.Fatal("score di luar 1..5 harus invalid")
	}
}
