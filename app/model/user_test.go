package model

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestValidRole(t *testing.T) {
	cases := []struct {
		role string
		want bool
	}{
		{RoleMahasiswa, true},
		{RoleAgen, true},
		{RoleSupervisor, true},
		{RoleAdmin, true},
		{"mahasiswa ", false},
		{"Mahasiswa", false},
		{"guru", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := ValidRole(tc.role); got != tc.want {
			t.Errorf("ValidRole(%q) = %v, ingin %v", tc.role, got, tc.want)
		}
	}
}

func TestUserCredentialDoesNotSerializePasswordHash(t *testing.T) {
	creds := UserCredential{ID: 1, Username: "andi", Role: RoleMahasiswa}
	out, err := json.Marshal(creds)
	if err != nil {
		t.Fatalf("json.Marshal gagal: %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(out, &raw); err != nil {
		t.Fatalf("json.Unmarshal gagal: %v", err)
	}
	if _, ok := raw["password_hash"]; ok {
		t.Errorf("PasswordHash ikut ter-JSON-kan: %s", out)
	}

	user, err := json.Marshal(User{ID: 1})
	if err != nil {
		t.Fatalf("json.Marshal(User) gagal: %v", err)
	}
	if reflect.DeepEqual(string(user), string(out)) {
		t.Error("User dan UserCredential seharusnya tidak identik")
	}
}
