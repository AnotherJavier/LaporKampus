package model

import "time"

type User struct {
	ID        int       `json:"id"`
	Username  string    `json:"username"`
	Email     string    `json:"email"`
	Role      string    `json:"role"`
	IsActive  bool      `json:"is_active"`
	CreatedAt time.Time `json:"created_at"`
}

// UserCredential adalah representasi baris tabel users, termasuk hash password
// yang tidak boleh ikut ter-JSON-kan pada User.
type UserCredential struct {
	ID           int
	Username     string
	Email        string
	PasswordHash string
	Role         string
	IsActive     bool
	TokenVersion int
	CreatedAt    time.Time
}

// IsValidRole membatasi peran ke empat nilai yang dikenal mesin otorisasi.
func IsValidRole(role string) bool {
	switch role {
	case RoleMahasiswa, RoleAgen, RoleSupervisor, RoleAdmin:
		return true
	default:
		return false
	}
}

type CreateUserRequest struct {
	Username string `json:"username" validate:"required,min=3,max=30,username"`
	Email    string `json:"email" validate:"required,email,max=120"`
	Password string `json:"password" validate:"required,min=8,max=72,strongpassword"`
	Role     string `json:"role" validate:"omitempty,oneof=mahasiswa agen supervisor admin"`
	IsActive *bool  `json:"is_active,omitempty"`
}

type ReplaceUserRequest struct {
	Username string `json:"username" validate:"required,min=3,max=30,username"`
	Email    string `json:"email" validate:"required,email,max=120"`
	Role     string `json:"role" validate:"required,oneof=mahasiswa agen supervisor admin"`
	IsActive bool   `json:"is_active"`
}

type PatchUserRequest struct {
	Username *string `json:"username,omitempty" validate:"omitempty,min=3,max=30,username"`
	Email    *string `json:"email,omitempty" validate:"omitempty,email,max=120"`
	Role     *string `json:"role,omitempty" validate:"omitempty,oneof=mahasiswa agen supervisor admin"`
	IsActive *bool   `json:"is_active,omitempty"`
}

type AssignRoleRequest struct {
	Role string `json:"role" validate:"required,oneof=mahasiswa agen supervisor admin"`
}

// SetActiveRequest mengubah status aktif user tanpa menghapus baris.
type SetActiveRequest struct {
	IsActive *bool `json:"is_active" validate:"required"`
}
