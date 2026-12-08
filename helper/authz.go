package helper

import (
	"sort"

	"github.com/vyerru/lapor-kampus/app/model"
)

// PermissionSet memetakan role ke himpunan permission.
// Sumbernya tabel roles/permissions di database; dimuat sekali saat start.
type PermissionSet struct {
	byRole map[string]map[string]struct{}
}

// DefaultPermissionSet adalah matriks hak akses bawaan untuk empat peran.
// Nama permission mengikuti endpoint pada PRD; bila kelak hak akses perlu
// diubah tanpa deploy, sumbernya dapat dipindah ke tabel roles/permissions.
func DefaultPermissionSet() *PermissionSet {
	return NewPermissionSet(map[string][]string{
		model.RoleMahasiswa: {
			"ticket:create",
			"ticket:read:own",
			"ticket:close",
		},
		model.RoleAgen: {
			"ticket:create",
			"ticket:read:own",
			"ticket:read:all",
			"ticket:assign",
			"ticket:update",
		},
		model.RoleSupervisor: {
			"ticket:create",
			"ticket:read:own",
			"ticket:read:all",
			"ticket:assign",
			"ticket:update",
			"ticket:close",
			"ticket:escalate",
			"dashboard:read",
		},
		model.RoleAdmin: {
			"ticket:create",
			"ticket:close",
			"ticket:manage",
			"ticket:escalate",
			"category:manage",
			"user:manage",
			"ticket:read:own",
			"ticket:read:all",
			"ticket:assign",
			"ticket:update",
			"dashboard:read",
		},
	})
}

func NewPermissionSet(raw map[string][]string) *PermissionSet {
	byRole := make(map[string]map[string]struct{}, len(raw))
	for role, permissions := range raw {
		set := make(map[string]struct{}, len(permissions))
		for _, permission := range permissions {
			set[permission] = struct{}{}
		}
		byRole[role] = set
	}
	return &PermissionSet{byRole: byRole}
}

func (p *PermissionSet) Can(role, permission string) bool {
	if p == nil {
		return false
	}
	permissions, ok := p.byRole[role]
	if !ok {
		return false
	}
	_, granted := permissions[permission]
	return granted
}

func (p *PermissionSet) PermissionsOf(role string) []string {
	result := []string{}
	if p == nil {
		return result
	}
	for permission := range p.byRole[role] {
		result = append(result, permission)
	}
	sort.Strings(result)
	return result
}

func (p *PermissionSet) KnownRoles() []string {
	result := []string{}
	if p == nil {
		return result
	}
	for role := range p.byRole {
		result = append(result, role)
	}
	sort.Strings(result)
	return result
}

func (p *PermissionSet) IsKnownRole(role string) bool {
	if p == nil {
		return false
	}
	_, ok := p.byRole[role]
	return ok
}
