package db

import (
	"context"
	"fmt"
)

var defaultAllowedIPs = []string{"127.0.0.1", "::1", "172.16.0.0/12", "192.168.0.0/16", "10.0.0.0/8"}

func (s *Store) migrate(ctx context.Context) error {
	migrations, err := loadMigrations("postgres")
	if err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(3754083109180355)`); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS desd_schema_migrations (
			version integer PRIMARY KEY,
			applied_at timestamptz NOT NULL DEFAULT now()
		)
	`); err != nil {
		return err
	}

	var currentVersion int
	if err := tx.QueryRow(ctx, `SELECT COALESCE(MAX(version), 0) FROM desd_schema_migrations`).Scan(&currentVersion); err != nil {
		return err
	}
	if currentVersion > len(migrations) {
		return fmt.Errorf("esquema PostgreSQL %d más reciente que la API (%d)", currentVersion, len(migrations))
	}
	for _, migration := range migrations[currentVersion:] {
		if _, err := tx.Exec(ctx, migration.sql); err != nil {
			return fmt.Errorf("migración PostgreSQL %03d: %w", migration.version, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO desd_schema_migrations (version) VALUES ($1)`, migration.version); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
