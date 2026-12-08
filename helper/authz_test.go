package helper

import (
	"testing"

	"github.com/vyerru/lapor-kampus/app/model"
)

func TestPermissionSet(t *testing.T) {
	perms := NewPermissionSet(map[string][]string{
		"admin":      {"ticket.read", "ticket.assign"},
		"supervisor": {"ticket.read"},
	})

	if !perms.Can("admin", "ticket.assign") {
		t.Fatal("admin seharusnya boleh ticket.assign")
	}
	if perms.Can("supervisor", "ticket.assign") {
		t.Fatal("supervisor tidak boleh ticket.assign")
	}
	if perms.Can("mahasiswa", "ticket.read") {
		t.Fatal("role tak dikenal seharusnya ditolak")
	}

	var nilSet *PermissionSet
	if nilSet.Can("admin", "ticket.read") {
		t.Fatal("PermissionSet nil harus menolak semua")
	}
}

func TestDefaultPermissionSet(t *testing.T) {
	perms := DefaultPermissionSet()

	cases := []struct {
		role       string
		permission string
		want       bool
	}{
		{model.RoleMahasiswa, "ticket:create", true},
		{model.RoleMahasiswa, "ticket:read:all", false},
		{model.RoleMahasiswa, "ticket:close", true},
		{model.RoleAgen, "ticket:assign", true},
		{model.RoleAgen, "ticket:close", false},
		{model.RoleAgen, "category:manage", false},
		{model.RoleSupervisor, "ticket:create", true},
		{model.RoleSupervisor, "dashboard:read", true},
		{model.RoleSupervisor, "category:manage", false},
		{model.RoleAdmin, "ticket:create", true},
		{model.RoleAdmin, "ticket:manage", true},
		{model.RoleAdmin, "category:manage", true},
		{model.RoleAdmin, "user:manage", true},
		{model.RoleAdmin, "ticket:escalate", true},
		{model.RoleSupervisor, "ticket:escalate", true},
		{model.RoleAgen, "ticket:escalate", false},
		{"role-tak-dikenal", "ticket:create", false},
	}

	for _, tc := range cases {
		if got := perms.Can(tc.role, tc.permission); got != tc.want {
			t.Fatalf("Can(%q, %q) = %v, ingin %v", tc.role, tc.permission, got, tc.want)
		}
	}

	if got := len(perms.KnownRoles()); got != 4 {
		t.Fatalf("jumlah role = %d, ingin 4", got)
	}
}
