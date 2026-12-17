package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"desd-api/internal/db"
)

func TestRequestedSample(t *testing.T) {
	admin := db.User{Role: db.RoleAdmin, IsActive: true}
	plain := db.User{Role: db.RoleUser, IsActive: true}
	lead := db.User{Role: db.RoleEncargado, IsActive: true}
	for _, tc := range []struct {
		raw     string
		user    db.User
		percent int
		status  int
	}{
		{"", plain, 100, 0},
		{"100", plain, 100, 0},
		{"20", admin, 20, 0},
		{"20", plain, 0, http.StatusForbidden},
		{"20", lead, 0, http.StatusForbidden},
		{"0", admin, 0, http.StatusBadRequest},
		{"101", admin, 0, http.StatusBadRequest},
		{"2.5", admin, 0, http.StatusBadRequest},
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/worker", nil)
		req = req.WithContext(context.WithValue(req.Context(), ctxUserKey, &tc.user))
		rec := httptest.NewRecorder()
		percent, ok := requestedSample(rec, req, map[string]string{"sample_percent": tc.raw})
		if percent != tc.percent || ok != (tc.status == 0) || (!ok && rec.Code != tc.status) {
			t.Errorf("%q como %s: percent=%d ok=%v status=%d", tc.raw, tc.user.Role, percent, ok, rec.Code)
		}
	}
}
