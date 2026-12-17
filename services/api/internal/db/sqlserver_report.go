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
			       r.created_at AS task_created_at,
			       rs.sample_percent
			FROM dbo.result r
			LEFT JOIN dbo.[user] u ON u.id = r.user_id
			LEFT JOIN dbo.result_status rs ON rs.result_id = r.id
			` + whereClause + `
		),
		page_alerts AS (
			SELECT rp.result_file_id,
			       SUM(
			           (CASE WHEN rp.es_rotado = 1 AND rp.conf_rotacion >= 80.0 THEN 1 ELSE 0 END) +
			           (CASE WHEN rp.es_inclinado = 1 AND rp.conf_inclinacion >= 80.0 THEN 1 ELSE 0 END) +
			           (CASE WHEN rp.tiene_corte = 1 AND rp.conf_corte >= 80.0 THEN 1 ELSE 0 END) +
			           (CASE WHEN rp.es_ilegible = 1 AND rp.conf_legibilidad >= 80.0 THEN 1 ELSE 0 END) +
			           (CASE WHEN rp.es_blanco = 1 OR rp.es_blanco_dudoso = 1 THEN 1 ELSE 0 END)
			       ) AS alerts_count
			FROM dbo.result_page rp
			JOIN dbo.result_file rf ON rf.id = rp.result_file_id
			JOIN filtered_tasks ft ON ft.result_id = rf.result_id
			GROUP BY rp.result_file_id
		),
		dup_alerts AS (
			SELECT rd.result_file_id, COUNT(*) AS alerts_count
			FROM dbo.result_duplicate rd
			JOIN dbo.result_file rf ON rf.id = rd.result_file_id
			JOIN filtered_tasks ft ON ft.result_id = rf.result_id
			GROUP BY rd.result_file_id
		)
		SELECT ft.user_id, ft.username, ft.user_role, ft.task_id, rf.filename, rf.file_path,
		       rf.source, ft.models, ft.status, rf.pages, rf.size_bytes,
		       COALESCE(pa.alerts_count, 0) + COALESCE(da.alerts_count, 0) AS alerts_count,
		       rf.created_at AS processed_at,
		       ft.sample_percent,
		       rf.total_pages
		FROM filtered_tasks ft
		JOIN dbo.result_file rf ON rf.result_id = ft.result_id
		LEFT JOIN page_alerts pa ON pa.result_file_id = rf.id
		LEFT JOIN dup_alerts da ON da.result_file_id = rf.id
		ORDER BY processed_at DESC, task_id ASC, filename ASC
	`

	rows, err := s.pool.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanFileReportRows(rows)
}
