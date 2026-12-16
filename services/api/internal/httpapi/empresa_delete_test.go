package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"desd-api/internal/config"
	"desd-api/internal/db"
)

type deleteStore struct {
	bulkStore
	found bool
	err   error
}

func (s *deleteStore) DeleteEmpresa(context.Context, int) (bool, error) { return s.found, s.err }

func TestDeleteEmpresaStatus(t *testing.T) {
	cases := []struct {
		name  string
		found bool
		err   error
		want  int
	}{
		{"deleted", true, nil, http.StatusNoContent},
		{"missing", false, nil, http.StatusNotFound},
		{"default", false, db.ErrEmpresaDefault, http.StatusConflict},
		{"with results", false, db.ErrEmpresaHasResults, http.StatusConflict},
	}
	token, err := generateJWT("s", 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		store := &deleteStore{bulkStore: bulkStore{role: db.RoleAdmin}, found: tc.found, err: tc.err}
		req := httptest.NewRequest(http.MethodDelete, "/api/v1/admin/empresas/3", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		NewServer(config.Config{JWTSecretKey: "s"}, store, nil).Routes().ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("%s: status = %d, want %d", tc.name, rec.Code, tc.want)
		}
	}
}
