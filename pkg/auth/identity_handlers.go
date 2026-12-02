package auth

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
)

func (h *handlers) listGroupMappings(w http.ResponseWriter, r *http.Request) {
	if h.enabled404(w) {
		return
	}
	mappings, err := h.s.ListGroupMappings()
	if err != nil {
		h.s.log.Warn("auth: list group mappings", "err", err)
		writeError(w, http.StatusInternalServerError, "list group mappings failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"mappings": mappings})
}

func (h *handlers) createGroupMapping(w http.ResponseWriter, r *http.Request) {
	if h.enabled404(w) {
		return
	}
	var mapping GroupMapping
	if !decodeBody(w, r, &mapping) {
		return
	}
	created, err := h.s.CreateGroupMapping(mapping)
	if err != nil {
		if isMappingConflict(err) {
			writeError(w, http.StatusConflict, "that provider, group, and workspace mapping already exists")
			return
		}
		if isMappingInputError(err) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		h.s.log.Warn("auth: create group mapping", "err", err)
		writeError(w, http.StatusInternalServerError, "create group mapping failed")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"mapping": created})
}

func (h *handlers) updateGroupMapping(w http.ResponseWriter, r *http.Request) {
	if h.enabled404(w) {
		return
	}
	var mapping GroupMapping
	if !decodeBody(w, r, &mapping) {
		return
	}
	updated, err := h.s.UpdateGroupMapping(r.PathValue("id"), mapping)
	if err != nil {
		switch {
		case errors.Is(err, sql.ErrNoRows):
			writeError(w, http.StatusNotFound, "group mapping not found")
		case isMappingConflict(err):
			writeError(w, http.StatusConflict, "that provider, group, and workspace mapping already exists")
		case isMappingInputError(err):
			writeError(w, http.StatusBadRequest, err.Error())
		default:
			h.s.log.Warn("auth: update group mapping", "err", err)
			writeError(w, http.StatusInternalServerError, "update group mapping failed")
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"mapping": updated})
}

func (h *handlers) deleteGroupMapping(w http.ResponseWriter, r *http.Request) {
	if h.enabled404(w) {
		return
	}
	if err := h.s.DeleteGroupMapping(r.PathValue("id")); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "group mapping not found")
			return
		}
		h.s.log.Warn("auth: delete group mapping", "err", err)
		writeError(w, http.StatusInternalServerError, "delete group mapping failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func isMappingConflict(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique") || strings.Contains(msg, "duplicate")
}

func isMappingInputError(err error) bool {
	msg := err.Error()
	for _, fragment := range []string{"provider must", "group_value", "role must", "workspace", "role or workspace"} {
		if strings.Contains(msg, fragment) {
			return true
		}
	}
	return false
}
