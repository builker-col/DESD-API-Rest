package httpapi

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"sync"

	"desd-api/internal/db"
)

// La API limita el tamaño de cada lote; el cliente divide las cargas grandes.
const (
	maxBulkUsers       = 200
	maxBulkMemberships = 500
	maxBulkBodyBytes   = 1 << 20
)

type bulkUser struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Role     string `json:"role"`
	IsActive *bool  `json:"is_active"`
}

type bulkUserResult struct {
	Username string `json:"username"`
	ID       int    `json:"id,omitempty"`
	Status   string `json:"status"` // created, exists, error
	Message  string `json:"message,omitempty"`
}

type bulkMembership struct {
	EmpresaID int    `json:"empresa_id"`
	UserID    int    `json:"user_id"`
	Action    string `json:"action"` // add, remove
}

type bulkMembershipResult struct {
	EmpresaID int    `json:"empresa_id"`
	UserID    int    `json:"user_id"`
	Status    string `json:"status"` // ok, error
	Message   string `json:"message,omitempty"`
}

func decodeBulk(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBulkBodyBytes)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid JSON payload")
		return false
	}
	return true
}

// handleAdminUserBulkCreate crea usuarios en lote. Cada fila tiene su propio
// resultado, en el mismo orden de la petición: un fallo no detiene las demás.
func (s *Server) handleAdminUserBulkCreate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Users []bulkUser `json:"users"`
	}
	if !decodeBulk(w, r, &body) {
		return
	}
	if len(body.Users) == 0 || len(body.Users) > maxBulkUsers {
		writeJSONError(w, http.StatusBadRequest, "users must contain between 1 and "+strconv.Itoa(maxBulkUsers)+" items")
		return
	}

	results := make([]bulkUserResult, len(body.Users))
	seen := map[string]bool{}
	// bcrypt domina el coste, así que se reparte entre los núcleos disponibles.
	slots := make(chan struct{}, min(runtime.GOMAXPROCS(0), 8))
	var wg sync.WaitGroup
	for i, item := range body.Users {
		results[i] = bulkUserResult{Username: item.Username, Status: "error"}
		key := strings.ToLower(item.Username)
		role, roleErr := resolveRoleForCreate(&item.Role, false)
		switch {
		case item.Username == "" || item.Password == "":
			results[i].Message = "Username and password are required"
			continue
		case roleErr != nil:
			results[i].Message = roleErr.Error()
			continue
		case seen[key]:
			results[i].Message = "Username repeated in request"
			continue
		}
		seen[key] = true

		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-slots; wg.Done() }()
			results[i] = s.createBulkUser(r, item, role)
		}()
	}
	wg.Wait()

	created := 0
	for _, result := range results {
		if result.Status == "created" {
			created++
		}
	}
	activityTarget(r, strconv.Itoa(created))
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}

func (s *Server) createBulkUser(r *http.Request, item bulkUser, role string) bulkUserResult {
	result := bulkUserResult{Username: item.Username, Status: "error"}
	if existing, _ := s.store.GetUserByUsername(r.Context(), item.Username); existing != nil {
		result.Status, result.ID, result.Message = "exists", existing.ID, "Username already exists."
		return result
	}
	active := item.IsActive == nil || *item.IsActive
	user, err := s.store.CreateUser(r.Context(), item.Username, item.Password, role, active)
	if err != nil {
		slog.Error("no se pudo crear usuario del lote", "username", item.Username, "error", err)
		result.Message = "User could not be created"
		return result
	}
	result.Status, result.ID = "created", user.ID
	return result
}

// handleAdminMembershipBulk asigna y quita personas de proyectos en lote.
// Quitar una membresía inexistente se considera correcto.
func (s *Server) handleAdminMembershipBulk(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Operations []bulkMembership `json:"operations"`
	}
	if !decodeBulk(w, r, &body) {
		return
	}
	if len(body.Operations) == 0 || len(body.Operations) > maxBulkMemberships {
		writeJSONError(w, http.StatusBadRequest, "operations must contain between 1 and "+strconv.Itoa(maxBulkMemberships)+" items")
		return
	}

	results := make([]bulkMembershipResult, len(body.Operations))
	for i, op := range body.Operations {
		results[i] = s.applyMembership(r, op)
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}

func (s *Server) applyMembership(r *http.Request, op bulkMembership) bulkMembershipResult {
	result := bulkMembershipResult{EmpresaID: op.EmpresaID, UserID: op.UserID, Status: "error"}
	if op.EmpresaID <= 0 || op.UserID <= 0 {
		result.Message = "Invalid empresa_id or user_id"
		return result
	}

	var action string
	var err error
	switch op.Action {
	case "add":
		action = "empresa_member_updated"
		active := true
		var member *db.EmpresaMember
		member, err = s.store.SetEmpresaMember(r.Context(), op.EmpresaID, op.UserID, "", &active)
		if err == nil && member == nil {
			result.Message = "Empresa or user not found"
			return result
		}
	case "remove":
		action = "empresa_member_removed"
		var removed bool
		removed, err = s.store.RemoveEmpresaMember(r.Context(), op.EmpresaID, op.UserID)
		if err == nil && !removed {
			result.Status = "ok"
			return result
		}
	default:
		result.Message = "Invalid action: " + op.Action
		return result
	}
	if err != nil {
		slog.Error("no se pudo aplicar membresía del lote", "empresa_id", op.EmpresaID, "user_id", op.UserID, "error", err)
		result.Message = "Membership could not be updated"
		return result
	}

	// Un evento por cambio, igual que las rutas individuales.
	s.recordActivity(r.Context(), currentUser(r), db.ActivityEvent{
		Action: action, TargetID: strconv.Itoa(op.UserID), HTTPStatus: http.StatusOK,
	})
	result.Status = "ok"
	return result
}
