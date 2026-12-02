// Command nimbus-operator reconciles Nimbus custom resources without pulling
// the large Kubernetes client dependency graph into the emulator image. It
// uses the stable Kubernetes REST API and server-side apply directly.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// licenseStatus is the deliberately small HTTP contract consumed from
// GET /api/v1/license. Keeping it local preserves the operator's standalone
// module/image boundary without importing emulator internal packages.
type licenseStatus struct {
	Tier        string   `json:"tier"`
	State       string   `json:"state"`
	Enforcement string   `json:"enforcement"`
	Features    []string `json:"features"`
}

const (
	licenseModeEnforce = "enforce"
	licenseStateActive = "active"
	licenseStateGrace  = "grace"
	operatorFeature    = "operator"
)

const (
	apiGroup     = "platform.nimbus.dev"
	apiVersion   = "v1alpha1"
	finalizer    = "platform.nimbus.dev/finalizer"
	defaultImage = "ghcr.io/nimbus-all-cloud/emulator:latest"
)

type metadata struct {
	Name              string   `json:"name"`
	Namespace         string   `json:"namespace"`
	UID               string   `json:"uid"`
	Generation        int64    `json:"generation"`
	DeletionTimestamp string   `json:"deletionTimestamp"`
	Finalizers        []string `json:"finalizers"`
}

type customResource struct {
	APIVersion string         `json:"apiVersion"`
	Kind       string         `json:"kind"`
	Metadata   metadata       `json:"metadata"`
	Spec       map[string]any `json:"spec"`
	Status     map[string]any `json:"status"`
}

type listResponse struct {
	Items []customResource `json:"items"`
}

type apiClient struct {
	base, token string
	http        *http.Client
}

func (c *apiClient) request(ctx context.Context, method, path, contentType string, body any) (int, []byte, error) {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		reader = strings.NewReader(string(raw))
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.base, "/")+path, reader)
	if err != nil {
		return 0, nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	return res.StatusCode, raw, err
}

type kubeClient struct {
	*apiClient
	namespace string
}

func inClusterClient(namespace string) (*kubeClient, error) {
	host, port := strings.TrimSpace(os.Getenv("KUBERNETES_SERVICE_HOST")), strings.TrimSpace(os.Getenv("KUBERNETES_SERVICE_PORT"))
	if host == "" || port == "" {
		return nil, errors.New("KUBERNETES_SERVICE_HOST/PORT are required")
	}
	token, err := os.ReadFile("/var/run/secrets/kubernetes.io/serviceaccount/token")
	if err != nil {
		return nil, err
	}
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if ca, readErr := os.ReadFile("/var/run/secrets/kubernetes.io/serviceaccount/ca.crt"); readErr == nil {
		pool.AppendCertsFromPEM(ca)
	}
	return &kubeClient{apiClient: &apiClient{
		base: "https://" + host + ":" + port, token: strings.TrimSpace(string(token)),
		http: &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}},
	}, namespace: namespace}, nil
}

func (c *kubeClient) resourcePath(plural, name string) string {
	base := "/apis/" + apiGroup + "/" + apiVersion + "/namespaces/" + c.namespace + "/" + plural
	if name != "" {
		base += "/" + name
	}
	return base
}

func (c *kubeClient) list(ctx context.Context, plural string) ([]customResource, error) {
	status, raw, err := c.request(ctx, http.MethodGet, c.resourcePath(plural, ""), "", nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("list %s: HTTP %d: %s", plural, status, strings.TrimSpace(string(raw)))
	}
	var response listResponse
	if err := json.Unmarshal(raw, &response); err != nil {
		return nil, err
	}
	return response.Items, nil
}

func (c *kubeClient) merge(ctx context.Context, plural, name, suffix string, body any) error {
	status, raw, err := c.request(ctx, http.MethodPatch, c.resourcePath(plural, name)+suffix, "application/merge-patch+json", body)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("patch %s/%s: HTTP %d: %s", plural, name, status, strings.TrimSpace(string(raw)))
	}
	return nil
}

func (c *kubeClient) apply(ctx context.Context, path string, body any) error {
	status, raw, err := c.request(ctx, http.MethodPatch, path+"?fieldManager=nimbus-operator&force=true", "application/apply-patch+yaml", body)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("server-side apply %s: HTTP %d: %s", path, status, strings.TrimSpace(string(raw)))
	}
	return nil
}

type nimbusClient struct {
	*apiClient
}

func operatorLicenseAllowed(status licenseStatus) error {
	if status.Enforcement != licenseModeEnforce {
		return nil
	}
	active := status.State == licenseStateActive || status.State == licenseStateGrace
	for _, feature := range status.Features {
		if feature == operatorFeature && active {
			return nil
		}
	}
	return fmt.Errorf("Kubernetes operator requires %s in active/grace state (tier=%s state=%s)",
		operatorFeature, status.Tier, status.State)
}

func (c *nimbusClient) waitForOperatorLicense(ctx context.Context) error {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	var lastErr error
	for {
		raw, err := c.call(ctx, "", http.MethodGet, "/api/v1/license", nil, http.StatusOK)
		if err == nil {
			var status licenseStatus
			if decodeErr := json.Unmarshal(raw, &status); decodeErr != nil {
				return fmt.Errorf("decode Nimbus license status: %w", decodeErr)
			}
			return operatorLicenseAllowed(status)
		}
		lastErr = err
		select {
		case <-ctx.Done():
			return fmt.Errorf("Nimbus license check did not become ready: %v: %w", lastErr, ctx.Err())
		case <-ticker.C:
		}
	}
}

func (c *nimbusClient) call(ctx context.Context, workspace, method, path string, body any, accepted ...int) ([]byte, error) {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = strings.NewReader(string(raw))
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.base, "/")+path, reader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if workspace != "" {
		req.Header.Set("X-Nimbus-Workspace", workspace)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	for _, status := range accepted {
		if res.StatusCode == status {
			return raw, nil
		}
	}
	return nil, fmt.Errorf("Nimbus %s %s: HTTP %d: %s", method, path, res.StatusCode, strings.TrimSpace(string(raw)))
}

type controller struct {
	kube   *kubeClient
	nimbus *nimbusClient
	logger *slog.Logger
	image  string
}

var resources = []struct {
	plural string
	fn     func(*controller, context.Context, customResource) error
}{
	{"nimbusinstances", (*controller).reconcileInstance},
	{"nimbusworkspaces", (*controller).reconcileWorkspace},
	{"nimbussnapshots", (*controller).reconcileSnapshot},
	{"nimbuschaosrules", (*controller).reconcileChaosRule},
}

func (c *controller) run(ctx context.Context, interval time.Duration) error {
	if err := c.reconcileAll(ctx); err != nil {
		c.logger.Warn("operator reconciliation", "err", err)
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if err := c.reconcileAll(ctx); err != nil {
				c.logger.Warn("operator reconciliation", "err", err)
			}
		}
	}
}

func (c *controller) reconcileAll(ctx context.Context) error {
	var errs []string
	for _, resource := range resources {
		items, err := c.kube.list(ctx, resource.plural)
		if err != nil {
			errs = append(errs, err.Error())
			continue
		}
		for _, item := range items {
			if err := resource.fn(c, ctx, item); err != nil {
				c.setStatus(ctx, resource.plural, item, false, err.Error(), nil)
				errs = append(errs, item.Kind+"/"+item.Metadata.Name+": "+err.Error())
			}
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

func hasFinalizer(object customResource) bool {
	for _, value := range object.Metadata.Finalizers {
		if value == finalizer {
			return true
		}
	}
	return false
}

func (c *controller) ensureFinalizer(ctx context.Context, plural string, object customResource) (bool, error) {
	if hasFinalizer(object) {
		return false, nil
	}
	finalizers := append(append([]string{}, object.Metadata.Finalizers...), finalizer)
	return true, c.kube.merge(ctx, plural, object.Metadata.Name, "", map[string]any{"metadata": map[string]any{"finalizers": finalizers}})
}

func (c *controller) removeFinalizer(ctx context.Context, plural string, object customResource) error {
	finalizers := []string{}
	for _, value := range object.Metadata.Finalizers {
		if value != finalizer {
			finalizers = append(finalizers, value)
		}
	}
	return c.kube.merge(ctx, plural, object.Metadata.Name, "", map[string]any{"metadata": map[string]any{"finalizers": finalizers}})
}

func (c *controller) setStatus(ctx context.Context, plural string, object customResource, ready bool, message string, extra map[string]any) {
	status := map[string]any{
		"observedGeneration": object.Metadata.Generation,
		"conditions": []any{map[string]any{
			"type": "Ready", "status": ternary(ready, "True", "False"),
			"reason": ternary(ready, "Reconciled", "ReconcileFailed"), "message": message,
			"lastTransitionTime": time.Now().UTC().Format(time.RFC3339),
		}},
	}
	for key, value := range extra {
		status[key] = value
	}
	if err := c.kube.merge(ctx, plural, object.Metadata.Name, "/status", map[string]any{"status": status}); err != nil {
		c.logger.Warn("operator status update", "kind", object.Kind, "name", object.Metadata.Name, "err", err)
	}
}

func ternary(condition bool, yes, no string) string {
	if condition {
		return yes
	}
	return no
}

func (c *controller) reconcileInstance(ctx context.Context, object customResource) error {
	if object.Metadata.DeletionTimestamp != "" {
		return c.removeFinalizer(ctx, "nimbusinstances", object)
	}
	if added, err := c.ensureFinalizer(ctx, "nimbusinstances", object); err != nil || added {
		return err
	}
	name, namespace := object.Metadata.Name, object.Metadata.Namespace
	if namespace == "" {
		namespace = c.kube.namespace
	}
	image := stringValue(object.Spec, "image", c.image)
	replicas := int32(numberValue(object.Spec, "replicas", 1))
	databaseSecret := stringValue(object.Spec, "databaseURLSecret", "")
	logLevel, err := instanceLogLevel(object.Spec)
	if err != nil {
		return err
	}
	if replicas > 1 && databaseSecret == "" {
		return errors.New("replicas greater than one require spec.databaseURLSecret for shared PostgreSQL state")
	}
	labels := map[string]any{"app.kubernetes.io/name": "nimbus", "app.kubernetes.io/instance": name, "app.kubernetes.io/managed-by": "nimbus-operator"}
	ownerReferences := []any{map[string]any{
		"apiVersion": apiGroup + "/" + apiVersion, "kind": "NimbusInstance",
		"name": name, "uid": object.Metadata.UID, "controller": true, "blockOwnerDeletion": true,
	}}
	env := []any{
		map[string]any{"name": "PORT", "value": "1704"},
		map[string]any{"name": "PERSIST_STATE", "value": "1"},
		map[string]any{"name": "NIMBUS_LOG_LEVEL", "value": logLevel},
	}
	if databaseSecret != "" {
		env = append(env, map[string]any{"name": "DATABASE_URL", "valueFrom": map[string]any{"secretKeyRef": map[string]any{"name": databaseSecret, "key": "DATABASE_URL"}}})
	}
	deployment := map[string]any{
		"apiVersion": "apps/v1", "kind": "Deployment", "metadata": map[string]any{"name": name, "namespace": namespace, "labels": labels, "ownerReferences": ownerReferences},
		"spec": map[string]any{"replicas": replicas, "selector": map[string]any{"matchLabels": labels}, "template": map[string]any{
			"metadata": map[string]any{"labels": labels}, "spec": map[string]any{"containers": []any{map[string]any{
				"name": "nimbus", "image": image, "ports": []any{map[string]any{"name": "http", "containerPort": 1704}}, "env": env,
				"readinessProbe": map[string]any{"httpGet": map[string]any{"path": "/api/v1/ready", "port": "http"}},
				"livenessProbe":  map[string]any{"httpGet": map[string]any{"path": "/api/v1/health", "port": "http"}},
			}}},
		}},
	}
	service := map[string]any{
		"apiVersion": "v1", "kind": "Service", "metadata": map[string]any{"name": name, "namespace": namespace, "labels": labels, "ownerReferences": ownerReferences},
		"spec": map[string]any{"selector": labels, "ports": []any{map[string]any{"name": "http", "port": 1704, "targetPort": "http"}}, "type": stringValue(object.Spec, "serviceType", "ClusterIP")},
	}
	if err := c.kube.apply(ctx, "/apis/apps/v1/namespaces/"+namespace+"/deployments/"+name, deployment); err != nil {
		return err
	}
	if err := c.kube.apply(ctx, "/api/v1/namespaces/"+namespace+"/services/"+name, service); err != nil {
		return err
	}
	c.setStatus(ctx, "nimbusinstances", object, true, "Deployment and Service applied", map[string]any{"endpoint": "http://" + name + "." + namespace + ".svc:1704"})
	return nil
}

func (c *controller) reconcileWorkspace(ctx context.Context, object customResource) error {
	name := object.Metadata.Name
	if object.Metadata.DeletionTimestamp != "" {
		_, err := c.nimbus.call(ctx, "", http.MethodDelete, "/api/v1/workspaces/"+name, nil, http.StatusNoContent, http.StatusNotFound)
		if err != nil {
			return err
		}
		return c.removeFinalizer(ctx, "nimbusworkspaces", object)
	}
	if added, err := c.ensureFinalizer(ctx, "nimbusworkspaces", object); err != nil || added {
		return err
	}
	createPayload := map[string]any{"name": name, "display_name": stringValue(object.Spec, "displayName", name), "description": stringValue(object.Spec, "description", ""), "owner": stringValue(object.Spec, "owner", "")}
	if _, err := c.nimbus.call(ctx, "", http.MethodPost, "/api/v1/workspaces", createPayload, http.StatusCreated, http.StatusConflict); err != nil {
		return err
	}
	updatePayload := map[string]any{"display_name": createPayload["display_name"], "description": createPayload["description"]}
	if _, err := c.nimbus.call(ctx, "", http.MethodPatch, "/api/v1/workspaces/"+name, updatePayload, http.StatusOK); err != nil {
		return err
	}
	c.setStatus(ctx, "nimbusworkspaces", object, true, "Workspace reconciled", map[string]any{"workspace": name})
	return nil
}

func (c *controller) reconcileSnapshot(ctx context.Context, object customResource) error {
	workspace := stringValue(object.Spec, "workspace", "default")
	name := stringValue(object.Spec, "podName", object.Metadata.Name)
	if object.Metadata.DeletionTimestamp != "" {
		_, err := c.nimbus.call(ctx, workspace, http.MethodDelete, "/api/v1/pods/"+name, nil, http.StatusNoContent, http.StatusNotFound)
		if err != nil {
			return err
		}
		return c.removeFinalizer(ctx, "nimbussnapshots", object)
	}
	if added, err := c.ensureFinalizer(ctx, "nimbussnapshots", object); err != nil || added {
		return err
	}
	_, err := c.nimbus.call(ctx, workspace, http.MethodPost, "/api/v1/pods", map[string]any{"name": name, "description": stringValue(object.Spec, "description", "")}, http.StatusCreated, http.StatusConflict)
	if err != nil {
		return err
	}
	if boolValue(object.Spec, "load", false) {
		if _, err := c.nimbus.call(ctx, workspace, http.MethodPost, "/api/v1/pods/"+name+"/load?force=true", nil, http.StatusOK); err != nil {
			return err
		}
	}
	c.setStatus(ctx, "nimbussnapshots", object, true, "State pod reconciled", map[string]any{"workspace": workspace, "podName": name})
	return nil
}

func (c *controller) reconcileChaosRule(ctx context.Context, object customResource) error {
	workspace := stringValue(object.Spec, "workspace", "default")
	externalID := int64(numberValue(object.Status, "externalID", 0))
	if object.Metadata.DeletionTimestamp != "" {
		if externalID > 0 {
			_, err := c.nimbus.call(ctx, workspace, http.MethodDelete, "/api/v1/chaos/rules/"+strconv.FormatInt(externalID, 10), nil, http.StatusNoContent, http.StatusNotFound)
			if err != nil {
				return err
			}
		}
		return c.removeFinalizer(ctx, "nimbuschaosrules", object)
	}
	if added, err := c.ensureFinalizer(ctx, "nimbuschaosrules", object); err != nil || added {
		return err
	}
	payload := map[string]any{
		"namespace": stringValue(object.Spec, "namespace", ""), "provider": stringValue(object.Spec, "provider", ""),
		"service": stringValue(object.Spec, "service", ""), "path_pattern": stringValue(object.Spec, "pathPattern", ""),
		"latency_ms": int(numberValue(object.Spec, "latencyMs", 0)), "error_rate": numberValue(object.Spec, "errorRate", 0),
		"error_status": int(numberValue(object.Spec, "errorStatus", 503)), "error_body": stringValue(object.Spec, "errorBody", ""),
		"enabled": boolValue(object.Spec, "enabled", true),
	}
	if externalID == 0 {
		raw, err := c.nimbus.call(ctx, workspace, http.MethodPost, "/api/v1/chaos/rules", payload, http.StatusCreated)
		if err != nil {
			return err
		}
		var created map[string]any
		if err := json.Unmarshal(raw, &created); err != nil {
			return err
		}
		externalID = int64(numberValue(created, "id", 0))
		if externalID == 0 {
			return errors.New("Nimbus chaos API returned no rule id")
		}
	} else if _, err := c.nimbus.call(ctx, workspace, http.MethodPatch, "/api/v1/chaos/rules/"+strconv.FormatInt(externalID, 10), payload, http.StatusOK); err != nil {
		return err
	}
	c.setStatus(ctx, "nimbuschaosrules", object, true, "Chaos rule reconciled", map[string]any{"workspace": workspace, "externalID": externalID})
	return nil
}

func stringValue(values map[string]any, key, fallback string) string {
	if value, ok := values[key].(string); ok && strings.TrimSpace(value) != "" {
		return strings.TrimSpace(value)
	}
	return fallback
}

func numberValue(values map[string]any, key string, fallback float64) float64 {
	switch value := values[key].(type) {
	case float64:
		return value
	case int:
		return float64(value)
	case int64:
		return float64(value)
	default:
		return fallback
	}
}

func boolValue(values map[string]any, key string, fallback bool) bool {
	if value, ok := values[key].(bool); ok {
		return value
	}
	return fallback
}

func instanceLogLevel(values map[string]any) (string, error) {
	level := strings.ToUpper(stringValue(values, "logLevel", "INFO"))
	switch level {
	case "DEBUG", "INFO", "WARN", "ERROR":
		return level, nil
	case "WARNING":
		return "WARN", nil
	default:
		return "", fmt.Errorf("spec.logLevel must be DEBUG, INFO, WARN, or ERROR; got %q", level)
	}
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	namespace := strings.TrimSpace(os.Getenv("POD_NAMESPACE"))
	if configured := strings.TrimSpace(os.Getenv("NIMBUS_OPERATOR_NAMESPACE")); configured != "" {
		namespace = configured
	}
	if namespace == "" {
		namespace = "default"
	}
	kube, err := inClusterClient(namespace)
	if err != nil {
		logger.Error("operator Kubernetes client", "err", err)
		os.Exit(1)
	}
	endpoint, token := strings.TrimSpace(os.Getenv("NIMBUS_ENDPOINT")), strings.TrimSpace(os.Getenv("NIMBUS_ADMIN_TOKEN"))
	if endpoint == "" || token == "" {
		logger.Error("operator requires NIMBUS_ENDPOINT and NIMBUS_ADMIN_TOKEN")
		os.Exit(1)
	}
	interval := 10 * time.Second
	if raw := strings.TrimSpace(os.Getenv("NIMBUS_OPERATOR_RESYNC")); raw != "" {
		if parsed, parseErr := time.ParseDuration(raw); parseErr == nil && parsed >= time.Second {
			interval = parsed
		}
	}
	image := strings.TrimSpace(os.Getenv("NIMBUS_OPERATOR_DEFAULT_IMAGE"))
	if image == "" {
		image = defaultImage
	}
	ctrl := &controller{
		kube: kube, nimbus: &nimbusClient{&apiClient{base: endpoint, token: token, http: &http.Client{Timeout: 30 * time.Second}}},
		logger: logger, image: image,
	}
	licenseContext, cancelLicense := context.WithTimeout(context.Background(), 60*time.Second)
	if err := ctrl.nimbus.waitForOperatorLicense(licenseContext); err != nil {
		cancelLicense()
		logger.Error("operator license", "err", err)
		os.Exit(1)
	}
	cancelLicense()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	logger.Info("nimbus operator ready", "namespace", namespace, "resync", interval)
	if err := ctrl.run(ctx, interval); err != nil && !errors.Is(err, context.Canceled) {
		logger.Error("operator stopped", "err", err)
		os.Exit(1)
	}
}
