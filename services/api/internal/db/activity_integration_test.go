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
	CreateTask(context.Context, string, int, int, int, string) (int, error)
	GetTaskByCollectionID(context.Context, string) (*Result, error)
	TaskExists(context.Context, string) (bool, error)
	DeleteTask(context.Context, string) error
	InsertResultFile(context.Context, int, string, ResultFile) (int, error)
	SetTaskStatus(context.Context, int, string, int) error
	RecordActivity(context.Context, ActivityEvent) error
	ListActivity(context.Context, ActivityFilter) ([]ActivityEvent, error)
	ProcessingStatistics(context.Context, StatisticsFilter) ([]DailyUserProcessing, error)
}

func TestActivityPersistence(t *testing.T) {
	for _, engine := range []string{"postgres", "sqlserver"} {
		t.Run(engine, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}

			var (
				store         activityTestStore
				addPage       func(fileID int) error
				pageSummaryFn func(fileID int) (string, error)
				purge         func(userID int) error
				cleanActivity func(userID int)
			)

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
				addPage = func(fileID int) error {
					_, err := s.pool.Exec(ctx, `
						INSERT INTO result_page (result_file_id, pagina, es_rotado, conf_rotacion, tiene_corte, conf_corte, es_blanco, conf_blanco, tiempo_inferencia)
						VALUES ($1, 1, TRUE, 95.50, FALSE, 70.00, TRUE, 88.00, 1.0000)
					`, fileID)
					return err
				}
				pageSummaryFn = func(fileID int) (string, error) {
					return pageSummary(s.pool.QueryRow(ctx, `
						SELECT COUNT(*) OVER (), es_rotado, conf_rotacion::double precision,
						       tiene_corte, conf_corte::double precision, es_inclinado,
						       tiempo_inferencia::double precision, es_blanco, conf_blanco::double precision
						FROM result_page WHERE result_file_id = $1
					`, fileID))
				}
				purge = func(id int) error {
					_, err := s.pool.Exec(ctx, "DELETE FROM result_status WHERE result_id IN (SELECT id FROM result WHERE user_id = $1)", id)
					if err == nil {
						_, err = s.pool.Exec(ctx, "DELETE FROM result WHERE user_id = $1", id)
					}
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
				addPage = func(fileID int) error {
					_, err := s.pool.ExecContext(ctx, `
						INSERT INTO dbo.result_page (result_file_id, pagina, es_rotado, conf_rotacion, tiene_corte, conf_corte, es_blanco, conf_blanco, tiempo_inferencia)
						VALUES (@p1, 1, 1, 95.50, 0, 70.00, 1, 88.00, 1.0000)
					`, fileID)
					return err
				}
				pageSummaryFn = func(fileID int) (string, error) {
					return pageSummary(s.pool.QueryRowContext(ctx, `
						SELECT COUNT(*) OVER (), es_rotado, CAST(conf_rotacion AS float),
						       tiene_corte, CAST(conf_corte AS float), es_inclinado,
						       CAST(tiempo_inferencia AS float), es_blanco, CAST(conf_blanco AS float)
						FROM dbo.result_page WHERE result_file_id = @p1
					`, fileID))
				}
				purge = func(id int) error {
					_, err := s.pool.ExecContext(ctx, `
						DELETE FROM dbo.result_status WHERE result_id IN (SELECT id FROM dbo.result WHERE user_id = @p1);
						DELETE FROM dbo.result WHERE user_id = @p1;`, id)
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
				cleanActivity(user.ID)
				check(purge(user.ID))
				_, err := store.DeleteUser(ctx, user.ID)
				check(err)
			}()

			task, err := store.CreateTask(ctx, name, user.ID, 0, 2, "rode")
			check(err)
			defer store.DeleteTask(ctx, name)
			for _, file := range []ResultFile{
				{Filename: "primer.pdf", FilePath: "C:/root/I1001/primer.pdf", Pages: 2},
				{Filename: "segundo.pdf", FilePath: "C:/root/I1001/segundo.pdf", Pages: 3},
			} {
				_, err = store.InsertResultFile(ctx, task, name, file)
				check(err)
			}
			check(store.SetTaskStatus(ctx, task, "COMPLETED", 2))

			failedName := name + "-failed"
			failedTask, err := store.CreateTask(ctx, failedName, user.ID, 0, 1, "rode,cude")
			check(err)
			defer store.DeleteTask(ctx, failedName)
			_, err = store.InsertResultFile(ctx, failedTask, failedName, ResultFile{Filename: "viejo.pdf", Pages: 1})
			check(err)
			check(store.SetTaskStatus(ctx, failedTask, "FAILED", 1))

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

			fileID, err := store.InsertResultFile(ctx, task, name, ResultFile{Filename: "tercero.pdf", Pages: 1})
			check(err)
			check(addPage(fileID))
			got, err := pageSummaryFn(fileID)
			check(err)
			if want := "1 rows rotado=true:95.5 corte=false:70 inclinado=false blanco=true:88 tiempo=1"; got != want {
				t.Fatalf("page = %q, want %q", got, want)
			}

			check(store.RecordActivity(ctx, ActivityEvent{ActorID: user.ID, ActorName: name, Action: "csv_requested", TargetID: name, HTTPStatus: 200}))
			events, err = store.ListActivity(ctx, ActivityFilter{From: f.From, Until: f.Until, ActorID: user.ID, Limit: 1})
			check(err)
			if len(events) != 1 || events[0].EventSource != "HTTP" || events[0].ResultID == nil || *events[0].ResultID != task {
				t.Fatalf("activity is not linked to its task: %+v", events)
			}

			check(store.DeleteTask(ctx, name))
			deleted, err := store.GetTaskByCollectionID(ctx, name)
			check(err)
			exists, err := store.TaskExists(ctx, name)
			check(err)
			if deleted != nil || !exists {
				t.Fatalf("soft delete: task=%+v reserved=%v", deleted, exists)
			}
			if got, err = pageSummaryFn(fileID); err != nil || got[0] != '1' {
				t.Fatalf("trace lost after delete: %q %v", got, err)
			}
			f.Status = ""
			series, err = store.ProcessingStatistics(ctx, f)
			check(err)
			if len(series) != 1 || series[0].Batches != 1 {
				t.Fatalf("deleted task still counted: %+v", series)
			}
		})
	}
}

func pageSummary(row interface{ Scan(...any) error }) (string, error) {
	var count int
	var rotation, cut, tilt, blank bool
	var rotationPct, cutPct, seconds, blankPct float64
	if err := row.Scan(&count, &rotation, &rotationPct, &cut, &cutPct, &tilt, &seconds, &blank, &blankPct); err != nil {
		return "", err
	}
	return fmt.Sprintf("%d rows rotado=%v:%v corte=%v:%v inclinado=%v blanco=%v:%v tiempo=%v",
		count, rotation, rotationPct, cut, cutPct, tilt, blank, blankPct, seconds), nil
}
