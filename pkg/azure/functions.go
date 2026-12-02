package azure

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/dockerx"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

// functionsService implements SPEC §6 Azure Functions: function apps via ARM
// (Microsoft.Web/sites) plus HTTP trigger invoke. Docker mode runs the app's
// configured image and forwards invocations; without Docker every app is
// simulated (SPEC §8.2).
type functionsService struct {
	base
	apps *armResource
}

func (s *functionsService) Name() string { return "functions" }

func (s *functionsService) Migrations() []db.Migration { return functionsMigrations() }

func newFunctionsService(b base) *functionsService {
	s := &functionsService{base: b}
	s.apps = &armResource{
		base: b, table: "azure_function_apps", service: "functions", resType: "function_app",
		providerNS: "Microsoft.Web", typePath: "sites",
		afterPut: func(_ context.Context, sub, rg, name string, body, attrs map[string]any) {
			props := obj(attrs, "properties")
			if _, ok := attrs["kind"]; !ok {
				attrs["kind"] = "functionapp"
			}
			props["defaultHostName"] = name + ".azurewebsites.net"
			if _, ok := props["state"]; !ok {
				props["state"] = "Running"
			}
			if _, ok := props["functions"]; !ok {
				props["functions"] = []any{}
			}
			s.provision(name, props)
			attrs["properties"] = props
		},
		beforeDelete: func(ctx context.Context, attrs map[string]any) error {
			return s.teardown(ctx, obj(attrs, "properties"))
		},
	}
	return s
}

// provision starts the function app container when Docker is available and
// an image is configured; otherwise the app is marked simulated.
func (s *functionsService) provision(name string, props map[string]any) {
	image := str(props, "image")
	if image == "" {
		if fx := str(props, "linuxFxVersion"); len(fx) > 7 && fx[:7] == "DOCKER|" {
			image = fx[7:]
		}
	}
	docker := s.deps.Docker
	if docker != nil && docker.Available() && image != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		port, err := docker.AllocPort()
		if err != nil {
			props["simulated"] = true
			s.log().Warn("azure: function app port allocation failed; simulated", "app", name, "err", err)
			return
		}
		id, err := docker.RunContainer(ctx, dockerx.ContainerSpec{
			Image:       image,
			Name:        "nimbus-func-" + name,
			ExposedPort: "80/tcp",
			HostPort:    port,
		})
		if err != nil {
			props["simulated"] = true
			s.log().Warn("azure: function app container start failed; simulated", "app", name, "err", err)
			return
		}
		props["simulated"] = false
		props["containerId"] = id
		props["endpoint"] = fmt.Sprintf("http://127.0.0.1:%d", port)
		return
	}
	props["simulated"] = true
}

func (s *functionsService) teardown(ctx context.Context, props map[string]any) error {
	docker := s.deps.Docker
	id := str(props, "containerId")
	if id == "" {
		return nil
	}
	if docker == nil || !docker.Available() {
		return fmt.Errorf("Docker unavailable while removing function container %s", id)
	}
	cleanupCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := docker.StopRemove(cleanupCtx, id); err != nil {
		return fmt.Errorf("remove function container %s: %w", id, err)
	}
	return nil
}

// DeleteResource removes a persistent function-app child and its ARM row
// before adminapi removes the canonical registry entry.
func (s *functionsService) DeleteResource(ctx context.Context, typ, name string) error {
	if typ != "function_app" {
		return nil
	}
	_, err := s.apps.deleteStored(ctx, name)
	return err
}

func (s *functionsService) RegisterHTTP(mux *http.ServeMux) {
	s.apps.register(mux)
	for _, seg := range []string{"resourceGroups", "resourcegroups"} {
		pfx := fmt.Sprintf("/subscriptions/{sub}/%s/{rg}/providers/Microsoft.Web/sites/{name}", seg)
		mux.HandleFunc("PUT "+pfx+"/functions/{fn}", s.putFunction)
		mux.HandleFunc("GET "+pfx+"/functions/{fn}", s.getFunction)
		mux.HandleFunc("GET "+pfx+"/functions", s.listFunctions)
		mux.HandleFunc("POST "+pfx+"/functions/{fn}/invoke", s.invoke)
	}
}

func (s *functionsService) appAttrs(ctx context.Context, name string) (map[string]any, error) {
	row, err := getAttrsRow(ctx, s.store(),
		`SELECT name, region, resource_group, attributes FROM azure_function_apps WHERE workspace = ? AND name = ?`,
		workspacectx.From(ctx), name)
	if err != nil {
		return nil, err
	}
	return decodeAttrs(row.attrs), nil
}

// saveAppFunctions persists the functions list back into the app row and
// refreshes the registry entry.
func (s *functionsService) saveAppFunctions(ctx context.Context, name string, attrs map[string]any) error {
	st := s.store()
	attrsJSON := mustJSON(attrs)
	if _, err := st.DB().Exec(st.Rebind(
		`UPDATE azure_function_apps SET attributes = ?, updated_at = ? WHERE workspace = ? AND name = ?`),
		attrsJSON, s.now(ctx), workspacectx.From(ctx), name); err != nil {
		return err
	}
	region := str(attrs, "location")
	return st.RegisterResourceContext(ctx, resourceFor("functions", "function_app", name, region, attrsJSON))
}

func findFunction(props map[string]any, fn string) (map[string]any, int) {
	fns, _ := props["functions"].([]any)
	for i, raw := range fns {
		if f, ok := raw.(map[string]any); ok && str(f, "name") == fn {
			return f, i
		}
	}
	return nil, -1
}

func (s *functionsService) putFunction(w http.ResponseWriter, r *http.Request) {
	app, fn := r.PathValue("name"), r.PathValue("fn")
	attrs, err := s.appAttrs(r.Context(), app)
	if err != nil {
		writeARMError(w, http.StatusNotFound, "ResourceNotFound",
			fmt.Sprintf("The Resource 'Microsoft.Web/sites/%s' under resource group '%s' was not found.", app, r.PathValue("rg")))
		return
	}
	body, err := readJSONBody(r)
	if err != nil {
		writeARMError(w, http.StatusBadRequest, "InvalidRequestContent", err.Error())
		return
	}
	props := obj(attrs, "properties")
	fns, _ := props["functions"].([]any)
	entry := map[string]any{
		"name":    fn,
		"trigger": strOr(obj(body, "properties"), "trigger", "http"),
		"route":   strOr(obj(body, "properties"), "route", fn),
	}
	if _, idx := findFunction(props, fn); idx >= 0 {
		fns[idx] = entry
	} else {
		fns = append(fns, entry)
	}
	props["functions"] = fns
	attrs["properties"] = props
	if err := s.saveAppFunctions(r.Context(), app, attrs); err != nil {
		writeARMError(w, http.StatusInternalServerError, "InternalServerError", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":   str(attrs, "id") + "/functions/" + fn,
		"name": fn,
		"type": "Microsoft.Web/sites/functions",
		"properties": map[string]any{
			"trigger":           entry["trigger"],
			"route":             entry["route"],
			"invokeUrlTemplate": "https://" + str(props, "defaultHostName") + "/api/" + str(entry, "route"),
		},
	})
}

func (s *functionsService) getFunction(w http.ResponseWriter, r *http.Request) {
	app, fn := r.PathValue("name"), r.PathValue("fn")
	attrs, err := s.appAttrs(r.Context(), app)
	if err != nil {
		writeARMError(w, http.StatusNotFound, "ResourceNotFound",
			fmt.Sprintf("The Resource 'Microsoft.Web/sites/%s' was not found.", app))
		return
	}
	props := obj(attrs, "properties")
	f, idx := findFunction(props, fn)
	if idx < 0 {
		writeARMError(w, http.StatusNotFound, "NotFound",
			fmt.Sprintf("Function '%s' was not found in app '%s'.", fn, app))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":         str(attrs, "id") + "/functions/" + fn,
		"name":       fn,
		"type":       "Microsoft.Web/sites/functions",
		"properties": f,
	})
}

func (s *functionsService) listFunctions(w http.ResponseWriter, r *http.Request) {
	app := r.PathValue("name")
	attrs, err := s.appAttrs(r.Context(), app)
	if err != nil {
		writeARMError(w, http.StatusNotFound, "ResourceNotFound",
			fmt.Sprintf("The Resource 'Microsoft.Web/sites/%s' was not found.", app))
		return
	}
	props := obj(attrs, "properties")
	fns, _ := props["functions"].([]any)
	value := make([]any, 0, len(fns))
	for _, raw := range fns {
		if f, ok := raw.(map[string]any); ok {
			name := str(f, "name")
			value = append(value, map[string]any{
				"id":         str(attrs, "id") + "/functions/" + name,
				"name":       name,
				"type":       "Microsoft.Web/sites/functions",
				"properties": f,
			})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"value": value})
}

// invoke executes an HTTP trigger. Docker-backed apps receive the request at
// their container endpoint; everything else returns a simulated 200 (SPEC §5
// Lambda parity, §8.2 fallback contract).
func (s *functionsService) invoke(w http.ResponseWriter, r *http.Request) {
	app, fn := r.PathValue("name"), r.PathValue("fn")
	attrs, err := s.appAttrs(r.Context(), app)
	if err != nil {
		writeARMError(w, http.StatusNotFound, "ResourceNotFound",
			fmt.Sprintf("The Resource 'Microsoft.Web/sites/%s' was not found.", app))
		return
	}
	props := obj(attrs, "properties")
	if _, idx := findFunction(props, fn); idx < 0 {
		// Emulator leniency: auto-register the trigger on first invoke.
		fns, _ := props["functions"].([]any)
		fns = append(fns, map[string]any{"name": fn, "trigger": "http", "route": fn})
		props["functions"] = fns
		attrs["properties"] = props
		if err := s.saveAppFunctions(r.Context(), app, attrs); err != nil {
			s.log().Warn("azure: auto-register function failed", "app", app, "fn", fn, "err", err)
		}
	}

	if endpoint := str(props, "endpoint"); endpoint != "" && str(props, "containerId") != "" {
		if s.invokeViaContainer(w, r, endpoint, fn) {
			return
		}
		s.log().Warn("azure: function container invoke failed; falling back to simulated",
			"app", app, "fn", fn)
	}

	// Simulated invocation.
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(mustJSON(map[string]any{
		"statusCode": 200,
		"body":       "simulated invocation (no runtime available)",
		"simulated":  true,
		"app":        app,
		"function":   fn,
	})))
}

func (s *functionsService) invokeViaContainer(w http.ResponseWriter, r *http.Request, endpoint, fn string) bool {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"/api/"+fn, r.Body)
	if err != nil {
		return false
	}
	req.Header = r.Header.Clone()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	for k, vals := range resp.Header {
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
	return true
}
