package httpapi

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"desd-api/internal/db"
)

const ctxActivityKey ctxKey = "activity_event"

type activityResponseWriter struct {
	http.ResponseWriter
	status int
}

func (w *activityResponseWriter) WriteHeader(status int) {
	if w.status == 0 && status >= 200 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *activityResponseWriter) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(data)
}

func (w *activityResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (s *Server) audit(action string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		event := &db.ActivityEvent{Action: action}
		writer := &activityResponseWriter{ResponseWriter: w}
		next(writer, r.WithContext(context.WithValue(r.Context(), ctxActivityKey, event)))
		event.HTTPStatus = writer.status
		if event.HTTPStatus == 0 {
			event.HTTPStatus = http.StatusOK
		}
		s.recordActivity(r.Context(), currentUser(r), *event)
	}
}

func activityTarget(r *http.Request, target string) {
	if event, ok := r.Context().Value(ctxActivityKey).(*db.ActivityEvent); ok {
		event.TargetID = target
	}
}

func activityAction(r *http.Request, action string) {
	if event, ok := r.Context().Value(ctxActivityKey).(*db.ActivityEvent); ok {
		event.Action = action
	}
}

func (s *Server) recordActivity(ctx context.Context, actor *db.User, event db.ActivityEvent) {
	if actor == nil {
		return
	}
	event.ActorID = actor.ID
	event.ActorName = actor.Username
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if err := s.store.RecordActivity(ctx, event); err != nil {
		slog.Error("no se pudo guardar actividad", "actor_id", event.ActorID, "action", event.Action, "error", err)
	}
}

func activityDateRange(q url.Values, now time.Time) (from, until time.Time, offset int, err error) {
	if raw := q.Get("tz_offset_minutes"); raw != "" {
		offset, err = strconv.Atoi(raw)
		if err != nil || offset < -840 || offset > 840 {
			return from, until, 0, fmt.Errorf("invalid tz_offset_minutes")
		}
	}
	const layout = "2006-01-02"
	loc := time.FixedZone("report", offset*60)
	today := now.In(loc)
	last := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, loc)
	if raw := q.Get("to"); raw != "" {
		last, err = time.ParseInLocation(layout, raw, loc)
		if err != nil || last.Year() < 1 || last.Year() > 9998 {
			return from, until, 0, fmt.Errorf("invalid to date (expected YYYY-MM-DD)")
		}
	}
	from = last.AddDate(0, 0, -29)
	if raw := q.Get("from"); raw != "" {
		from, err = time.ParseInLocation(layout, raw, loc)
		if err != nil || from.Year() < 1 || from.Year() > 9998 {
			return from, until, 0, fmt.Errorf("invalid from date (expected YYYY-MM-DD)")
		}
	}
	if from.After(last) {
		return from, until, 0, fmt.Errorf("from date must be on or before to date")
	}
	return from.UTC(), last.AddDate(0, 0, 1).UTC(), offset, nil
}

func (s *Server) reportUserScope(w http.ResponseWriter, r *http.Request, requestedIDs []int) ([]int, bool) {
	viewer := currentUser(r)
	var assignedIDs []int
	if viewer != nil && viewer.IsRoleEncargado() {
		var err error
		assignedIDs, err = s.store.GetAssignedUserIDs(r.Context(), viewer.ID)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "Failed to load assigned users")
			return nil, false
		}
	}
	allowed, status, message := resolveReportUserScope(viewer, requestedIDs, assignedIDs)
	if status != 0 {
		writeJSONError(w, status, message)
		return nil, false
	}
	return allowed, true
}

func (s *Server) handleProcessingStatistics(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	requestedIDs, err := parseRequestedUserIDs(q.Get("user_id"), q.Get("user_ids"))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	from, until, offset, err := activityDateRange(q, time.Now())
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	status := strings.ToUpper(strings.TrimSpace(q.Get("status")))
	switch status {
	case "", "UPLOADING", "PENDING", "RUNNING", "COMPLETED", "FAILED":
	default:
		writeJSONError(w, http.StatusBadRequest, "Invalid task status")
		return
	}
	allowed, ok := s.reportUserScope(w, r, requestedIDs)
	if !ok {
		return
	}
	daily, err := s.store.ProcessingStatistics(r.Context(), db.StatisticsFilter{
		From: from, Until: until, OffsetMinutes: offset, UserIDs: allowed, Status: status,
	})
	if err != nil {
		slog.Error("no se pudieron consultar estadísticas", "error", err)
		writeJSONError(w, http.StatusInternalServerError, "Failed to load processing statistics")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"daily": daily})
}

func (s *Server) handleActivityList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	from, until, _, err := activityDateRange(q, time.Now())
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	const pageSize = 50
	filter := db.ActivityFilter{From: from, Until: until, Limit: pageSize + 1}
	if raw := q.Get("user_id"); raw != "" {
		filter.ActorID, err = strconv.Atoi(raw)
		if err != nil || filter.ActorID <= 0 {
			writeJSONError(w, http.StatusBadRequest, "Invalid user_id")
			return
		}
	}
	if raw := q.Get("before_id"); raw != "" {
		filter.BeforeID, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || filter.BeforeID <= 0 {
			writeJSONError(w, http.StatusBadRequest, "Invalid before_id")
			return
		}
	}
	events, err := s.store.ListActivity(r.Context(), filter)
	if err != nil {
		slog.Error("no se pudo consultar la actividad", "error", err)
		writeJSONError(w, http.StatusInternalServerError, "Failed to load activity")
		return
	}

	payload := map[string]any{}
	if len(events) > pageSize {
		events = events[:pageSize]
		payload["next_before_id"] = events[pageSize-1].ID
	}
	payload["events"] = events
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, payload)
}
