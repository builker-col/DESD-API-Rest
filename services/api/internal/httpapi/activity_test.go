package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"desd-api/internal/config"
	"desd-api/internal/db"
)

type activityRouteStore struct {
	Store
	user   db.User
	stats  db.StatisticsFilter
	events []db.ActivityEvent
}

func (s *activityRouteStore) IsIPAllowed(context.Context, string) (bool, error) {
	return true, nil
}

func (s *activityRouteStore) GetUserByID(context.Context, int) (*db.User, error) {
	return &s.user, nil
}

func (s *activityRouteStore) GetAssignedUserIDs(context.Context, int) ([]int, error) {
	return []int{8}, nil
}

func (s *activityRouteStore) ProcessingStatistics(_ context.Context, f db.StatisticsFilter) ([]db.DailyUserProcessing, error) {
	s.stats = f
	return []db.DailyUserProcessing{}, nil
}

func (s *activityRouteStore) ListActivity(context.Context, db.ActivityFilter) ([]db.ActivityEvent, error) {
	return s.events, nil
}

func (s *activityRouteStore) RecordActivity(_ context.Context, event db.ActivityEvent) error {
	s.events = append(s.events, event)
	return nil
}

func TestActivityRoutesRespectRoles(t *testing.T) {
	const secret = "integration-test-secret"
	store := &activityRouteStore{user: db.User{ID: 7, Username: "operador", IsActive: true}}
	handler := NewServer(config.Config{JWTSecretKey: secret}, store, nil).Routes()
	token, err := generateJWT(secret, store.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path, role string) int {
		store.user.Role = role
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		handler.ServeHTTP(rec, req)
		return rec.Code
	}
	for _, tc := range []struct {
		role, path string
		want       int
	}{
		{db.RoleUser, "/api/v1/report/statistics", http.StatusForbidden},
		{db.RoleEncargado, "/api/v1/report/statistics?user_id=9", http.StatusForbidden},
		{db.RoleEncargado, "/api/v1/report/statistics?user_id=8", http.StatusOK},
		{db.RoleEncargado, "/api/v1/admin/activity", http.StatusForbidden},
		{db.RoleAdmin, "/api/v1/admin/activity", http.StatusOK},
	} {
		if status := request(http.MethodGet, tc.path, tc.role); status != tc.want {
			t.Fatalf("%s %s: got %d, want %d", tc.role, tc.path, status, tc.want)
		}
	}
	if len(store.stats.UserIDs) != 1 || store.stats.UserIDs[0] != 8 {
		t.Fatalf("unexpected user scope: %v", store.stats.UserIDs)
	}

	status := request(http.MethodPost, "/api/v1/worker", db.RoleUser)
	if status != http.StatusBadRequest || len(store.events) != 1 {
		t.Fatalf("rejected upload status %d, events %+v", status, store.events)
	}
	event := store.events[0]
	if event.ActorID != 7 || event.ActorName != "operador" || event.Action != "audit_upload" || event.HTTPStatus != http.StatusBadRequest {
		t.Fatalf("unexpected event: %+v", event)
	}
}

func TestActivityDateRangeUsesExclusiveEndInSelectedZone(t *testing.T) {
	query := url.Values{"from": {"2026-12-01"}, "to": {"2026-12-02"}, "tz_offset_minutes": {"-300"}}
	from, until, offset, err := activityDateRange(query, time.Now())
	if err != nil || offset != -300 || from.Format(time.RFC3339) != "2026-12-01T05:00:00Z" || until.Format(time.RFC3339) != "2026-12-03T05:00:00Z" {
		t.Fatalf("range: %v to %v, offset %d, error %v", from, until, offset, err)
	}
}
