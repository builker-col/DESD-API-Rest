package db

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"
)

type empresaAdminStore interface {
	activityTestStore
	SetDefaultEmpresa(context.Context, int) (bool, error)
	DeleteEmpresa(context.Context, int) (bool, error)
	CreateEmpresa(context.Context, string, string, bool) (*Empresa, error)
	UpdateEmpresa(context.Context, int, *string, *string, *bool) (*Empresa, error)
	SetEmpresaMember(context.Context, int, int, string, *bool) (*EmpresaMember, error)
	ListEmpresaMembers(context.Context, int) ([]EmpresaMember, error)
	SetEmpresaModelos(context.Context, int, []string) ([]string, error)
}

func TestDeleteEmpresaPostgres(t *testing.T) {
	dsn := os.Getenv("DESD_TEST_POSTGRES_URI")
	if dsn == "" {
		t.Skip("DESD_TEST_POSTGRES_URI is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	s, err := New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	testEmpresaAdmin(t, ctx, s,
		func(query string, dest ...any) error { return s.pool.QueryRow(ctx, query).Scan(dest...) },
		func(query string) error { _, err := s.pool.Exec(ctx, query); return err }, "true")
}

func TestDeleteEmpresaSQLServer(t *testing.T) {
	dsn := os.Getenv("DESD_TEST_SQLSERVER_URI")
	if dsn == "" {
		t.Skip("DESD_TEST_SQLSERVER_URI is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	s, err := NewSQLServer(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	testEmpresaAdmin(t, ctx, s,
		func(query string, dest ...any) error { return s.pool.QueryRowContext(ctx, query).Scan(dest...) },
		func(query string) error { _, err := s.pool.ExecContext(ctx, query); return err }, "1")
}

func testEmpresaAdmin(t *testing.T, ctx context.Context, s empresaAdminStore,
	row func(string, ...any) error, exec func(string) error, yes string) {
	t.Helper()
	suffix := fmt.Sprint(time.Now().UnixNano())

	user, err := s.CreateUser(ctx, "del-"+suffix, "x", RoleUser, true)
	if err != nil {
		t.Fatal(err)
	}
	empty, err := s.CreateEmpresa(ctx, "EMPTY_"+suffix, "Vacío", true)
	if err != nil {
		t.Fatal(err)
	}
	used, err := s.CreateEmpresa(ctx, "USED_"+suffix, "Usado", true)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int{empty.ID, used.ID} {
		if _, err := s.SetEmpresaMember(ctx, id, user.ID, "", nil); err != nil {
			t.Fatal(err)
		}
		if _, err := s.SetEmpresaModelos(ctx, id, []string{"rode"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.CreateTask(ctx, "task-"+suffix, user.ID, used.ID, 1, "rode"); err != nil {
		t.Fatal(err)
	}

	if found, err := s.DeleteEmpresa(ctx, empty.ID); !found || err != nil {
		t.Fatalf("empty: found=%v err=%v", found, err)
	}
	if found, err := s.DeleteEmpresa(ctx, empty.ID); found || err != nil {
		t.Fatalf("missing: found=%v err=%v", found, err)
	}
	if _, err := s.DeleteEmpresa(ctx, used.ID); !errors.Is(err, ErrEmpresaHasResults) {
		t.Fatalf("used: err=%v", err)
	}
	if members, err := s.ListEmpresaMembers(ctx, used.ID); err != nil || len(members) != 1 {
		t.Fatalf("a rejected delete must keep members: %v %v", members, err)
	}
	var defaultID int
	if err := row(`SELECT id FROM empresa WHERE codigo_visible = 'DEFAULT'`, &defaultID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteEmpresa(ctx, defaultID); !errors.Is(err, ErrEmpresaDefault) {
		t.Fatalf("default: err=%v", err)
	}

	// Cambiar el proyecto por defecto deja exactamente uno.
	defer s.SetDefaultEmpresa(ctx, defaultID)
	if found, err := s.SetDefaultEmpresa(ctx, used.ID); !found || err != nil {
		t.Fatalf("set default: found=%v err=%v", found, err)
	}
	var defaults, current int
	if err := row(`SELECT COUNT(*), MIN(id) FROM empresa WHERE is_default = `+yes, &defaults, &current); err != nil {
		t.Fatal(err)
	}
	if defaults != 1 || current != used.ID {
		t.Fatalf("defaults=%d current=%d, want 1 and %d", defaults, current, used.ID)
	}
	if _, err := s.DeleteEmpresa(ctx, used.ID); !errors.Is(err, ErrEmpresaDefault) {
		t.Fatalf("new default: err=%v", err)
	}
	inactive := false
	if _, err := s.UpdateEmpresa(ctx, used.ID, nil, nil, &inactive); err == nil {
		t.Fatal("the default project must stay active")
	}
	if err := exec(fmt.Sprintf(`UPDATE empresa SET is_default = %s WHERE id = %d`, yes, defaultID)); err == nil {
		t.Fatal("two default projects were allowed")
	}
	// Las cargas sin proyecto van al nuevo por defecto.
	loner, err := s.CreateUser(ctx, "loner-"+suffix, "x", RoleUser, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateTask(ctx, "loner-"+suffix, loner.ID, 0, 1, "rode"); err != nil {
		t.Fatal(err)
	}
	var target int
	if err := row(fmt.Sprintf(`SELECT empresa_id FROM result WHERE user_id = %d`, loner.ID), &target); err != nil || target != used.ID {
		t.Fatalf("implicit project = %d (%v), want %d", target, err, used.ID)
	}
}
