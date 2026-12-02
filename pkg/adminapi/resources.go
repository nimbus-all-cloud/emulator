package adminapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
)

// --- Deleter registry -------------------------------------------------------

// DeleterFunc removes the named resource from its owning service's
// service-specific tables. Provider agents optionally register one per
// (provider, service) so DELETE /api/v1/resources/{id} performs real cleanup
// in addition to the generic registry row.
type DeleterFunc func(name string) error

// ResourceDeleterFunc removes service-owned state for one registry resource.
// The request context carries authentication and workspace scope. New service
// implementations should use Deps.ResourceDeleters; DeleterFunc and
// RegisterDeleter remain as a compatibility hook for package integrations.
type ResourceDeleterFunc func(ctx context.Context, typ, name string) error

var deleters = struct {
	sync.RWMutex
	m map[string]DeleterFunc
}{m: map[string]DeleterFunc{}}

func deleterKey(provider, service string) string { return provider + "/" + service }

// RegisterDeleter registers a cleanup function for resources of
// (provider, service). It is safe to call from package init or service
// constructors; a later registration for the same key replaces the earlier
// one. A nil fn unregisters.
func RegisterDeleter(provider, service string, fn func(name string) error) {
	deleters.Lock()
	defer deleters.Unlock()
	k := deleterKey(provider, service)
	if fn == nil {
		delete(deleters.m, k)
		return
	}
	deleters.m[k] = fn
}

func lookupDeleter(provider, service string) DeleterFunc {
	deleters.RLock()
	defer deleters.RUnlock()
	return deleters.m[deleterKey(provider, service)]
}

func (d Deps) lookupResourceDeleter(provider, service string) ResourceDeleterFunc {
	if d.ResourceDeleters == nil {
		return nil
	}
	return d.ResourceDeleters[deleterKey(provider, service)]
}

// --- Handlers ---------------------------------------------------------------

// handleListResources serves GET /resources?provider=&service=&q=.
// q is a case-insensitive substring match on resource name or type.
func (d Deps) handleListResources(w http.ResponseWriter, r *http.Request) {
	if d.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "store unavailable")
		return
	}
	q := r.URL.Query()
	resources, err := d.Store.ListResourcesContext(r.Context(), q.Get("provider"), q.Get("service"))
	if err != nil {
		d.logErr("list resources", err)
		writeError(w, http.StatusInternalServerError, "list resources failed")
		return
	}
	if needle := strings.ToLower(strings.TrimSpace(q.Get("q"))); needle != "" {
		filtered := resources[:0]
		for _, res := range resources {
			if strings.Contains(strings.ToLower(res.Name), needle) ||
				strings.Contains(strings.ToLower(res.Type), needle) {
				filtered = append(filtered, res)
			}
		}
		resources = filtered
	}
	if resources == nil {
		resources = []db.Resource{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"resources": resources})
}

// resourceDetail is the GET /resources/{id} response: the registry row with
// attributes decoded into a JSON object (SPEC §8.3).
type resourceDetail struct {
	db.Resource
	Attributes any `json:"attributes"`
}

// splitResourceID parses the canonical "provider/service/type/name" id.
func splitResourceID(id string) (provider, service, typ, name string, err error) {
	// Resource names may themselves contain slashes (for example a canonical
	// Pub/Sub subscription name). Only the first three separators belong to
	// the registry key envelope.
	parts := strings.SplitN(id, "/", 4)
	if len(parts) != 4 {
		return "", "", "", "", fmt.Errorf("resource id must be provider/service/type/name")
	}
	for _, p := range parts {
		if p == "" {
			return "", "", "", "", fmt.Errorf("resource id segments must be non-empty")
		}
	}
	return parts[0], parts[1], parts[2], parts[3], nil
}

type resourceDeleteResponse struct {
	Deleted string `json:"deleted"`
	Note    string `json:"note,omitempty"`
}

type bulkDeleteRequest struct {
	IDs []string `json:"ids"`
}

type bulkDeleteFailure struct {
	ID    string `json:"id"`
	Error string `json:"error"`
}

type bulkDeleteResponse struct {
	Requested int                 `json:"requested"`
	Deleted   []string            `json:"deleted"`
	Failed    []bulkDeleteFailure `json:"failed"`
}

const maxBulkDeleteResources = 1000

// handleGetResource serves GET /resources/{id...}.
func (d Deps) handleGetResource(w http.ResponseWriter, r *http.Request) {
	if d.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "store unavailable")
		return
	}
	id := r.PathValue("id")
	res, err := d.Store.GetResourceContext(r.Context(), id)
	if err != nil {
		d.logErr("get resource", err)
		writeError(w, http.StatusInternalServerError, "get resource failed")
		return
	}
	if res == nil {
		writeError(w, http.StatusNotFound, "resource not found")
		return
	}
	var attrs any
	if err := json.Unmarshal([]byte(res.Attributes), &attrs); err != nil {
		attrs = map[string]any{}
	}
	writeJSON(w, http.StatusOK, resourceDetail{Resource: *res, Attributes: attrs})
}

// deleteResource dispatches to the registered service deleter (when present),
// then drops the generic registry row and any topology links. The status is
// returned separately so single- and bulk-delete handlers share exactly the
// same cleanup semantics and error shapes.
func (d Deps) deleteResource(r *http.Request, id string) (resourceDeleteResponse, int, error) {
	provider, service, typ, name, err := splitResourceID(id)
	if err != nil {
		return resourceDeleteResponse{}, http.StatusBadRequest, err
	}
	res, err := d.Store.GetResourceContext(r.Context(), id)
	if err != nil {
		d.logErr("get resource", err)
		return resourceDeleteResponse{}, http.StatusInternalServerError, fmt.Errorf("get resource failed")
	}
	if res == nil {
		return resourceDeleteResponse{}, http.StatusNotFound, fmt.Errorf("resource not found")
	}

	resp := resourceDeleteResponse{Deleted: id}
	if del := d.lookupResourceDeleter(provider, service); del != nil {
		if err := del(r.Context(), typ, name); err != nil {
			d.logErr("service delete "+id, err)
			return resourceDeleteResponse{}, http.StatusInternalServerError,
				fmt.Errorf("service-level delete failed: %v", err)
		}
	} else if del := lookupDeleter(provider, service); del != nil {
		if err := del(name); err != nil {
			d.logErr("service delete "+id, err)
			return resourceDeleteResponse{}, http.StatusInternalServerError,
				fmt.Errorf("service-level delete failed: %v", err)
		}
	} else {
		resp.Note = "generic registry only"
	}

	if err := d.Store.DeregisterResourceContext(r.Context(), provider, service, typ, name); err != nil {
		d.logErr("deregister "+id, err)
		return resourceDeleteResponse{}, http.StatusInternalServerError, fmt.Errorf("deregister failed")
	}
	if err := d.Store.RemoveLinksForContext(r.Context(), id); err != nil {
		d.logErr("remove links for "+id, err)
	}
	return resp, http.StatusOK, nil
}

// handleDeleteResource serves DELETE /resources/{id...}.
func (d Deps) handleDeleteResource(w http.ResponseWriter, r *http.Request) {
	if d.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "store unavailable")
		return
	}
	resp, status, err := d.deleteResource(r, r.PathValue("id"))
	if err != nil {
		writeError(w, status, err.Error())
		return
	}
	writeJSON(w, status, resp)
}

// handleDeleteResources serves DELETE /resources with an explicit {"ids":
// [...]} body. It is deliberately not an unscoped truncate operation: the
// dashboard must submit the IDs the user selected and every item runs through
// the same owning-service deleter as a single-resource delete.
func (d Deps) handleDeleteResources(w http.ResponseWriter, r *http.Request) {
	if d.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "store unavailable")
		return
	}
	var input bulkDeleteRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if err := decoder.Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		writeError(w, http.StatusBadRequest, "invalid JSON body: expected one object")
		return
	}
	if len(input.IDs) == 0 {
		writeError(w, http.StatusBadRequest, "ids must contain at least one resource id")
		return
	}
	if len(input.IDs) > maxBulkDeleteResources {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("ids exceeds maximum of %d", maxBulkDeleteResources))
		return
	}

	seen := make(map[string]struct{}, len(input.IDs))
	existed := make(map[string]bool, len(input.IDs))
	ids := make([]string, 0, len(input.IDs))
	failed := make([]bulkDeleteFailure, 0)
	for _, id := range input.IDs {
		if _, duplicate := seen[id]; duplicate {
			continue
		}
		seen[id] = struct{}{}
		if strings.TrimSpace(id) == "" {
			failed = append(failed, bulkDeleteFailure{ID: id, Error: "resource id must not be empty"})
			continue
		}
		if _, _, _, _, err := splitResourceID(id); err != nil {
			failed = append(failed, bulkDeleteFailure{ID: id, Error: err.Error()})
			continue
		}
		res, err := d.Store.GetResourceContext(r.Context(), id)
		if err != nil {
			d.logErr("bulk get resource "+id, err)
			failed = append(failed, bulkDeleteFailure{ID: id, Error: "get resource failed"})
			continue
		}
		if res == nil {
			failed = append(failed, bulkDeleteFailure{ID: id, Error: "resource not found"})
			continue
		}
		existed[id] = true
		ids = append(ids, id)
	}

	// Names containing slash-delimited child paths are removed before their
	// parents. Service-level cascade deletion is also supported: if an item
	// existed at the start but a previous delete removed it, the requested end
	// state has been reached and it is reported as deleted.
	sort.SliceStable(ids, func(i, j int) bool {
		return strings.Count(ids[i], "/") > strings.Count(ids[j], "/")
	})
	deleted := make([]string, 0, len(ids))
	for _, id := range ids {
		_, status, err := d.deleteResource(r, id)
		if err == nil || (status == http.StatusNotFound && existed[id]) {
			deleted = append(deleted, id)
			continue
		}
		failed = append(failed, bulkDeleteFailure{ID: id, Error: err.Error()})
	}

	sort.Strings(deleted)
	sort.SliceStable(failed, func(i, j int) bool { return failed[i].ID < failed[j].ID })
	writeJSON(w, http.StatusOK, bulkDeleteResponse{
		Requested: len(seen),
		Deleted:   deleted,
		Failed:    failed,
	})
}
