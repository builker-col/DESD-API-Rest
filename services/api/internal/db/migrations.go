package db

import (
	"embed"
	"fmt"
	"io/fs"
	"path"
	"strconv"
	"strings"
)

//go:embed migrations/postgres/*.sql migrations/sqlserver/*.sql
var migrationFiles embed.FS

type migration struct {
	version int
	sql     string
}

func loadMigrations(engine string) ([]migration, error) {
	dir := "migrations/" + engine
	entries, err := fs.ReadDir(migrationFiles, dir)
	if err != nil {
		return nil, err
	}
	migrations := make([]migration, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		prefix, _, _ := strings.Cut(name, "_")
		version, err := strconv.Atoi(prefix)
		if err != nil || version != len(migrations)+1 {
			return nil, fmt.Errorf("invalid migration sequence at %s/%s", dir, name)
		}
		script, err := migrationFiles.ReadFile(path.Join(dir, name))
		if err != nil {
			return nil, err
		}
		migrations = append(migrations, migration{version, string(script)})
	}
	return migrations, nil
}
