package adminapi

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/nimbus-all-cloud/emulator/pkg/auth"
	"github.com/nimbus-all-cloud/emulator/pkg/licensing"
	"github.com/nimbus-all-cloud/emulator/pkg/workspaces"
)

func (d Deps) workspaceManager() *workspaces.Manager { return workspaces.New(d.Store) }

func (d Deps) authUserExists(username string) (bool, error) {
	username = strings.TrimSpace(username)
	if username == "" {
		return false, nil
	}
	var count int
	err := d.Store.DB().QueryRow(d.Store.Rebind(`SELECT COUNT(*) FROM auth_users WHERE username = ?`), username).Scan(&count)
	return count > 0, err
}

func principalOr401(w http.ResponseWriter, r *http.Request) *auth.Principal {
	p := auth.PrincipalFrom(r)
	if p == nil {
		writeError(w, http.StatusUnauthorized, "authentication required")
	}
	return p
}

func decodeWorkspaceJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if err := dec.Decode(target); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return false
	}
	return true
}

func (d Deps) handleListWorkspaces(w http.ResponseWriter, r *http.Request) {
	p := principalOr401(w, r)
	if p == nil {
		return
	}
	items, err := d.workspaceManager().List(p.Username, p.Role == auth.RoleAdmin)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list workspaces failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"workspaces": items})
}

func (d Deps) handleCreateWorkspace(w http.ResponseWriter, r *http.Request) {
	p := principalOr401(w, r)
	if p == nil {
		return
	}
	if p.Role != auth.RoleAdmin {
		writeError(w, http.StatusForbidden, "admin role required to create workspaces")
		return
	}
	var input struct {
		Name        string `json:"name"`
		DisplayName string `json:"display_name"`
		Description string `json:"description"`
		Owner       string `json:"owner"`
	}
	if !decodeWorkspaceJSON(w, r, &input) {
		return
	}
	if input.Owner == "" {
		input.Owner = p.Username
	}
	if exists, err := d.authUserExists(input.Owner); err != nil {
		writeError(w, http.StatusInternalServerError, "workspace owner lookup failed")
		return
	} else if !exists {
		writeError(w, http.StatusBadRequest, "workspace owner must be an existing user")
		return
	}
	maxNamed := 0
	if d.License != nil {
		status := d.License.Status()
		if status.Enforcement == licensing.ModeEnforce {
			maxNamed = status.MaxWorkspaces
		}
	}
	item, err := d.workspaceManager().CreateWithLimit(input.Name, input.DisplayName, input.Description, input.Owner, maxNamed)
	if err != nil {
		if errors.Is(err, workspaces.ErrWorkspaceLimit) && d.License != nil {
			decision := d.License.AuthorizeWorkspaceCreate(maxNamed)
			writeLicenseHeaders(w, decision)
			writeLicenseDenied(w, decision)
		} else if strings.Contains(strings.ToLower(err.Error()), "unique") {
			writeError(w, http.StatusConflict, "workspace already exists")
		} else {
			writeError(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"workspace": item})
}

func (d Deps) workspaceAccess(w http.ResponseWriter, r *http.Request, manage bool) (*auth.Principal, bool) {
	p := principalOr401(w, r)
	if p == nil {
		return nil, false
	}
	if p.Role == auth.RoleAdmin {
		return p, true
	}
	role, err := d.workspaceManager().Role(r.PathValue("name"), p.Username)
	if err != nil {
		writeError(w, http.StatusForbidden, "workspace membership required")
		return nil, false
	}
	if manage && role != workspaces.RoleAdmin {
		writeError(w, http.StatusForbidden, "workspace admin role required")
		return nil, false
	}
	return p, true
}

func (d Deps) handleGetWorkspace(w http.ResponseWriter, r *http.Request) {
	if _, ok := d.workspaceAccess(w, r, false); !ok {
		return
	}
	item, err := d.workspaceManager().Get(r.PathValue("name"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "get workspace failed")
		return
	}
	if item == nil {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"workspace": item})
}

func (d Deps) handleUpdateWorkspace(w http.ResponseWriter, r *http.Request) {
	if _, ok := d.workspaceAccess(w, r, true); !ok {
		return
	}
	var input struct {
		DisplayName string `json:"display_name"`
		Description string `json:"description"`
	}
	if !decodeWorkspaceJSON(w, r, &input) {
		return
	}
	item, err := d.workspaceManager().Update(r.PathValue("name"), input.DisplayName, input.Description)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "update workspace failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"workspace": item})
}

func (d Deps) handleDeleteWorkspace(w http.ResponseWriter, r *http.Request) {
	if _, ok := d.workspaceAccess(w, r, true); !ok {
		return
	}
	err := d.workspaceManager().Delete(r.PathValue("name"))
	switch {
	case errors.Is(err, workspaces.ErrDefaultWorkspace):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, sql.ErrNoRows):
		writeError(w, http.StatusNotFound, "workspace not found")
	case err != nil:
		writeError(w, http.StatusInternalServerError, "delete workspace failed")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (d Deps) handleWorkspaceMembers(w http.ResponseWriter, r *http.Request) {
	if _, ok := d.workspaceAccess(w, r, false); !ok {
		return
	}
	items, err := d.workspaceManager().Members(r.PathValue("name"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list workspace members failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"members": items})
}

func (d Deps) handlePutWorkspaceMember(w http.ResponseWriter, r *http.Request) {
	if _, ok := d.workspaceAccess(w, r, true); !ok {
		return
	}
	var input struct {
		Role string `json:"role"`
	}
	if !decodeWorkspaceJSON(w, r, &input) {
		return
	}
	username := strings.TrimSpace(r.PathValue("username"))
	if exists, err := d.authUserExists(username); err != nil {
		writeError(w, http.StatusInternalServerError, "workspace member lookup failed")
		return
	} else if !exists {
		writeError(w, http.StatusBadRequest, "workspace member must be an existing user")
		return
	}
	if err := d.workspaceManager().PutMember(r.PathValue("name"), username, input.Role); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (d Deps) handleDeleteWorkspaceMember(w http.ResponseWriter, r *http.Request) {
	if _, ok := d.workspaceAccess(w, r, true); !ok {
		return
	}
	if err := d.workspaceManager().DeleteMember(r.PathValue("name"), r.PathValue("username")); err != nil {
		writeError(w, http.StatusInternalServerError, "delete workspace member failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (d Deps) handleWorkspaceServices(w http.ResponseWriter, r *http.Request) {
	if _, ok := d.workspaceAccess(w, r, false); !ok {
		return
	}
	items, err := d.workspaceManager().Services(r.PathValue("name"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list workspace services failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"services": items})
}

func (d Deps) handlePutWorkspaceService(w http.ResponseWriter, r *http.Request) {
	if _, ok := d.workspaceAccess(w, r, true); !ok {
		return
	}
	var input struct {
		Enabled bool `json:"enabled"`
	}
	if !decodeWorkspaceJSON(w, r, &input) {
		return
	}
	if !catalogKnown(r.PathValue("provider"), r.PathValue("service")) {
		writeError(w, http.StatusBadRequest, "unknown provider service")
		return
	}
	if err := d.workspaceManager().PutService(r.PathValue("name"), r.PathValue("provider"), r.PathValue("service"), input.Enabled); err != nil {
		writeError(w, http.StatusInternalServerError, "update workspace service failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
