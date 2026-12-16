package httpapi

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"desd-api/internal/db"
)

// handleUserEmpresas lista los proyectos que el usuario puede indicar en empresa_id.
func (s *Server) handleUserEmpresas(w http.ResponseWriter, r *http.Request) {
	empresas, err := s.store.ListUserEmpresas(r.Context(), currentUser(r).ID)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, empresas)
}

// handleUserModels devuelve los modelos que el usuario puede llegar a ejecutar:
// los de sus proyectos y, si no tiene exactamente uno, los del proyecto por
// defecto, que es el que recibe sus cargas automáticas.
func (s *Server) handleUserModels(w http.ResponseWriter, r *http.Request) {
	empresas, err := s.store.ListUserEmpresas(r.Context(), currentUser(r).ID)
	if err == nil && len(empresas) != 1 {
		var all []db.Empresa
		all, err = s.store.ListEmpresas(r.Context())
		for _, empresa := range all {
			if empresa.IsDefault {
				empresas = append(empresas, empresa)
			}
		}
	}
	if err != nil {
		slog.Error("no se pudieron consultar los modelos del usuario", "user_id", currentUser(r).ID, "error", err)
		writeJSONError(w, http.StatusInternalServerError, "No se pudieron consultar los modelos.")
		return
	}
	models := []string{}
	for _, empresa := range empresas {
		for _, model := range empresa.Modelos {
			if !slices.Contains(models, model) {
				models = append(models, model)
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"modelos": models})
}

func (s *Server) handleAdminEmpresaList(w http.ResponseWriter, r *http.Request) {
	empresas, err := s.store.ListEmpresas(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, empresas)
}

func (s *Server) handleAdminEmpresaCreate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Codigo   string `json:"codigo_visible"`
		Nombre   string `json:"nombre"`
		IsActive *bool  `json:"is_active"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid JSON payload")
		return
	}
	codigo, nombre := strings.TrimSpace(body.Codigo), strings.TrimSpace(body.Nombre)
	if codigo == "" || nombre == "" {
		writeJSONError(w, http.StatusBadRequest, "codigo_visible and nombre are required")
		return
	}
	active := body.IsActive == nil || *body.IsActive
	empresa, err := s.store.CreateEmpresa(r.Context(), codigo, nombre, active)
	if err != nil {
		writeJSONError(w, http.StatusConflict, "Empresa could not be created (codigo_visible may already exist)")
		return
	}
	activityTarget(r, strconv.Itoa(empresa.ID))
	writeJSON(w, http.StatusCreated, empresa)
}

func (s *Server) handleAdminEmpresaUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "empresa_id")
	if !ok {
		return
	}
	activityTarget(r, strconv.Itoa(id))
	var body struct {
		Codigo   *string `json:"codigo_visible"`
		Nombre   *string `json:"nombre"`
		IsActive *bool   `json:"is_active"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid JSON payload")
		return
	}
	for _, field := range []*string{body.Codigo, body.Nombre} {
		if field != nil {
			if *field = strings.TrimSpace(*field); *field == "" {
				writeJSONError(w, http.StatusBadRequest, "codigo_visible and nombre cannot be empty")
				return
			}
		}
	}
	empresa, err := s.store.UpdateEmpresa(r.Context(), id, body.Codigo, body.Nombre, body.IsActive)
	if err != nil {
		writeJSONError(w, http.StatusConflict, "No se pudo actualizar: el código ya existe o se intentó desactivar el proyecto por defecto.")
		return
	}
	if empresa == nil {
		writeJSONError(w, http.StatusNotFound, "Empresa not found")
		return
	}
	writeJSON(w, http.StatusOK, empresa)
}

// handleAdminEmpresaDefault cambia cuál es el proyecto por defecto.
func (s *Server) handleAdminEmpresaDefault(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "empresa_id")
	if !ok {
		return
	}
	activityTarget(r, strconv.Itoa(id))
	found, err := s.store.SetDefaultEmpresa(r.Context(), id)
	switch {
	case err != nil:
		slog.Error("no se pudo cambiar el proyecto por defecto", "empresa_id", id, "error", err)
		writeJSONError(w, http.StatusInternalServerError, "No se pudo cambiar el proyecto por defecto.")
	case !found:
		writeJSONError(w, http.StatusNotFound, "Empresa not found")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// handleAdminEmpresaDelete borra un proyecto que aún no tiene procesamientos.
func (s *Server) handleAdminEmpresaDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "empresa_id")
	if !ok {
		return
	}
	activityTarget(r, strconv.Itoa(id))
	found, err := s.store.DeleteEmpresa(r.Context(), id)
	switch {
	case errors.Is(err, db.ErrEmpresaDefault):
		writeJSONError(w, http.StatusConflict, "El proyecto por defecto no se puede eliminar.")
	case errors.Is(err, db.ErrEmpresaHasResults):
		writeJSONError(w, http.StatusConflict, "El proyecto tiene procesamientos (cuentan también los eliminados) y no se puede borrar. Puedes desactivarlo.")
	case err != nil:
		slog.Error("no se pudo eliminar el proyecto", "empresa_id", id, "error", err)
		writeJSONError(w, http.StatusInternalServerError, "No se pudo eliminar el proyecto.")
	case !found:
		writeJSONError(w, http.StatusNotFound, "Empresa not found")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) handleAdminEmpresaMembers(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "empresa_id")
	if !ok {
		return
	}
	members, err := s.store.ListEmpresaMembers(r.Context(), id)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, members)
}

func (s *Server) handleAdminEmpresaMemberSet(w http.ResponseWriter, r *http.Request) {
	empresaID, ok := pathID(w, r, "empresa_id")
	if !ok {
		return
	}
	userID, ok := pathID(w, r, "user_id")
	if !ok {
		return
	}
	activityTarget(r, strconv.Itoa(userID))
	var body struct {
		Role     string `json:"role"`
		IsActive *bool  `json:"is_active"`
	}
	// El cuerpo es opcional: sin él se crea o reactiva la membresía.
	if r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSONError(w, http.StatusBadRequest, "Invalid JSON payload")
			return
		}
	}
	member, err := s.store.SetEmpresaMember(r.Context(), empresaID, userID, strings.TrimSpace(body.Role), body.IsActive)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if member == nil {
		writeJSONError(w, http.StatusNotFound, "Empresa or user not found")
		return
	}
	writeJSON(w, http.StatusOK, member)
}

func (s *Server) handleAdminEmpresaMemberRemove(w http.ResponseWriter, r *http.Request) {
	empresaID, ok := pathID(w, r, "empresa_id")
	if !ok {
		return
	}
	userID, ok := pathID(w, r, "user_id")
	if !ok {
		return
	}
	activityTarget(r, strconv.Itoa(userID))
	removed, err := s.store.RemoveEmpresaMember(r.Context(), empresaID, userID)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !removed {
		writeJSONError(w, http.StatusNotFound, "Membership not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleAdminEmpresaModels lista los modelos asignados a un proyecto.
func (s *Server) handleAdminEmpresaModels(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "empresa_id")
	if !ok {
		return
	}
	models, err := s.store.ListEmpresaModelos(r.Context(), id)
	writeModels(w, models, err)
}

// handleAdminEmpresaModelsSet reemplaza los modelos de un proyecto; una lista vacía los quita todos.
func (s *Server) handleAdminEmpresaModelsSet(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "empresa_id")
	if !ok {
		return
	}
	activityTarget(r, strconv.Itoa(id))
	var body struct {
		Modelos *[]string `json:"modelos"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Modelos == nil {
		writeJSONError(w, http.StatusBadRequest, `Invalid JSON payload: "modelos" is required`)
		return
	}
	models := []string{}
	for _, raw := range *body.Modelos {
		model := strings.ToLower(strings.TrimSpace(raw))
		if !slices.Contains(db.AllModels, model) {
			writeJSONError(w, http.StatusBadRequest, "Invalid model: "+raw)
			return
		}
		if !slices.Contains(models, model) {
			models = append(models, model)
		}
	}
	saved, err := s.store.SetEmpresaModelos(r.Context(), id, models)
	writeModels(w, saved, err)
}

func writeModels(w http.ResponseWriter, models []string, err error) {
	switch {
	case err != nil:
		writeJSONError(w, http.StatusInternalServerError, err.Error())
	case models == nil:
		writeJSONError(w, http.StatusNotFound, "Empresa not found")
	default:
		writeJSON(w, http.StatusOK, map[string]any{"modelos": models})
	}
}

func pathID(w http.ResponseWriter, r *http.Request, name string) (int, bool) {
	id, err := strconv.Atoi(r.PathValue(name))
	if err != nil || id <= 0 {
		writeJSONError(w, http.StatusBadRequest, "Invalid "+name)
		return 0, false
	}
	return id, true
}
