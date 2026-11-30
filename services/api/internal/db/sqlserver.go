package db

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	mssql "github.com/microsoft/go-mssqldb"
	"github.com/microsoft/go-mssqldb/msdsn"
	"golang.org/x/crypto/bcrypt"
)

type SQLServerStore struct {
	pool *sql.DB
	ipCache
}

func NewSQLServer(ctx context.Context, dsn string) (*SQLServerStore, error) {
	if dsn == "" {
		return nil, fmt.Errorf("SQLSERVER_URI es obligatoria para usar SQL Server")
	}
	cfg, err := msdsn.Parse(dsn)
	if err != nil {
		return nil, fmt.Errorf("SQLSERVER_URI inválida")
	}
	switch strings.ToLower(cfg.Database) {
	case "", "master", "model", "msdb", "tempdb":
		return nil, fmt.Errorf("SQLSERVER_URI debe indicar una base de datos de la aplicación")
	}

	pool := sql.OpenDB(mssql.NewConnectorConfig(cfg))
	pool.SetMaxOpenConns(16)
	pool.SetMaxIdleConns(2)
	s := &SQLServerStore{pool: pool}
	for attempt := 0; ; attempt++ {
		pingCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		err := s.Ping(pingCtx)
		cancel()
		if err == nil {
			break
		}
		if attempt == 29 {
			s.Close()
			return nil, fmt.Errorf("no se pudo conectar a SQL Server: %w", err)
		}
		select {
		case <-ctx.Done():
			s.Close()
			return nil, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	if err := s.migrate(ctx); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func (s *SQLServerStore) Ping(ctx context.Context) error {
	return s.pool.PingContext(ctx)
}

func (s *SQLServerStore) Close() {
	_ = s.pool.Close()
}

func (s *SQLServerStore) migrate(ctx context.Context) error {
	migrations, err := loadMigrations("sqlserver")
	if err != nil {
		return err
	}
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `
		DECLARE @lock_result int;
		EXEC @lock_result = sys.sp_getapplock
		    @Resource = N'desd_schema_migrations',
		    @LockMode = 'Exclusive', @LockOwner = 'Transaction', @LockTimeout = 60000;
		IF @lock_result < 0 THROW 50000, 'Could not lock DESD migrations', 1;
		IF (SELECT compatibility_level FROM sys.databases WHERE database_id = DB_ID()) < 130
		    THROW 50001, 'DESD requires SQL Server database compatibility level 130 or greater', 1;
		IF OBJECT_ID(N'dbo.desd_schema_migrations', N'U') IS NULL
		    CREATE TABLE dbo.desd_schema_migrations (
		        version int PRIMARY KEY,
		        applied_at datetime2(6) NOT NULL DEFAULT SYSUTCDATETIME()
		    );
	`); err != nil {
		return err
	}
	var currentVersion int
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM dbo.desd_schema_migrations`).Scan(&currentVersion); err != nil {
		return err
	}
	if currentVersion > len(migrations) {
		return fmt.Errorf("esquema SQL Server %d más reciente que la API (%d)", currentVersion, len(migrations))
	}
	for _, migration := range migrations[currentVersion:] {
		if _, err := tx.ExecContext(ctx, migration.sql); err != nil {
			return fmt.Errorf("migración SQL Server %03d: %w", migration.version, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO dbo.desd_schema_migrations (version) VALUES (@p1)`, migration.version); err != nil {
			return err
		}
	}

	var hasUsers bool
	if err := tx.QueryRowContext(ctx, `
		SELECT CONVERT(bit, CASE WHEN EXISTS (SELECT 1 FROM dbo.[user]) THEN 1 ELSE 0 END)
	`).Scan(&hasUsers); err != nil {
		return err
	}
	if !hasUsers {
		hash, err := bcrypt.GenerateFromPassword([]byte("admin"), 10)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO dbo.[user] (username, password, role, is_admin)
			VALUES (N'admin', @p1, 'admin', 1)
		`, string(hash)); err != nil {
			return err
		}
	}
	for _, ip := range defaultAllowedIPs {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO dbo.allowed_ips (ip)
			SELECT @p1 WHERE NOT EXISTS (SELECT 1 FROM dbo.allowed_ips WITH (UPDLOCK, HOLDLOCK) WHERE ip = @p1)
		`, ip); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func affected(result sql.Result, err error) (bool, error) {
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count > 0, err
}
