package service

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/vyerru/lapor-kampus/app/model"
	"github.com/vyerru/lapor-kampus/app/repository"
	"github.com/vyerru/lapor-kampus/helper"
)

type categoryListBody struct {
	Success bool             `json:"success"`
	Data    []model.Category `json:"data"`
	Meta    model.CursorMeta `json:"meta"`
}

func TestCategoryListBerhasil(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleAdmin}

	newer := f.now
	older := f.now.Add(-1 * time.Hour)
	var captured model.CursorQuery
	f.categories.listFn = func(_ context.Context, query model.CursorQuery) ([]model.Category, bool, error) {
		captured = query
		return []model.Category{
			{ID: 2, Name: "Akademik", CreatedAt: newer},
			{ID: 1, Name: "Umum", CreatedAt: older},
		}, true, nil
	}

	cursor := helper.EncodeCursor(f.now.Add(-2*time.Hour), 9)
	resp := f.request(http.MethodGet, "/categories?limit=5&is_active=true&cursor="+cursor, "")
	f.expectStatus(resp, http.StatusOK)

	if captured.Limit != 5 {
		t.Fatalf("limit = %d, ingin 5", captured.Limit)
	}
	if captured.IsActive == nil || !*captured.IsActive {
		t.Fatalf("is_active = %v, ingin true", captured.IsActive)
	}
	if captured.After == nil || captured.After.ID != 9 {
		t.Fatalf("cursor = %+v", captured.After)
	}

	body := decodeBody[categoryListBody](t, resp)
	if !body.Meta.HasMore || body.Meta.Limit != 5 {
		t.Fatalf("meta = %+v", body.Meta)
	}
	want := helper.EncodeCursor(older, 1)
	if body.Meta.NextCursor != want {
		t.Fatalf("next_cursor = %q, ingin %q", body.Meta.NextCursor, want)
	}
}

func TestCategoryListTanpaHalamanBerikutnya(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleAdmin}
	f.categories.listFn = func(_ context.Context, _ model.CursorQuery) ([]model.Category, bool, error) {
		return []model.Category{{ID: 1, Name: "Umum"}}, false, nil
	}

	resp := f.request(http.MethodGet, "/categories", "")
	f.expectStatus(resp, http.StatusOK)
	body := decodeBody[categoryListBody](t, resp)
	if body.Meta.HasMore || body.Meta.NextCursor != "" {
		t.Fatalf("meta = %+v, ingin tanpa next_cursor", body.Meta)
	}
}

func TestCategoryListGagalBaca(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleAdmin}
	f.categories.listFn = func(_ context.Context, _ model.CursorQuery) ([]model.Category, bool, error) {
		return nil, false, errors.New("database mati")
	}

	resp := f.request(http.MethodGet, "/categories", "")
	f.expectStatus(resp, http.StatusInternalServerError)
}

func TestCategoryListCursorTidakValid(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleAdmin}

	resp := f.request(http.MethodGet, "/categories?cursor=bukan-cursor", "")
	f.expectStatus(resp, http.StatusBadRequest)
}

func TestCategoryListIsActiveTidakValid(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleAdmin}

	resp := f.request(http.MethodGet, "/categories?is_active=mungkin", "")
	f.expectStatus(resp, http.StatusBadRequest)
}

func TestCategoryCreateBerhasil(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleAdmin}

	var stored model.Category
	f.categories.createFn = func(_ context.Context, category model.Category) (model.Category, error) {
		stored = category
		category.ID = 4
		category.CreatedAt = f.now
		return category, nil
	}

	resp := f.request(http.MethodPost, "/categories",
		`{"name":"Akademik","description":"Masalah akademik","sla_hours":24}`)
	f.expectStatus(resp, http.StatusCreated)
	if got := resp.Header.Get("Location"); got != "/api/v1/categories/4" {
		t.Fatalf("Location = %q", got)
	}

	body := decodeBody[ticketSuccess[model.Category]](t, resp)
	if body.Data.ID != 4 || body.Data.Name != "Akademik" {
		t.Fatalf("data = %+v", body.Data)
	}
	if stored.SLAHours != 24 || !stored.IsActive {
		t.Fatalf("kategori tersimpan = %+v", stored)
	}
}

func TestCategoryCreateDuplikat(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleAdmin}
	f.categories.createFn = func(_ context.Context, _ model.Category) (model.Category, error) {
		return model.Category{}, repository.ErrDuplicate
	}

	resp := f.request(http.MethodPost, "/categories", `{"name":"Akademik","sla_hours":24}`)
	f.expectStatus(resp, http.StatusConflict)
	body := decodeBody[model.ErrorResponse](t, resp)
	if body.Code != helper.CodeConflict {
		t.Fatalf("code = %q, ingin %q", body.Code, helper.CodeConflict)
	}
}

func TestCategoryCreateGagalSimpan(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleAdmin}
	f.categories.createFn = func(_ context.Context, _ model.Category) (model.Category, error) {
		return model.Category{}, errors.New("koneksi putus")
	}

	resp := f.request(http.MethodPost, "/categories", `{"name":"Akademik","sla_hours":24}`)
	f.expectStatus(resp, http.StatusInternalServerError)
}

func TestCategoryCreateValidasi(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleAdmin}

	resp := f.request(http.MethodPost, "/categories", `{"name":"A","sla_hours":0}`)
	f.expectStatus(resp, http.StatusUnprocessableEntity)
	body := decodeBody[model.ErrorResponse](t, resp)
	if body.Code != helper.CodeValidation {
		t.Fatalf("code = %q, ingin %q", body.Code, helper.CodeValidation)
	}
}

func TestCategoryCreateBodyRusak(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleAdmin}

	resp := f.request(http.MethodPost, "/categories", `{`)
	f.expectStatus(resp, http.StatusBadRequest)
}

func TestCategoryUpdateBerhasil(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleAdmin}

	var stored model.Category
	f.categories.updateFn = func(_ context.Context, category model.Category) (model.Category, error) {
		stored = category
		return category, nil
	}

	resp := f.request(http.MethodPut, "/categories/3",
		`{"name":"Akademik Baru","description":"Diperbarui","sla_hours":12,"is_active":false}`)
	f.expectStatus(resp, http.StatusOK)

	body := decodeBody[ticketSuccess[model.Category]](t, resp)
	if body.Data.Name != "Akademik Baru" || body.Data.IsActive {
		t.Fatalf("data = %+v", body.Data)
	}
	if stored.ID != 3 || stored.SLAHours != 12 || stored.IsActive {
		t.Fatalf("kategori tersimpan = %+v", stored)
	}
}

func TestCategoryUpdateTidakAda(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleAdmin}
	f.categories.updateFn = func(_ context.Context, _ model.Category) (model.Category, error) {
		return model.Category{}, repository.ErrNotFound
	}

	resp := f.request(http.MethodPut, "/categories/3",
		`{"name":"Akademik","sla_hours":24,"is_active":true}`)
	f.expectStatus(resp, http.StatusNotFound)
}

func TestCategoryUpdateDuplikat(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleAdmin}
	f.categories.updateFn = func(_ context.Context, _ model.Category) (model.Category, error) {
		return model.Category{}, repository.ErrDuplicate
	}

	resp := f.request(http.MethodPut, "/categories/3", `{"name":"Akademik","sla_hours":24}`)
	f.expectStatus(resp, http.StatusConflict)
}

func TestCategoryUpdateGagalSimpan(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleAdmin}
	f.categories.updateFn = func(_ context.Context, _ model.Category) (model.Category, error) {
		return model.Category{}, errors.New("koneksi putus")
	}

	resp := f.request(http.MethodPut, "/categories/3", `{"name":"Akademik","sla_hours":24}`)
	f.expectStatus(resp, http.StatusInternalServerError)
}

func TestCategoryUpdateIDTidakValid(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleAdmin}

	resp := f.request(http.MethodPut, "/categories/abc", `{"name":"Akademik","sla_hours":24}`)
	f.expectStatus(resp, http.StatusNotFound)
}

func TestCategoryUpdateValidasi(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleAdmin}

	resp := f.request(http.MethodPut, "/categories/3", `{"name":"A","sla_hours":0}`)
	f.expectStatus(resp, http.StatusUnprocessableEntity)
}

func TestCategoryUpdateBodyRusak(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleAdmin}

	resp := f.request(http.MethodPut, "/categories/3", `{`)
	f.expectStatus(resp, http.StatusBadRequest)
}

func TestCategoryPatchBerhasil(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleAdmin}

	existing := model.Category{
		ID: 3, Name: "Akademik", Description: "lama", SLAHours: 24,
		IsActive: true, CreatedAt: f.now,
	}
	f.categories.findByIDFn = func(_ context.Context, id int) (model.Category, error) {
		if id != 3 {
			t.Fatalf("FindByID id = %d, ingin 3", id)
		}
		return existing, nil
	}
	var stored model.Category
	f.categories.updateFn = func(_ context.Context, category model.Category) (model.Category, error) {
		stored = category
		return category, nil
	}

	resp := f.request(http.MethodPatch, "/categories/3", `{"name":"Akademik Baru","sla_hours":12}`)
	f.expectStatus(resp, http.StatusOK)

	body := decodeBody[ticketSuccess[model.Category]](t, resp)
	if body.Data.Name != "Akademik Baru" || body.Data.SLAHours != 12 {
		t.Fatalf("data = %+v", body.Data)
	}
	if stored.Description != "lama" || !stored.IsActive {
		t.Fatalf("field yang tidak dikirim berubah: %+v", stored)
	}
}

func TestCategoryPatchTidakAda(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleAdmin}

	resp := f.request(http.MethodPatch, "/categories/3", `{"name":"Akademik Baru"}`)
	f.expectStatus(resp, http.StatusNotFound)
}

func TestCategoryPatchFindGagal(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleAdmin}
	f.categories.findByIDFn = func(_ context.Context, _ int) (model.Category, error) {
		return model.Category{}, errors.New("database mati")
	}

	resp := f.request(http.MethodPatch, "/categories/3", `{"name":"Akademik Baru"}`)
	f.expectStatus(resp, http.StatusInternalServerError)
}

func TestCategoryPatchDuplikat(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleAdmin}
	f.categories.findByIDFn = func(_ context.Context, id int) (model.Category, error) {
		return model.Category{ID: id, Name: "Akademik", SLAHours: 24, IsActive: true}, nil
	}
	f.categories.updateFn = func(_ context.Context, _ model.Category) (model.Category, error) {
		return model.Category{}, repository.ErrDuplicate
	}

	resp := f.request(http.MethodPatch, "/categories/3", `{"name":"Umum"}`)
	f.expectStatus(resp, http.StatusConflict)
}

func TestCategoryPatchGagalSimpan(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleAdmin}
	f.categories.findByIDFn = func(_ context.Context, id int) (model.Category, error) {
		return model.Category{ID: id, Name: "Akademik", SLAHours: 24, IsActive: true}, nil
	}
	f.categories.updateFn = func(_ context.Context, _ model.Category) (model.Category, error) {
		return model.Category{}, errors.New("koneksi putus")
	}

	resp := f.request(http.MethodPatch, "/categories/3", `{"name":"Umum"}`)
	f.expectStatus(resp, http.StatusInternalServerError)
}

func TestCategoryPatchIDTidakValid(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleAdmin}

	resp := f.request(http.MethodPatch, "/categories/abc", `{"name":"Umum"}`)
	f.expectStatus(resp, http.StatusNotFound)
}

func TestCategoryPatchValidasi(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleAdmin}

	resp := f.request(http.MethodPatch, "/categories/3", `{"name":"A"}`)
	f.expectStatus(resp, http.StatusUnprocessableEntity)
}

func TestCategoryPatchBodyRusak(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleAdmin}

	resp := f.request(http.MethodPatch, "/categories/3", `{`)
	f.expectStatus(resp, http.StatusBadRequest)
}

func TestCategoryDeleteBerhasil(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleAdmin}

	var gotID int
	var gotActive bool
	f.categories.setActiveFn = func(_ context.Context, id int, isActive bool) (model.Category, error) {
		gotID, gotActive = id, isActive
		return model.Category{ID: id, IsActive: isActive}, nil
	}

	resp := f.request(http.MethodDelete, "/categories/3", "")
	f.expectStatus(resp, http.StatusNoContent)
	if gotID != 3 || gotActive {
		t.Fatalf("SetActive(%d, %t), ingin (3, false)", gotID, gotActive)
	}
}

func TestCategoryDeleteTidakAda(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleAdmin}

	resp := f.request(http.MethodDelete, "/categories/3", "")
	f.expectStatus(resp, http.StatusNotFound)
}

func TestCategoryDeleteGagal(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleAdmin}
	f.categories.setActiveFn = func(_ context.Context, _ int, _ bool) (model.Category, error) {
		return model.Category{}, errors.New("koneksi putus")
	}

	resp := f.request(http.MethodDelete, "/categories/3", "")
	f.expectStatus(resp, http.StatusInternalServerError)
}

func TestCategoryDeleteIDTidakValid(t *testing.T) {
	f := newTicketFixture(t)
	f.user = model.AuthUser{UserID: 1, Role: model.RoleAdmin}

	resp := f.request(http.MethodDelete, "/categories/abc", "")
	f.expectStatus(resp, http.StatusNotFound)
}
