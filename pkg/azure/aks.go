package azure

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

// aksService implements SPEC §6 AKS: managedClusters via ARM. Docker mode
// provisions a k3s container; the fallback marks the cluster simulated with
// provisioningState Succeeded (SPEC §8.2).
type aksService struct {
	base
	clusters *armResource
}

func (s *aksService) Name() string { return "aks" }

func (s *aksService) Migrations() []db.Migration { return aksMigrations() }

func newAKSService(b base) *aksService {
	s := &aksService{base: b}
	s.clusters = &armResource{
		base: b, table: "azure_aks_clusters", service: "aks", resType: "aks_cluster",
		providerNS: "Microsoft.ContainerService", typePath: "managedClusters",
		afterPut: func(_ context.Context, sub, rg, name string, body, attrs map[string]any) {
			props := obj(attrs, "properties")
			if _, ok := props["agentPoolProfiles"]; !ok {
				props["agentPoolProfiles"] = []any{map[string]any{
					"name": "agentpool", "count": 1, "vmSize": "Standard_DS2_v2",
					"osType": "Linux", "mode": "System",
				}}
			}
			if str(props, "kubernetesVersion") == "" {
				props["kubernetesVersion"] = "1.29.2"
			}
			dnsPrefix := strOr(props, "dnsPrefix", name)
			props["dnsPrefix"] = dnsPrefix
			location := str(attrs, "location")
			props["fqdn"] = fmt.Sprintf("%s-%s.%s.azmk8s.io", dnsPrefix, shortID()[:6], location)
			props["powerState"] = map[string]any{"code": "Running"}
			s.provision(name, props)
			attrs["properties"] = props
		},
		beforeDelete: func(ctx context.Context, attrs map[string]any) error {
			return s.teardown(ctx, obj(attrs, "properties"))
		},
	}
	return s
}

// provision starts a k3s container when Docker is available; otherwise the
// cluster is simulated with a fake API endpoint.
func (s *aksService) provision(name string, props map[string]any) {
	props["simulated"] = true
	props["apiServerEndpoint"] = "https://" + str(props, "fqdn") + ":443"
	docker := s.deps.Docker
	if docker != nil && docker.Available() {
		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
		defer cancel()
		port, err := docker.AllocPort()
		if err != nil {
			s.log().Warn("azure: aks port allocation failed; simulated", "cluster", name, "err", err)
			return
		}
		id, err := docker.RunK3s(ctx, "nimbus-aks-"+name, port)
		if err != nil {
			s.log().Warn("azure: aks k3s failed readiness; simulated", "cluster", name, "err", err)
			return
		}
		props["simulated"] = false
		props["containerId"] = id
		props["apiServerEndpoint"] = fmt.Sprintf("https://127.0.0.1:%d", port)
		return
	}
}

func (s *aksService) teardown(ctx context.Context, props map[string]any) error {
	docker := s.deps.Docker
	id := str(props, "containerId")
	if id == "" {
		return nil
	}
	if docker == nil || !docker.Available() {
		return fmt.Errorf("Docker unavailable while removing K3s container %s", id)
	}
	cleanupCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := docker.StopRemove(cleanupCtx, id); err != nil {
		return fmt.Errorf("remove K3s container %s: %w", id, err)
	}
	return nil
}

// DeleteResource implements gateway.ResourceDeleter for dashboard/admin
// deletion. It removes both the K3s child and the workspace-scoped AKS row;
// adminapi removes the canonical resource registry row only after this
// returns successfully.
func (s *aksService) DeleteResource(ctx context.Context, typ, name string) error {
	if typ != "aks_cluster" {
		return nil
	}
	_, err := s.clusters.deleteStored(ctx, name)
	return err
}

func (s *aksService) RegisterHTTP(mux *http.ServeMux) {
	s.clusters.register(mux)
	for _, seg := range []string{"resourceGroups", "resourcegroups"} {
		mux.HandleFunc(fmt.Sprintf(
			"POST /subscriptions/{sub}/%s/{rg}/providers/Microsoft.ContainerService/managedClusters/{name}/listClusterUserCredential", seg),
			s.listClusterUserCredential)
	}
}

// listClusterUserCredential returns a simulated kubeconfig credential.
func (s *aksService) listClusterUserCredential(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	row, err := getAttrsRow(r.Context(), s.store(),
		`SELECT name, region, resource_group, attributes FROM azure_aks_clusters WHERE workspace = ? AND name = ?`,
		workspacectx.From(r.Context()), name)
	if err != nil {
		writeARMError(w, http.StatusNotFound, "ResourceNotFound",
			fmt.Sprintf("The Resource 'Microsoft.ContainerService/managedClusters/%s' was not found.", name))
		return
	}
	props := obj(decodeAttrs(row.attrs), "properties")
	endpoint := str(props, "apiServerEndpoint")
	kubeconfig := fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- name: %s
  cluster:
    server: %s
    insecure-skip-tls-verify: true
contexts:
- name: %s
  context:
    cluster: %s
    user: clusterUser
current-context: %s
users:
- name: clusterUser
  user:
    token: %s
`, name, endpoint, name, name, name, strings.Repeat("0", 32))
	writeJSON(w, http.StatusOK, map[string]any{
		"kubeconfigs": []any{map[string]any{
			"name":  "clusterUser",
			"value": kubeconfig,
		}},
	})
}
