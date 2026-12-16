package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"desd-api/internal/config"
	"desd-api/internal/db"
)

type modelsStore struct {
	bulkStore
	own []db.Empresa
}

func (s *modelsStore) ListUserEmpresas(context.Context, int) ([]db.Empresa, error) {
	return s.own, nil
}

func (s *modelsStore) ListEmpresas(context.Context) ([]db.Empresa, error) {
	return []db.Empresa{
		{IsDefault: true, Modelos: []string{"rode"}},
		{Codigo: "OTRO", Modelos: []string{"cude"}},
	}, nil
}

func TestUserModels(t *testing.T) {
	dude := db.Empresa{Codigo: "A", Modelos: []string{"dude"}}
	cases := []struct {
		name string
		own  []db.Empresa
		want []string
	}{
		{"without project uses the default one", nil, []string{"rode"}},
		{"one project", []db.Empresa{dude}, []string{"dude"}},
		{"several add the default one", []db.Empresa{dude, dude}, []string{"dude", "rode"}},
	}
	token, err := generateJWT("s", 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		store := &modelsStore{bulkStore: bulkStore{role: db.RoleUser}, own: tc.own}
		req := httptest.NewRequest(http.MethodGet, "/api/v1/user/models", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		NewServer(config.Config{JWTSecretKey: "s"}, store, nil).Routes().ServeHTTP(rec, req)
		var out struct{ Modelos []string }
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(out.Modelos, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, out.Modelos, tc.want)
		}
	}
}
