package httpapi

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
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
		writeJSONError(w, http.StatusConflict, "Empresa could not be updated (codigo_visible may already exist)")
		return
	}
	if empresa == nil {
		writeJSONError(w, http.StatusNotFound, "Empresa not found")
		return
	}
	writeJSON(w, http.StatusOK, empresa)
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

func pathID(w http.ResponseWriter, r *http.Request, name string) (int, bool) {
	id, err := strconv.Atoi(r.PathValue(name))
	if err != nil || id <= 0 {
		writeJSONError(w, http.StatusBadRequest, "Invalid "+name)
		return 0, false
	}
	return id, true
}
