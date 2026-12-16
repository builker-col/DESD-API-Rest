package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"desd-api/internal/config"
	"desd-api/internal/db"
)

type bulkStore struct {
	Store
	mu      sync.Mutex
	role    string
	users   map[string]int
	members map[[2]int]bool
	events  []db.ActivityEvent
}

func (s *bulkStore) IsIPAllowed(context.Context, string) (bool, error) { return true, nil }

func (s *bulkStore) GetUserByID(_ context.Context, id int) (*db.User, error) {
	return &db.User{ID: id, Username: "root", Role: s.role, IsActive: true}, nil
}

func (s *bulkStore) GetUserByUsername(_ context.Context, name string) (*db.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id, ok := s.users[name]; ok {
		return &db.User{ID: id, Username: name}, nil
	}
	return nil, nil
}

func (s *bulkStore) CreateUser(_ context.Context, name, _, role string, active bool) (*db.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if name == "roto" {
		return nil, errors.New("secreto de la base de datos")
	}
	id := 100 + len(s.users)
	s.users[name] = id
	return &db.User{ID: id, Username: name, Role: role, IsActive: active}, nil
}

func (s *bulkStore) SetEmpresaMember(_ context.Context, empresaID, userID int, _ string, _ *bool) (*db.EmpresaMember, error) {
	if userID == 404 {
		return nil, nil
	}
	s.members[[2]int{empresaID, userID}] = true
	return &db.EmpresaMember{UserID: userID}, nil
}

func (s *bulkStore) RemoveEmpresaMember(_ context.Context, empresaID, userID int) (bool, error) {
	key := [2]int{empresaID, userID}
	found := s.members[key]
	delete(s.members, key)
	return found, nil
}

func (s *bulkStore) RecordActivity(_ context.Context, event db.ActivityEvent) error {
	s.events = append(s.events, event)
	return nil
}

func newBulkStore() *bulkStore {
	return &bulkStore{role: db.RoleAdmin, users: map[string]int{"ana": 7}, members: map[[2]int]bool{}}
}

func postBulk(t *testing.T, store *bulkStore, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	secret := "test-secret"
	token, err := generateJWT(secret, 1)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	NewServer(config.Config{JWTSecretKey: secret}, store, nil).Routes().ServeHTTP(rec, req)
	return rec
}

func TestBulkUserCreateReportsEachRow(t *testing.T) {
	store := newBulkStore()
	rec := postBulk(t, store, "/api/v1/admin/user/bulk", `{"users":[
		{"username":"nuevo","password":"x","role":"encargado"},
		{"username":"ana","password":"x"},
		{"username":"NUEVO","password":"x"},
		{"username":"sinclave","password":""},
		{"username":"mal","password":"x","role":"jefe"},
		{"username":"roto","password":"x"}]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	var out struct{ Results []bulkUserResult }
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	want := []string{"created", "exists", "error", "error", "error", "error"}
	for i, result := range out.Results {
		if result.Status != want[i] {
			t.Errorf("row %d: status = %q, want %q (%s)", i, result.Status, want[i], result.Message)
		}
	}
	if out.Results[1].ID != 7 {
		t.Errorf("existing user id = %d, want 7", out.Results[1].ID)
	}
	if strings.Contains(rec.Body.String(), "secreto") {
		t.Error("the response leaks the database error")
	}
	if len(store.events) != 1 || store.events[0].Action != "users_bulk_created" || store.events[0].TargetID != "1" {
		t.Errorf("events = %+v", store.events)
	}
}

func TestBulkMembershipsAddAndRemove(t *testing.T) {
	store := newBulkStore()
	store.members[[2]int{1, 3}] = true
	rec := postBulk(t, store, "/api/v1/admin/empresas/members/bulk", `{"operations":[
		{"empresa_id":1,"user_id":2,"action":"add"},
		{"empresa_id":1,"user_id":3,"action":"remove"},
		{"empresa_id":1,"user_id":9,"action":"remove"},
		{"empresa_id":1,"user_id":404,"action":"add"},
		{"empresa_id":1,"user_id":2,"action":"borrar"}]}`)
	var out struct{ Results []bulkMembershipResult }
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	want := []string{"ok", "ok", "ok", "error", "error"}
	for i, result := range out.Results {
		if result.Status != want[i] {
			t.Errorf("op %d: status = %q, want %q (%s)", i, result.Status, want[i], result.Message)
		}
	}
	if !store.members[[2]int{1, 2}] || store.members[[2]int{1, 3}] {
		t.Errorf("members = %v", store.members)
	}
	if len(store.events) != 2 {
		t.Errorf("got %d audit events, want 2", len(store.events))
	}
}

func TestBulkRequiresAdminAndBoundedSize(t *testing.T) {
	store := newBulkStore()
	tooMany := `{"users":[` + strings.Repeat(`{},`, maxBulkUsers) + `{}]}`
	if rec := postBulk(t, store, "/api/v1/admin/user/bulk", tooMany); rec.Code != http.StatusBadRequest {
		t.Errorf("oversized batch: status = %d", rec.Code)
	}
	store.role = db.RoleEncargado
	for _, path := range []string{"/api/v1/admin/user/bulk", "/api/v1/admin/empresas/members/bulk"} {
		if rec := postBulk(t, store, path, `{}`); rec.Code != http.StatusForbidden {
			t.Errorf("%s: status = %d, want 403", path, rec.Code)
		}
	}
}
