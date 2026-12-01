package db

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"
)

type activityTestStore interface {
	CreateUser(context.Context, string, string, string, bool) (*User, error)
	DeleteUser(context.Context, int) (bool, error)
	CreateTask(context.Context, string, int, int, string) (int, error)
	DeleteTask(context.Context, string) error
	SetTaskStatus(context.Context, int, string, int) error
	InsertResultFiles(context.Context, int, string, []ResultFile) error
	RecordActivity(context.Context, ActivityEvent) error
	ListActivity(context.Context, ActivityFilter) ([]ActivityEvent, error)
	ProcessingStatistics(context.Context, StatisticsFilter) ([]DailyUserProcessing, error)
}

func TestActivityPersistence(t *testing.T) {
	for _, engine := range []string{"postgres", "sqlserver"} {
		t.Run(engine, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			var store activityTestStore
			var addLegacy func(string, string) error
			var cleanActivity func(int)
			switch engine {
			case "postgres":
				dsn := os.Getenv("DESD_TEST_POSTGRES_URI")
				if dsn == "" {
					t.Skip("DESD_TEST_POSTGRES_URI is required")
				}
				s, err := New(ctx, dsn)
				check(err)
				defer s.Close()
				store = s
				addLegacy = func(task, payload string) error {
					_, err := s.pool.Exec(ctx, "INSERT INTO result_item (task_id, data) VALUES ($1, $2::jsonb)", task, payload)
					return err
				}
				cleanActivity = func(id int) {
					_, err := s.pool.Exec(ctx, "DELETE FROM activity_event WHERE actor_id = $1", id)
					check(err)
				}
			case "sqlserver":
				dsn := os.Getenv("DESD_TEST_SQLSERVER_URI")
				if dsn == "" {
					t.Skip("DESD_TEST_SQLSERVER_URI is required")
				}
				s, err := NewSQLServer(ctx, dsn)
				check(err)
				defer s.Close()
				store = s
				addLegacy = func(task, payload string) error {
					_, err := s.pool.ExecContext(ctx, "INSERT INTO dbo.result_item (task_id, data) VALUES (@p1, @p2)", task, payload)
					return err
				}
				cleanActivity = func(id int) {
					_, err := s.pool.ExecContext(ctx, "DELETE FROM dbo.activity_event WHERE actor_id = @p1", id)
					check(err)
				}
			}

			now := time.Now().UTC()
			name := fmt.Sprintf("activity-%d", now.UnixNano())
			user, err := store.CreateUser(ctx, name, "integration-password", RoleUser, true)
			check(err)
			defer func() {
				_, err := store.DeleteUser(ctx, user.ID)
				check(err)
			}()
			defer cleanActivity(user.ID)

			task, err := store.CreateTask(ctx, name, user.ID, 2, "rode")
			check(err)
			defer store.DeleteTask(ctx, name)
			check(store.InsertResultFiles(ctx, task, name, []ResultFile{
				{Filename: "primer.pdf", Pages: 2},
				{Filename: "segundo.pdf", Pages: 3},
			}))
			check(store.SetTaskStatus(ctx, task, "COMPLETED", 2))

			legacy := name + "-legacy"
			oldTask, err := store.CreateTask(ctx, legacy, user.ID, 1, "rode,cude")
			check(err)
			defer store.DeleteTask(ctx, legacy)
			check(store.SetTaskStatus(ctx, oldTask, "FAILED", 1))
			check(addLegacy(legacy, `{"nombre_archivo":"viejo.pdf","pagina":1,"modelo":"rode"}`))
			check(addLegacy(legacy, `{"nombre_archivo":"viejo.pdf","pagina":1,"modelo":"cude"}`))

			f := StatisticsFilter{
				From: now.Add(-time.Hour), Until: now.Add(time.Hour),
				OffsetMinutes: -300, UserIDs: []int{user.ID},
			}
			series, err := store.ProcessingStatistics(ctx, f)
			check(err)
			var total ProcessingCounts
			for _, row := range series {
				if row.UserID != user.ID || row.Username != name {
					t.Fatalf("unexpected user in series: %+v", row)
				}
				if _, err := time.Parse("2006-01-02", row.Day); err != nil {
					t.Fatalf("unexpected day in series: %q", row.Day)
				}
				total.Batches += row.Batches
				total.Completed += row.Completed
				total.Failed += row.Failed
				total.Files += row.Files
				total.Pages += row.Pages
			}
			if total != (ProcessingCounts{Batches: 2, Completed: 1, Failed: 1, Files: 3, Pages: 6}) {
				t.Fatalf("unexpected totals: %+v", total)
			}
			f.Status = "FAILED"
			series, err = store.ProcessingStatistics(ctx, f)
			check(err)
			if len(series) != 1 || series[0].ProcessingCounts != (ProcessingCounts{Batches: 1, Failed: 1, Files: 1, Pages: 1}) {
				t.Fatalf("unexpected filtered series: %+v", series)
			}

			check(store.RecordActivity(ctx, ActivityEvent{ActorID: user.ID, ActorName: name, Action: "login", HTTPStatus: 200}))
			check(store.RecordActivity(ctx, ActivityEvent{ActorID: user.ID, ActorName: name, Action: "task_deleted", TargetID: name, HTTPStatus: 204}))
			filter := ActivityFilter{From: f.From, Until: f.Until, ActorID: user.ID, Limit: 1}
			events, err := store.ListActivity(ctx, filter)
			check(err)
			if len(events) != 1 || events[0].Action != "task_deleted" || events[0].TargetID != name {
				t.Fatalf("unexpected first event: %+v", events)
			}
			filter.BeforeID = events[0].ID
			events, err = store.ListActivity(ctx, filter)
			check(err)
			if len(events) != 1 || events[0].Action != "login" || events[0].ActorName != name {
				t.Fatalf("unexpected next event: %+v", events)
			}
		})
	}
}
