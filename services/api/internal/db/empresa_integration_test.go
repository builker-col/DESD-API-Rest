package db

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"desd-api/internal/version"
)

func TestCreateTaskResolvesEmpresa(t *testing.T) {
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
			// scalar lee un entero; exec ejecuta SQL sin resultado.
			var scalar func(query string, arg any) (int, error)
			var exec func(query string, args ...any) error
			var q map[string]string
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
				scalar = func(query string, arg any) (n int, err error) {
					return n, s.pool.QueryRow(ctx, query, arg).Scan(&n)
				}
				exec = func(query string, args ...any) error {
					_, err := s.pool.Exec(ctx, query, args...)
					return err
				}
				q = map[string]string{
					"empresa":      `INSERT INTO empresa (codigo_visible, nombre, is_active) VALUES ($1, $1, $2) RETURNING id`,
					"member":       `INSERT INTO empresa_usuario (empresa_id, user_id, role) VALUES ($1, $2, 'user')`,
					"of":           `SELECT empresa_id FROM result WHERE id = $1`,
					"default":      `SELECT id FROM empresa WHERE codigo_visible = $1`,
					"purgeStatus":  `DELETE FROM result_status WHERE result_id IN (SELECT id FROM result WHERE user_id = $1)`,
					"purge":        `DELETE FROM result WHERE user_id = $1`,
					"dropEmpresas": `DELETE FROM empresa WHERE codigo_visible LIKE $1`,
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
				scalar = func(query string, arg any) (n int, err error) {
					return n, s.pool.QueryRowContext(ctx, query, arg).Scan(&n)
				}
				exec = func(query string, args ...any) error {
					_, err := s.pool.ExecContext(ctx, query, args...)
					return err
				}
				q = map[string]string{
					"empresa":      `INSERT INTO dbo.empresa (codigo_visible, nombre, is_active) OUTPUT INSERTED.id VALUES (@p1, @p1, @p2)`,
					"member":       `INSERT INTO dbo.empresa_usuario (empresa_id, user_id, role) VALUES (@p1, @p2, 'user')`,
					"of":           `SELECT empresa_id FROM dbo.result WHERE id = @p1`,
					"default":      `SELECT id FROM dbo.empresa WHERE codigo_visible = @p1`,
					"purgeStatus":  `DELETE FROM dbo.result_status WHERE result_id IN (SELECT id FROM dbo.result WHERE user_id = @p1)`,
					"purge":        `DELETE FROM dbo.result WHERE user_id = @p1`,
					"dropEmpresas": `DELETE FROM dbo.empresa WHERE codigo_visible LIKE @p1`,
				}
			}

			suffix := fmt.Sprint(time.Now().UnixNano())
			newEmpresa := func(code string, active bool) int {
				t.Helper()
				var id int
				switch s := store.(type) {
				case *Store:
					check(s.pool.QueryRow(ctx, q["empresa"], code+"-"+suffix, active).Scan(&id))
				case *SQLServerStore:
					check(s.pool.QueryRowContext(ctx, q["empresa"], code+"-"+suffix, active).Scan(&id))
				}
				_, err := store.(modelStore).SetEmpresaModelos(ctx, id, []string{"rode"})
				check(err)
				return id
			}
			user, err := store.CreateUser(ctx, "empresa-"+suffix, "integration-password", RoleUser, true)
			check(err)
			admin, err := store.CreateUser(ctx, "empresa-admin-"+suffix, "integration-password", RoleAdmin, true)
			check(err)
			defer func() {
				for _, id := range []int{user.ID, admin.ID} {
					check(exec(q["purgeStatus"], id))
					check(exec(q["purge"], id))
					_, err := store.DeleteUser(ctx, id)
					check(err)
				}
				check(exec(q["dropEmpresas"], "%-"+suffix))
			}()

			defaultID, err := scalar(q["default"], DefaultEmpresaCode)
			check(err)
			a, b, inactive := newEmpresa("A", true), newEmpresa("B", true), newEmpresa("X", false)
			task := 0
			create := func(userID, empresaID int) (int, error) {
				task++
				resultID, err := store.CreateTask(ctx, fmt.Sprintf("empresa-%s-%d", suffix, task), userID, empresaID, 1, "rode")
				if err != nil {
					return 0, err
				}
				return scalar(q["of"], resultID)
			}
			expect := func(name string, userID, requested, want int) {
				t.Helper()
				got, err := create(userID, requested)
				check(err)
				if got != want {
					t.Fatalf("%s: empresa %d, se esperaba %d", name, got, want)
				}
			}

			expect("sin membresías", user.ID, 0, defaultID)
			check(exec(q["member"], a, user.ID))
			expect("membresía única", user.ID, 0, a)
			expect("explícita con membresía", user.ID, a, a)
			check(exec(q["member"], b, user.ID))
			expect("varias membresías", user.ID, 0, defaultID)
			expect("administrador sin membresía", admin.ID, b, b)
			for name, requested := range map[string]int{"sin membresía": defaultID, "inactiva": inactive, "inexistente": 1 << 30} {
				if _, err := create(user.ID, requested); !errors.Is(err, ErrEmpresaNotAllowed) {
					t.Fatalf("empresa %s: error %v, se esperaba ErrEmpresaNotAllowed", name, err)
				}
			}

			// Un proyecto recién creado no puede subir nada hasta que se le asignen modelos.
			models := store.(modelStore)
			saved, err := models.SetEmpresaModelos(ctx, b, []string{})
			check(err)
			var denied *ModelNotAllowedError
			if _, err := create(admin.ID, b); !errors.As(err, &denied) || len(saved) != 0 {
				t.Fatalf("proyecto sin modelos: guardados %v, error %v", saved, err)
			}
			saved, err = models.SetEmpresaModelos(ctx, b, []string{"tilde", "cude"})
			check(err)
			listed, err := models.ListEmpresaModelos(ctx, b)
			check(err)
			if !slices.Equal(saved, []string{"cude", "tilde"}) || !slices.Equal(listed, saved) {
				t.Fatalf("modelos de B: guardados %v, listados %v", saved, listed)
			}
			upload, err := models.ModelsForUpload(ctx, admin.ID, b)
			check(err)
			if !slices.Equal(upload, saved) {
				t.Fatalf("modelos para subir: %v", upload)
			}
			if got, err := models.ListEmpresaModelos(ctx, 1<<30); err != nil || got != nil {
				t.Fatalf("proyecto inexistente: %v, %v", got, err)
			}
			// Los proyectos anteriores a la migración conservan todos los modelos.
			seeded, err := models.ListEmpresaModelos(ctx, defaultID)
			check(err)
			if len(seeded) != len(AllModels) {
				t.Fatalf("modelos del proyecto por defecto: %v", seeded)
			}

			// Cada archivo registra la versión de la API que lo procesó.
			versioned := store.(interface {
				InsertResultFile(context.Context, int, string, ResultFile) (int, error)
				ListResultFileMetadata(context.Context, int) ([]ResultFile, error)
			})
			taskID := "version-" + suffix
			resultID, err := store.CreateTask(ctx, taskID, admin.ID, b, 1, "cude")
			check(err)
			_, err = versioned.InsertResultFile(ctx, resultID, taskID, ResultFile{Filename: "a.pdf", FilePath: "a.pdf"})
			check(err)
			registered, err := versioned.ListResultFileMetadata(ctx, resultID)
			check(err)
			if len(registered) != 1 || registered[0].APIVersion == nil || *registered[0].APIVersion != version.API {
				t.Fatalf("versión registrada: %+v", registered)
			}

			members := store.(interface {
				ListUserEmpresas(context.Context, int) ([]Empresa, error)
				SetEmpresaMember(context.Context, int, int, string, *bool) (*EmpresaMember, error)
				RemoveEmpresaMember(context.Context, int, int) (bool, error)
				ListEmpresaMembers(context.Context, int) ([]EmpresaMember, error)
				UpdateEmpresa(context.Context, int, *string, *string, *bool) (*Empresa, error)
			})
			usable := func() []int {
				t.Helper()
				list, err := members.ListUserEmpresas(ctx, user.ID)
				check(err)
				ids := []int{}
				for _, e := range list {
					ids = append(ids, e.ID)
				}
				return ids
			}
			if got := usable(); len(got) != 2 || !slices.Contains(got, a) || !slices.Contains(got, b) {
				t.Fatalf("empresas del usuario: %v, se esperaba [%d %d]", got, a, b)
			}
			off := false
			m, err := members.SetEmpresaMember(ctx, b, user.ID, "coordinador", &off)
			check(err)
			if m == nil || m.Role != "coordinador" || m.IsActive || m.Username != user.Username {
				t.Fatalf("membresía actualizada: %+v", m)
			}
			m, err = members.SetEmpresaMember(ctx, b, user.ID, "", nil)
			check(err)
			if m.Role != "coordinador" || m.IsActive {
				t.Fatalf("una actualización vacía cambió la membresía: %+v", m)
			}
			if got := usable(); len(got) != 1 || got[0] != a {
				t.Fatalf("empresas tras desactivar B: %v", got)
			}
			if m, err := members.SetEmpresaMember(ctx, 1<<30, user.ID, "", nil); err != nil || m != nil {
				t.Fatalf("membresía en empresa inexistente: %+v, %v", m, err)
			}
			list, err := members.ListEmpresaMembers(ctx, a)
			check(err)
			if len(list) != 1 || list[0].UserID != user.ID || list[0].Role != DefaultEmpresaMemberRole {
				t.Fatalf("miembros de A: %+v", list)
			}
			nombre := "Renombrada"
			e, err := members.UpdateEmpresa(ctx, a, nil, &nombre, nil)
			check(err)
			if e == nil || e.Nombre != nombre || !e.IsActive {
				t.Fatalf("empresa actualizada: %+v", e)
			}
			if e, err := members.UpdateEmpresa(ctx, 1<<30, nil, &nombre, nil); err != nil || e != nil {
				t.Fatalf("actualizar empresa inexistente: %+v, %v", e, err)
			}
			removed, err := members.RemoveEmpresaMember(ctx, a, user.ID)
			check(err)
			if !removed || len(usable()) != 0 {
				t.Fatal("la membresía en A no se eliminó")
			}
		})
	}
}

type modelStore interface {
	ListEmpresaModelos(context.Context, int) ([]string, error)
	SetEmpresaModelos(context.Context, int, []string) ([]string, error)
	ModelsForUpload(context.Context, int, int) ([]string, error)
}
