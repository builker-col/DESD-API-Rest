package db

import (
	"context"
	"fmt"
	"strings"
	"time"
)

func (s *SQLServerStore) ListFileReportRows(
	ctx context.Context,
	allowedUserIDs []int,
	statusFilter string,
	fromTime, toTime *time.Time,
) ([]FileReportRow, error) {
	if allowedUserIDs != nil && len(allowedUserIDs) == 0 {
		return []FileReportRow{}, nil
	}

	where, args := sqlServerTaskFilters(allowedUserIDs, statusFilter)
	if fromTime != nil {
		where = append(where, fmt.Sprintf("r.created_at >= @p%d", len(args)+1))
		args = append(args, fromTime.UTC())
	}
	if toTime != nil {
		where = append(where, fmt.Sprintf("r.created_at <= @p%d", len(args)+1))
		args = append(args, toTime.UTC())
	}

	whereClause := ""
	if len(where) > 0 {
		whereClause = " WHERE " + strings.Join(where, " AND ")
	}

	query := `
		WITH filtered_tasks AS (
			SELECT r.id AS result_id, r.collection_id AS task_id, r.user_id,
			       COALESCE(u.username, '') AS username,
			       COALESCE(u.role, 'user') AS user_role,
			       COALESCE(rs.models, '') AS models,
			       COALESCE(rs.status, 'PENDING') AS status,
			       r.created_at AS task_created_at
			FROM dbo.result r
			LEFT JOIN dbo.[user] u ON u.id = r.user_id
			LEFT JOIN dbo.result_status rs ON rs.result_id = r.id
			` + whereClause + `
		),
		item_alerts AS (
			SELECT ri.task_id, item.fname,
			       COUNT(CASE WHEN (
			         JSON_VALUE(ri.data, '$.nombre_clase') COLLATE Latin1_General_100_BIN2
			           IN ('inclinado', 'rotado', 'con corte de informacion', 'no legible')
			         AND dbo.desd_report_confidence(JSON_VALUE(ri.data, '$.confianza')) >= 80.0
			       ) OR duplicate.found = 1 THEN 1 END) AS alerts_count,
			       COUNT(DISTINCT JSON_VALUE(ri.data, '$.pagina') COLLATE Latin1_General_100_BIN2) AS distinct_pages
			FROM dbo.result_item ri
			JOIN filtered_tasks ft ON ft.task_id = ri.task_id
			CROSS APPLY (VALUES (
			    LOWER(COALESCE(JSON_VALUE(ri.data, '$.nombre_archivo'), JSON_VALUE(ri.data, '$.filename'), ''))
			      COLLATE Latin1_General_100_BIN2
			)) item(fname)
			OUTER APPLY (
			    SELECT TOP (1) 1 AS found FROM OPENJSON(ri.data) WHERE [key] = N'similitud'
			) duplicate
			GROUP BY ri.task_id, item.fname
		)
		SELECT ft.user_id, ft.username, ft.user_role, ft.task_id, rf.filename, rf.file_path,
		       rf.source, ft.models, ft.status, rf.pages, rf.size_bytes,
		       COALESCE(ia.alerts_count, 0) AS alerts_count, rf.created_at AS processed_at
		FROM filtered_tasks ft
		JOIN dbo.result_file rf ON rf.result_id = ft.result_id
		LEFT JOIN item_alerts ia ON ia.task_id = ft.task_id AND ia.fname = LOWER(rf.filename)

		UNION ALL

		SELECT ft.user_id, ft.username, ft.user_role, ft.task_id, COALESCE(NULLIF(ia.fname, ''), ft.task_id),
		       '', 'api', ft.models, ft.status, COALESCE(ia.distinct_pages, 0), CAST(0 AS bigint),
		       COALESCE(ia.alerts_count, 0), ft.task_created_at
		FROM filtered_tasks ft
		LEFT JOIN item_alerts ia ON ia.task_id = ft.task_id
		WHERE NOT EXISTS (SELECT 1 FROM dbo.result_file rf WHERE rf.result_id = ft.result_id)
		ORDER BY processed_at DESC, task_id ASC, filename ASC
	`

	rows, err := s.pool.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanFileReportRows(rows)
}
