package db

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type ActivityEvent struct {
	ID         int64     `json:"id"`
	OccurredAt time.Time `json:"occurred_at"`
	ActorID    int       `json:"actor_id"`
	ActorName  string    `json:"actor_name"`
	Action     string    `json:"action"`
	TargetID   string    `json:"target_id,omitempty"`
	// HTTPStatus es 0 en los eventos de procesamiento.
	HTTPStatus      int     `json:"http_status"`
	EventSource     string  `json:"event_source"`
	ResultID        *int    `json:"result_id,omitempty"`
	ResultFileID    *int    `json:"result_file_id,omitempty"`
	Filename        *string `json:"filename,omitempty"`
	PageNumber      *int    `json:"page_number,omitempty"`
	ModelName       *string `json:"model_name,omitempty"`
	ProcessingStage *string `json:"processing_stage,omitempty"`
	AttemptNumber   *int    `json:"attempt_number,omitempty"`
	MessageID       *string `json:"message_id,omitempty"`
	ErrorCode       *string `json:"error_code,omitempty"`
}

// taskTarget devuelve el lote al que apunta una acción HTTP, o nil si su
// destino no es un lote.
func (e ActivityEvent) taskTarget() *string {
	switch e.Action {
	case "audit_upload", "duplicate_upload", "task_deleted", "csv_requested", "metadata_csv_requested":
		if e.TargetID != "" {
			return &e.TargetID
		}
	}
	return nil
}

type ActivityFilter struct {
	From, Until time.Time
	ActorID     int
	BeforeID    int64
	Limit       int
}

type StatisticsFilter struct {
	From, Until   time.Time
	OffsetMinutes int
	UserIDs       []int
	Status        string
}

type ProcessingCounts struct {
	Batches   int64 `json:"batches"`
	Completed int64 `json:"completed"`
	Failed    int64 `json:"failed"`
	Files     int64 `json:"files"`
	Pages     int64 `json:"pages"`
}

type DailyUserProcessing struct {
	Day      string `json:"day"`
	UserID   int    `json:"user_id"`
	Username string `json:"username"`
	ProcessingCounts
}

// RecordActivity guarda una acción HTTP. Los eventos de procesamiento los
// escriben los workers.
func (s *Store) RecordActivity(ctx context.Context, e ActivityEvent) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO activity_event
		(actor_id, actor_name, action, target_id, http_status, event_source, result_id)
		VALUES ($1, $2, $3, $4, $5, 'HTTP', (SELECT id FROM result WHERE collection_id = $6))`,
		e.ActorID, e.ActorName, e.Action, e.TargetID, e.HTTPStatus, e.taskTarget())
	return err
}

func (s *SQLServerStore) RecordActivity(ctx context.Context, e ActivityEvent) error {
	_, err := s.pool.ExecContext(ctx, `INSERT INTO dbo.activity_event
		(actor_id, actor_name, action, target_id, http_status, event_source, result_id)
		VALUES (@p1, @p2, @p3, @p4, @p5, 'HTTP', (SELECT id FROM dbo.result WHERE collection_id = @p6))`,
		e.ActorID, e.ActorName, e.Action, e.TargetID, e.HTTPStatus, e.taskTarget())
	return err
}

const activityColumns = `id, occurred_at, actor_id, actor_name, action, target_id, COALESCE(http_status, 0),
	event_source, result_id, result_file_id,
	(SELECT f.filename FROM {db}result_file f WHERE f.id = e.result_file_id),
	page_number, model_name, processing_stage, attempt_number, message_id, error_code`

func activityConditions(f ActivityFilter, placeholder string) (string, []any) {
	where := []string{"occurred_at >= " + fmt.Sprintf(placeholder, 1), "occurred_at < " + fmt.Sprintf(placeholder, 2)}
	args := []any{f.From.UTC(), f.Until.UTC()}
	if f.ActorID != 0 {
		where = append(where, "actor_id = "+fmt.Sprintf(placeholder, len(args)+1))
		args = append(args, f.ActorID)
	}
	if f.BeforeID != 0 {
		where = append(where, "id < "+fmt.Sprintf(placeholder, len(args)+1))
		args = append(args, f.BeforeID)
	}
	return strings.Join(where, " AND "), args
}

func (s *Store) ListActivity(ctx context.Context, f ActivityFilter) ([]ActivityEvent, error) {
	where, args := activityConditions(f, "$%d")
	query := "SELECT " + strings.ReplaceAll(activityColumns, "{db}", "") + " FROM activity_event e WHERE " + where +
		fmt.Sprintf(" ORDER BY id DESC LIMIT $%d", len(args)+1)
	rows, err := s.pool.Query(ctx, query, append(args, f.Limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanActivity(rows)
}

func (s *SQLServerStore) ListActivity(ctx context.Context, f ActivityFilter) ([]ActivityEvent, error) {
	where, args := activityConditions(f, "@p%d")
	query := fmt.Sprintf("SELECT TOP (@p%d) ", len(args)+1) + strings.ReplaceAll(activityColumns, "{db}", "dbo.") +
		" FROM dbo.activity_event e WHERE " + where + " ORDER BY id DESC"
	rows, err := s.pool.QueryContext(ctx, query, append(args, f.Limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanActivity(rows)
}

type activityRows interface {
	Next() bool
	Scan(...any) error
	Err() error
}

func scanActivity(rows activityRows) ([]ActivityEvent, error) {
	events := make([]ActivityEvent, 0)
	for rows.Next() {
		var e ActivityEvent
		if err := rows.Scan(&e.ID, &e.OccurredAt, &e.ActorID, &e.ActorName, &e.Action, &e.TargetID, &e.HTTPStatus,
			&e.EventSource, &e.ResultID, &e.ResultFileID, &e.Filename, &e.PageNumber, &e.ModelName,
			&e.ProcessingStage, &e.AttemptNumber, &e.MessageID, &e.ErrorCode); err != nil {
			return nil, err
		}
		e.OccurredAt = e.OccurredAt.UTC()
		events = append(events, e)
	}
	return events, rows.Err()
}

// Only tasks without registered files use legacy result items. Multiple
// predictions for the same page contribute one page to the totals.
const processingQuery = `
	WITH filtered_tasks AS (
		SELECT r.id, r.collection_id, r.user_id, u.username,
		       {day} AS day_key,
		       COALESCE(CAST(rs.status AS varchar(16)), 'PENDING') AS task_status,
		       COALESCE(rs.total_files_processed, 0) AS files_processed
		FROM {db}result r
		JOIN {user} u ON u.id = r.user_id
		LEFT JOIN {db}result_status rs ON rs.result_id = r.id
		WHERE r.deleted_at IS NULL AND r.created_at >= {from} AND r.created_at < {until}{filters}
	),
	files_by_task AS (
		SELECT rf.result_id, SUM(CAST(1 AS bigint)) AS files, SUM(CAST(rf.pages AS bigint)) AS pages
		FROM {db}result_file rf JOIN filtered_tasks ft ON ft.id = rf.result_id
		GROUP BY rf.result_id
	),
	legacy_by_file AS (
		SELECT ft.id, {filename} AS filename,
		       COUNT(DISTINCT {page}) AS pages
		FROM filtered_tasks ft JOIN {db}result_item ri ON ri.task_id = ft.collection_id
		WHERE NOT EXISTS (SELECT 1 FROM files_by_task f WHERE f.result_id = ft.id)
		GROUP BY ft.id, {filename}
	),
	legacy_by_task AS (
		SELECT id, SUM(CAST(CASE WHEN filename <> '' THEN 1 ELSE 0 END AS bigint)) AS files,
		       SUM(CAST(pages AS bigint)) AS pages
		FROM legacy_by_file GROUP BY id
	)
	SELECT ft.day_key, ft.user_id, ft.username,
	       SUM(CAST(1 AS bigint)),
	       SUM(CAST(CASE WHEN ft.task_status = 'COMPLETED' THEN 1 ELSE 0 END AS bigint)),
	       SUM(CAST(CASE WHEN ft.task_status = 'FAILED' THEN 1 ELSE 0 END AS bigint)),
	       SUM(COALESCE(f.files, NULLIF(l.files, 0), ft.files_processed)),
	       SUM(COALESCE(f.pages, l.pages, 0))
	FROM filtered_tasks ft
	LEFT JOIN files_by_task f ON f.result_id = ft.id
	LEFT JOIN legacy_by_task l ON l.id = ft.id
	GROUP BY ft.day_key, ft.user_id, ft.username
	ORDER BY ft.day_key, ft.user_id
`

func (s *Store) ProcessingStatistics(ctx context.Context, f StatisticsFilter) ([]DailyUserProcessing, error) {
	args := []any{f.From.UTC(), f.Until.UTC(), f.OffsetMinutes}
	var filters string
	if f.UserIDs != nil {
		filters += fmt.Sprintf(" AND r.user_id = ANY($%d::integer[])", len(args)+1)
		args = append(args, f.UserIDs)
	}
	if f.Status != "" {
		filters += fmt.Sprintf(" AND COALESCE(rs.status, 'PENDING') = $%d::resultstatusenum", len(args)+1)
		args = append(args, f.Status)
	}
	query := strings.NewReplacer(
		"{db}", "", "{user}", `"user"`, "{from}", "$1", "{until}", "$2",
		"{day}", "to_char(r.created_at + ($3::integer * interval '1 minute'), 'YYYY-MM-DD')",
		"{filename}", "LOWER(COALESCE(ri.data->>'nombre_archivo', ri.data->>'filename', ''))",
		"{page}", "NULLIF(ri.data->>'pagina', '')",
		"{filters}", filters,
	).Replace(processingQuery)
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanProcessing(rows)
}

func (s *SQLServerStore) ProcessingStatistics(ctx context.Context, f StatisticsFilter) ([]DailyUserProcessing, error) {
	args := []any{f.From.UTC(), f.Until.UTC(), f.OffsetMinutes}
	var filters string
	if f.UserIDs != nil {
		ids, err := json.Marshal(f.UserIDs)
		if err != nil {
			return nil, err
		}
		filters += fmt.Sprintf(" AND r.user_id IN (SELECT id FROM OPENJSON(@p%d) WITH (id int '$'))", len(args)+1)
		args = append(args, string(ids))
	}
	if f.Status != "" {
		filters += fmt.Sprintf(" AND COALESCE(rs.status, 'PENDING') = @p%d", len(args)+1)
		args = append(args, f.Status)
	}
	query := strings.NewReplacer(
		"{db}", "dbo.", "{user}", "dbo.[user]", "{from}", "@p1", "{until}", "@p2",
		"{day}", "CONVERT(char(10), DATEADD(minute, CAST(@p3 AS int), r.created_at), 23)",
		"{filename}", "LOWER(COALESCE(JSON_VALUE(ri.data, '$.nombre_archivo'), JSON_VALUE(ri.data, '$.filename'), '')) COLLATE Latin1_General_100_BIN2",
		"{page}", "NULLIF(JSON_VALUE(ri.data, '$.pagina'), '') COLLATE Latin1_General_100_BIN2",
		"{filters}", filters,
	).Replace(processingQuery)
	rows, err := s.pool.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanProcessing(rows)
}

func scanProcessing(rows activityRows) ([]DailyUserProcessing, error) {
	series := make([]DailyUserProcessing, 0)
	for rows.Next() {
		var p DailyUserProcessing
		if err := rows.Scan(&p.Day, &p.UserID, &p.Username, &p.Batches, &p.Completed, &p.Failed, &p.Files, &p.Pages); err != nil {
			return nil, err
		}
		series = append(series, p)
	}
	return series, rows.Err()
}
