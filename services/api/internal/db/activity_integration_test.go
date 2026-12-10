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
	DeleteTask(context.Context, string) error
	GetTaskByCollectionID(context.Context, string) (*Result, error)
	TaskExists(context.Context, string) (bool, error)
	SetTaskStatus(context.Context, int, string, int) error
	InsertResultFile(context.Context, int, string, ResultFile) (int, error)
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
			var purge func(int) error
			var addLinked func(int, int, string, string) error
			var prediction func(int, int) (string, error)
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
				addLinked = func(result, file int, task, payload string) error {
					_, err := s.pool.Exec(ctx, "INSERT INTO result_item (result_id, empresa_id, result_file_id, task_id, data) VALUES ($1, (SELECT empresa_id FROM result WHERE id = $1), $2, $3, $4::jsonb)", result, file, task, payload)
					return err
				}
				prediction = func(result, file int) (string, error) {
					return predictionSummary(s.pool.QueryRow(ctx, `SELECT COUNT(*) OVER (), CAST(rotacion AS text), CAST(rotacion_confianza_pct AS float), CAST(corte AS text),
					CAST(corte_confianza_pct AS float), CAST(inclinacion AS text), CAST(tiempo_inferencia AS float), CAST(blanco AS text), CAST(blanco_confianza_pct AS float)
					FROM result_prediction WHERE result_id = $1 AND result_file_id = $2`, result, file))
				}
				purge = func(id int) error {
					_, err := s.pool.Exec(ctx, "DELETE FROM result_status WHERE result_id IN (SELECT id FROM result WHERE user_id = $1)", id)
					if err == nil {
						_, err = s.pool.Exec(ctx, "DELETE FROM result_item WHERE task_id IN (SELECT collection_id FROM result WHERE user_id = $1)", id)
					}
					if err == nil {
						_, err = s.pool.Exec(ctx, "DELETE FROM result_prediction WHERE result_id IN (SELECT id FROM result WHERE user_id = $1)", id)
					}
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
				addLegacy = func(task, payload string) error {
					_, err := s.pool.ExecContext(ctx, "INSERT INTO dbo.result_item (task_id, data) VALUES (@p1, @p2)", task, payload)
					return err
				}
				addLinked = func(result, file int, task, payload string) error {
					_, err := s.pool.ExecContext(ctx, "INSERT INTO dbo.result_item (result_id, empresa_id, result_file_id, task_id, data) VALUES (@p1, (SELECT empresa_id FROM dbo.result WHERE id = @p1), @p2, @p3, @p4)", result, file, task, payload)
					return err
				}
				prediction = func(result, file int) (string, error) {
					return predictionSummary(s.pool.QueryRowContext(ctx, `SELECT COUNT(*) OVER (), CAST(rotacion AS varchar(1)), CAST(rotacion_confianza_pct AS float), CAST(corte AS varchar(1)),
					CAST(corte_confianza_pct AS float), CAST(inclinacion AS varchar(1)), CAST(tiempo_inferencia AS float), CAST(blanco AS varchar(1)), CAST(blanco_confianza_pct AS float)
					FROM dbo.result_prediction WHERE result_id = @p1 AND result_file_id = @p2`, result, file))
				}
				purge = func(id int) error {
					_, err := s.pool.ExecContext(ctx, `
						DELETE FROM dbo.result_status WHERE result_id IN (SELECT id FROM dbo.result WHERE user_id = @p1);
						DELETE FROM dbo.result_item WHERE task_id IN (SELECT collection_id FROM dbo.result WHERE user_id = @p1);
						DELETE FROM dbo.result_prediction WHERE result_id IN (SELECT id FROM dbo.result WHERE user_id = @p1);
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
			for _, file := range []ResultFile{{Filename: "primer.pdf", Pages: 2}, {Filename: "segundo.pdf", Pages: 3}} {
				_, err = store.InsertResultFile(ctx, task, name, file)
				check(err)
			}
			check(store.SetTaskStatus(ctx, task, "COMPLETED", 2))

			legacy := name + "-legacy"
			oldTask, err := store.CreateTask(ctx, legacy, user.ID, 0, 1, "rode,cude")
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

			page, err := store.InsertResultFile(ctx, task, name, ResultFile{Filename: "tercero.pdf", Pages: 1})
			check(err)
			for _, payload := range []string{
				`{"nombre_archivo":"tercero.pdf","pagina":1,"modelo":"rode","nombre_clase":"rotado","confianza":"95.50%","tiempo_inferencia":0.25}`,
				`{"nombre_archivo":"tercero.pdf","pagina":1,"modelo":"cude","nombre_clase":"sin corte de informacion","confianza":"70.00%","tiempo_inferencia":0.5}`,
				`{"nombre_archivo":"tercero.pdf","pagina":1,"modelo":"blanco","nombre_clase":"en blanco","confianza":"88.00%","tiempo_inferencia":0.25}`,
			} {
				check(addLinked(task, page, name, payload))
			}
			got, err := prediction(task, page)
			check(err)
			if want := "1 rows rotacion=1:95.5 corte=1:70 inclinacion=0 blanco=1:88 tiempo=1"; got != want {
				t.Fatalf("prediction = %q, want %q", got, want)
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
			if got, err = prediction(task, page); err != nil || got[0] != '1' {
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

func predictionSummary(row interface{ Scan(...any) error }) (string, error) {
	var count int
	var rotation, cut, tilt string
	var blank string
	var rotationPct, cutPct, seconds, blankPct float64
	if err := row.Scan(&count, &rotation, &rotationPct, &cut, &cutPct, &tilt, &seconds, &blank, &blankPct); err != nil {
		return "", err
	}
	return fmt.Sprintf("%d rows rotacion=%s:%v corte=%s:%v inclinacion=%s blanco=%s:%v tiempo=%v",
		count, rotation, rotationPct, cut, cutPct, tilt, blank, blankPct, seconds), nil
}
