package service_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/vyerru/lapor-kampus/app/model"
)

func TestUserServiceGetAndReplace(t *testing.T) {
	f := newUserFixture(t)
	actor := f.seed(t, "admin.utama", model.RoleAdmin, true)
	target := f.seed(t, "agen.target", model.RoleAgen, true)
	token := f.token(t, actor.ID)

	// Get sukses (200)
	resp := f.request(t, http.MethodGet, "/users/"+itoa(target.ID), "", token)
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		t.Fatalf("Get status = %d, ingin 200", resp.StatusCode)
	}
	got := decode[successBody[model.User]](t, resp)
	if got.Data.ID != target.ID || got.Data.Username != "agen.target" {
		t.Fatalf("Get data = %+v, tidak sesuai", got.Data)
	}

	// Get ID tidak valid -> 400
	resp = f.request(t, http.MethodGet, "/users/abc", "", token)
	if resp.StatusCode != http.StatusBadRequest {
		_ = resp.Body.Close()
		t.Fatalf("Get invalid id status = %d, ingin 400", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// Replace (PUT) sukses
	resp = f.request(t, http.MethodPut, "/users/"+itoa(target.ID),
		`{"username":"  spv.baru  ","email":"spv.baru@example.com","role":"supervisor","is_active":false}`,
		token)
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		t.Fatalf("Replace status = %d, ingin 200", resp.StatusCode)
	}
	replaced := decode[successBody[model.User]](t, resp)
	if replaced.Data.Username != "spv.baru" || replaced.Data.Role != model.RoleSupervisor || replaced.Data.IsActive {
		t.Fatalf("Replace data = %+v, tidak sesuai", replaced.Data)
	}

	// Replace error cases: invalid ID (400), bad JSON (400), validation (422), not found (404), duplicate (409)
	for _, tc := range []struct {
		path string
		body string
		want int
	}{
		{"/users/abc", `{"username":"u","email":"u@example.com","role":"agen","is_active":true}`, http.StatusBadRequest},
		{"/users/" + itoa(target.ID), `{"username":`, http.StatusBadRequest},
		{"/users/" + itoa(target.ID), `{"username":"ab","email":"salah","role":"tamu","is_active":true}`, http.StatusUnprocessableEntity},
		{"/users/99999", `{"username":"baru.ok","email":"baru.ok@example.com","role":"agen","is_active":true}`, http.StatusNotFound},
		{"/users/" + itoa(target.ID), `{"username":"admin.utama","email":"spv.baru@example.com","role":"supervisor","is_active":false}`, http.StatusConflict},
	} {
		r := f.request(t, http.MethodPut, tc.path, tc.body, token)
		if r.StatusCode != tc.want {
			_ = r.Body.Close()
			t.Fatalf("PUT %s status = %d, ingin %d", tc.path, r.StatusCode, tc.want)
		}
		_ = r.Body.Close()
	}
}

func TestUserServicePatchAndEndpointValidation(t *testing.T) {
	f := newUserFixture(t)
	actor := f.seed(t, "admin.utama", model.RoleAdmin, true)
	target := f.seed(t, "mhs.nonaktif", model.RoleMahasiswa, false)
	token := f.token(t, actor.ID)

	// Patch semua field sekaligus + aktivasi ulang user
	resp := f.request(t, http.MethodPatch, "/users/"+itoa(target.ID),
		`{"username":"  agen.aktif  ","email":"agen.aktif@example.com","role":"agen","is_active":true}`,
		token)
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		t.Fatalf("Patch status = %d, ingin 200", resp.StatusCode)
	}
	patched := decode[successBody[model.User]](t, resp)
	if patched.Data.Username != "agen.aktif" || patched.Data.Role != model.RoleAgen || !patched.Data.IsActive {
		t.Fatalf("Patch data = %+v, tidak sesuai", patched.Data)
	}

	// Patch error & validasi endpoint Create / AssignRole / SetActive
	for _, tc := range []struct {
		method string
		path   string
		body   string
		want   int
	}{
		{http.MethodPost, "/users", `{"username":`, http.StatusBadRequest},
		{http.MethodPatch, "/users/abc", `{"username":"x"}`, http.StatusBadRequest},
		{http.MethodPatch, "/users/" + itoa(target.ID), `{"username":`, http.StatusBadRequest},
		{http.MethodPatch, "/users/abc/role", `{"role":"agen"}`, http.StatusBadRequest},
		{http.MethodPatch, "/users/" + itoa(target.ID) + "/role", `{"role":`, http.StatusBadRequest},
		{http.MethodPatch, "/users/" + itoa(target.ID) + "/role", `{"role":"tamu"}`, http.StatusUnprocessableEntity},
		{http.MethodPatch, "/users/abc/active", `{"is_active":true}`, http.StatusBadRequest},
		{http.MethodPatch, "/users/" + itoa(target.ID) + "/active", `{"is_active":`, http.StatusBadRequest},
		{http.MethodPatch, "/users/" + itoa(target.ID) + "/active", `{}`, http.StatusUnprocessableEntity},
	} {
		r := f.request(t, tc.method, tc.path, tc.body, token)
		if r.StatusCode != tc.want {
			_ = r.Body.Close()
			t.Fatalf("%s %s status = %d, ingin %d", tc.method, tc.path, r.StatusCode, tc.want)
		}
		_ = r.Body.Close()
	}

	if _, err := f.users.FindByID(context.Background(), target.ID); err != nil {
		t.Fatalf("FindByID gagal: %v", err)
	}
}
