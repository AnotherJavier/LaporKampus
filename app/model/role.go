package model

// Peran autentikasi sesuai PRD bagian 3.
const (
	RoleMahasiswa  = "mahasiswa"
	RoleAgen       = "agen"
	RoleSupervisor = "supervisor"
	RoleAdmin      = "admin"
)

// ValidRole melaporkan apakah nilai merupakan salah satu dari empat peran.
func ValidRole(role string) bool {
	switch role {
	case RoleMahasiswa, RoleAgen, RoleSupervisor, RoleAdmin:
		return true
	default:
		return false
	}
}
