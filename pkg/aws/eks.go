package aws

// EKS emulates the AWS REST-JSON control plane for clusters, managed node
// groups, and add-ons. Cluster creation attempts to start a local k3s server
// when Docker is reachable and otherwise returns an API-compatible simulated
// ACTIVE cluster.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
)

type eksService struct{ svc }

func newEKS(d gateway.Deps) gateway.Service { return &eksService{svc{deps: d}} }

func (s *eksService) Provider() string { return "aws" }
func (s *eksService) Name() string     { return "eks" }
func (s *eksService) Migrations() []db.Migration {
	return nil // canonical state lives in the cross-provider resources table
}

func (s *eksService) RegisterHTTP(mux *http.ServeMux) {
	mux.HandleFunc("POST /clusters", s.createCluster)
	mux.HandleFunc("GET /clusters", s.listClusters)
	mux.HandleFunc("GET /clusters/{cluster}", s.describeCluster)
	mux.HandleFunc("DELETE /clusters/{cluster}", s.deleteCluster)

	mux.HandleFunc("POST /clusters/{cluster}/node-groups", s.createNodegroup)
	mux.HandleFunc("GET /clusters/{cluster}/node-groups", s.listNodegroups)
	mux.HandleFunc("GET /clusters/{cluster}/node-groups/{nodegroup}", s.describeNodegroup)
	mux.HandleFunc("DELETE /clusters/{cluster}/node-groups/{nodegroup}", s.deleteNodegroup)

	mux.HandleFunc("POST /clusters/{cluster}/addons", s.createAddon)
	mux.HandleFunc("GET /clusters/{cluster}/addons", s.listAddons)
	mux.HandleFunc("GET /clusters/{cluster}/addons/{addon}", s.describeAddon)
	mux.HandleFunc("POST /clusters/{cluster}/addons/{addon}/update", s.updateAddon)
	mux.HandleFunc("DELETE /clusters/{cluster}/addons/{addon}", s.deleteAddon)
}

func (s *eksService) eksError(w http.ResponseWriter, status int, typ, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Amzn-Errortype", typ)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"message": message})
}

func writeEKSJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func (s *eksService) readBody(w http.ResponseWriter, r *http.Request) (map[string]any, bool) {
	body := map[string]any{}
	if err := readJSONBody(r, &body); err != nil {
		s.eksError(w, http.StatusBadRequest, "InvalidParameterException", "invalid JSON body: "+err.Error())
		return nil, false
	}
	return body, true
}

func (s *eksService) createCluster(w http.ResponseWriter, r *http.Request) {
	body, ok := s.readBody(w, r)
	if !ok {
		return
	}
	name, _ := body["name"].(string)
	name = strings.TrimSpace(name)
	if name == "" {
		s.eksError(w, http.StatusBadRequest, "InvalidParameterException", "name is required")
		return
	}
	if existing, _, err := s.controlPlaneResource(r.Context(), "eks", "cluster", name); err != nil {
		s.eksError(w, http.StatusInternalServerError, "ServerException", err.Error())
		return
	} else if existing != nil {
		s.eksError(w, http.StatusConflict, "ResourceInUseException", "cluster already exists: "+name)
		return
	}

	clusterARN := arn("eks", s.region(), "cluster/"+name)
	endpoint := fmt.Sprintf("https://%s.%s.eks.nimbus.local", name, s.region())
	cluster := map[string]any{
		"name":            name,
		"arn":             clusterARN,
		"createdAt":       s.nowTS(r.Context()),
		"version":         stringOr(body["version"], "1.31"),
		"endpoint":        endpoint,
		"roleArn":         stringOr(body["roleArn"], arn("iam", "", "role/nimbus-eks")),
		"status":          "ACTIVE",
		"platformVersion": "eks.1",
		"resourcesVpcConfig": mapOr(body["resourcesVpcConfig"], map[string]any{
			"subnetIds": []any{}, "securityGroupIds": []any{},
			"endpointPublicAccess": true, "endpointPrivateAccess": false,
		}),
		"kubernetesNetworkConfig": mapOr(body["kubernetesNetworkConfig"], map[string]any{
			"serviceIpv4Cidr": "10.100.0.0/16", "ipFamily": "ipv4",
		}),
		"certificateAuthority": map[string]any{
			"data": base64.StdEncoding.EncodeToString([]byte("nimbus-eks-local-ca")),
		},
		"identity": map[string]any{"oidc": map[string]any{
			"issuer": endpoint + "/openid/v1",
		}},
		"tags": mapOr(body["tags"], map[string]any{}),
	}

	s.provisionEKS(name, cluster)
	s.register(r.Context(), "eks", "cluster", name, s.region(), cluster)
	writeEKSJSON(w, http.StatusOK, map[string]any{"cluster": cluster})
}

func (s *eksService) provisionEKS(name string, cluster map[string]any) {
	cluster["simulated"] = true
	docker := s.deps.Docker
	if docker == nil || !docker.Available() {
		return
	}
	port, err := docker.AllocPort()
	if err != nil {
		s.deps.LoggerOrDefault().Warn("eks: allocate k3s port failed; simulating", "cluster", name, "err", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	id, err := docker.RunK3s(ctx, "nimbus-eks-"+name, port)
	if err != nil {
		s.deps.LoggerOrDefault().Warn("eks: k3s failed readiness; simulating", "cluster", name, "err", err)
		return
	}
	cluster["simulated"] = false
	cluster["containerId"] = id
	cluster["endpoint"] = fmt.Sprintf("https://127.0.0.1:%d", port)
}

func (s *eksService) listClusters(w http.ResponseWriter, r *http.Request) {
	rows, err := s.controlPlaneRows(r.Context(), "eks", "cluster")
	if err != nil {
		s.eksError(w, http.StatusInternalServerError, "ServerException", err.Error())
		return
	}
	clusters := make([]string, 0, len(rows))
	for _, row := range rows {
		clusters = append(clusters, row.Name)
	}
	writeEKSJSON(w, http.StatusOK, map[string]any{"clusters": clusters})
}

func (s *eksService) describeCluster(w http.ResponseWriter, r *http.Request) {
	_, cluster, err := s.controlPlaneResource(r.Context(), "eks", "cluster", r.PathValue("cluster"))
	if err != nil {
		s.eksError(w, http.StatusInternalServerError, "ServerException", err.Error())
		return
	}
	if cluster == nil {
		s.eksError(w, http.StatusNotFound, "ResourceNotFoundException", "cluster not found: "+r.PathValue("cluster"))
		return
	}
	writeEKSJSON(w, http.StatusOK, map[string]any{"cluster": cluster})
}

func (s *eksService) deleteCluster(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("cluster")
	_, cluster, err := s.controlPlaneResource(r.Context(), "eks", "cluster", name)
	if err != nil {
		s.eksError(w, http.StatusInternalServerError, "ServerException", err.Error())
		return
	}
	if cluster == nil {
		s.eksError(w, http.StatusNotFound, "ResourceNotFoundException", "cluster not found: "+name)
		return
	}
	cluster["status"] = "DELETING"
	if err := s.cleanupCluster(r.Context(), name, cluster); err != nil {
		s.eksError(w, http.StatusInternalServerError, "ServerException", "delete cluster: "+err.Error())
		return
	}
	if err := s.deleteControlPlaneResource(r.Context(), "eks", "cluster", name); err != nil {
		s.eksError(w, http.StatusInternalServerError, "ServerException", "delete cluster: "+err.Error())
		return
	}
	writeEKSJSON(w, http.StatusOK, map[string]any{"cluster": cluster})
}

// DeleteResource implements gateway.ResourceDeleter for dashboard/admin
// deletion. EKS clusters own a Docker K3s child and cascade their node groups
// and add-ons; those side effects must finish before adminapi drops the parent
// registry row. Child resources have no additional service-owned state.
func (s *eksService) DeleteResource(ctx context.Context, typ, name string) error {
	if typ != "cluster" {
		return nil
	}
	_, cluster, err := s.controlPlaneResource(ctx, "eks", "cluster", name)
	if err != nil || cluster == nil {
		return err
	}
	return s.cleanupCluster(ctx, name, cluster)
}

func (s *eksService) cleanupCluster(ctx context.Context, name string, cluster map[string]any) error {
	if id, _ := cluster["containerId"].(string); id != "" {
		if s.deps.Docker == nil || !s.deps.Docker.Available() {
			return fmt.Errorf("Docker unavailable while removing K3s container %s", id)
		}
		cleanupCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if err := s.deps.Docker.StopRemove(cleanupCtx, id); err != nil {
			return fmt.Errorf("remove K3s container %s: %w", id, err)
		}
	}
	return s.deleteEKSChildren(ctx, name)
}

func (s *eksService) deleteEKSChildren(ctx context.Context, cluster string) error {
	rows, err := s.controlPlaneRows(ctx, "eks", "")
	if err != nil {
		return err
	}
	for _, row := range rows {
		if row.Type == "cluster" {
			continue
		}
		attrs := controlPlaneAttrs(row)
		if attrs["clusterName"] == cluster {
			if err := s.deleteControlPlaneResource(ctx, "eks", row.Type, row.Name); err != nil {
				return err
			}
		}
	}
	return nil
}

func eksChildKey(cluster, name string) string { return cluster + ":" + name }

func (s *eksService) requireCluster(ctx context.Context, w http.ResponseWriter, name string) bool {
	row, _, err := s.controlPlaneResource(ctx, "eks", "cluster", name)
	if err != nil {
		s.eksError(w, http.StatusInternalServerError, "ServerException", err.Error())
		return false
	}
	if row == nil {
		s.eksError(w, http.StatusNotFound, "ResourceNotFoundException", "cluster not found: "+name)
		return false
	}
	return true
}

func (s *eksService) createNodegroup(w http.ResponseWriter, r *http.Request) {
	cluster := r.PathValue("cluster")
	if !s.requireCluster(r.Context(), w, cluster) {
		return
	}
	body, ok := s.readBody(w, r)
	if !ok {
		return
	}
	name, _ := body["nodegroupName"].(string)
	if name == "" {
		s.eksError(w, http.StatusBadRequest, "InvalidParameterException", "nodegroupName is required")
		return
	}
	key := eksChildKey(cluster, name)
	if row, _, _ := s.controlPlaneResource(r.Context(), "eks", "nodegroup", key); row != nil {
		s.eksError(w, http.StatusConflict, "ResourceInUseException", "nodegroup already exists: "+name)
		return
	}
	nodegroup := map[string]any{
		"nodegroupName": name, "nodegroupArn": arn("eks", s.region(), "nodegroup/"+cluster+"/"+name+"/"+randHex(8)),
		"clusterName": cluster, "version": stringOr(body["version"], "1.31"), "status": "ACTIVE",
		"createdAt": s.nowTS(r.Context()), "modifiedAt": s.nowTS(r.Context()),
		"subnets":       valueOr(body["subnets"], []any{}),
		"nodeRole":      stringOr(body["nodeRole"], arn("iam", "", "role/nimbus-eks-node")),
		"scalingConfig": mapOr(body["scalingConfig"], map[string]any{"minSize": 1, "maxSize": 2, "desiredSize": 1}),
		"instanceTypes": valueOr(body["instanceTypes"], []any{"t3.medium"}),
		"capacityType":  stringOr(body["capacityType"], "ON_DEMAND"), "tags": mapOr(body["tags"], map[string]any{}),
	}
	s.register(r.Context(), "eks", "nodegroup", key, s.region(), nodegroup)
	writeEKSJSON(w, http.StatusOK, map[string]any{"nodegroup": nodegroup})
}

func (s *eksService) listNodegroups(w http.ResponseWriter, r *http.Request) {
	cluster := r.PathValue("cluster")
	if !s.requireCluster(r.Context(), w, cluster) {
		return
	}
	rows, err := s.controlPlaneRows(r.Context(), "eks", "nodegroup")
	if err != nil {
		s.eksError(w, http.StatusInternalServerError, "ServerException", err.Error())
		return
	}
	names := []string{}
	for _, row := range rows {
		attrs := controlPlaneAttrs(row)
		if attrs["clusterName"] == cluster {
			names = append(names, fmt.Sprint(attrs["nodegroupName"]))
		}
	}
	writeEKSJSON(w, http.StatusOK, map[string]any{"nodegroups": names})
}

func (s *eksService) describeNodegroup(w http.ResponseWriter, r *http.Request) {
	key := eksChildKey(r.PathValue("cluster"), r.PathValue("nodegroup"))
	_, attrs, err := s.controlPlaneResource(r.Context(), "eks", "nodegroup", key)
	if err != nil {
		s.eksError(w, http.StatusInternalServerError, "ServerException", err.Error())
		return
	}
	if attrs == nil {
		s.eksError(w, http.StatusNotFound, "ResourceNotFoundException", "nodegroup not found: "+r.PathValue("nodegroup"))
		return
	}
	writeEKSJSON(w, http.StatusOK, map[string]any{"nodegroup": attrs})
}

func (s *eksService) deleteNodegroup(w http.ResponseWriter, r *http.Request) {
	key := eksChildKey(r.PathValue("cluster"), r.PathValue("nodegroup"))
	_, attrs, _ := s.controlPlaneResource(r.Context(), "eks", "nodegroup", key)
	if attrs == nil {
		s.eksError(w, http.StatusNotFound, "ResourceNotFoundException", "nodegroup not found: "+r.PathValue("nodegroup"))
		return
	}
	attrs["status"] = "DELETING"
	_ = s.deleteControlPlaneResource(r.Context(), "eks", "nodegroup", key)
	writeEKSJSON(w, http.StatusOK, map[string]any{"nodegroup": attrs})
}

func (s *eksService) createAddon(w http.ResponseWriter, r *http.Request) {
	cluster := r.PathValue("cluster")
	if !s.requireCluster(r.Context(), w, cluster) {
		return
	}
	body, ok := s.readBody(w, r)
	if !ok {
		return
	}
	name, _ := body["addonName"].(string)
	if name == "" {
		s.eksError(w, http.StatusBadRequest, "InvalidParameterException", "addonName is required")
		return
	}
	key := eksChildKey(cluster, name)
	if row, _, _ := s.controlPlaneResource(r.Context(), "eks", "addon", key); row != nil {
		s.eksError(w, http.StatusConflict, "ResourceInUseException", "addon already exists: "+name)
		return
	}
	addon := map[string]any{
		"addonName": name, "addonArn": arn("eks", s.region(), "addon/"+cluster+"/"+name+"/"+randHex(8)),
		"clusterName": cluster, "status": "ACTIVE", "createdAt": s.nowTS(r.Context()), "modifiedAt": s.nowTS(r.Context()),
		"addonVersion":          stringOr(body["addonVersion"], "v1.0.0-nimbus"),
		"serviceAccountRoleArn": stringOr(body["serviceAccountRoleArn"], ""),
		"tags":                  mapOr(body["tags"], map[string]any{}),
	}
	s.register(r.Context(), "eks", "addon", key, s.region(), addon)
	writeEKSJSON(w, http.StatusOK, map[string]any{"addon": addon})
}

func (s *eksService) listAddons(w http.ResponseWriter, r *http.Request) {
	cluster := r.PathValue("cluster")
	if !s.requireCluster(r.Context(), w, cluster) {
		return
	}
	rows, err := s.controlPlaneRows(r.Context(), "eks", "addon")
	if err != nil {
		s.eksError(w, http.StatusInternalServerError, "ServerException", err.Error())
		return
	}
	names := []string{}
	for _, row := range rows {
		attrs := controlPlaneAttrs(row)
		if attrs["clusterName"] == cluster {
			names = append(names, fmt.Sprint(attrs["addonName"]))
		}
	}
	writeEKSJSON(w, http.StatusOK, map[string]any{"addons": names})
}

func (s *eksService) describeAddon(w http.ResponseWriter, r *http.Request) {
	key := eksChildKey(r.PathValue("cluster"), r.PathValue("addon"))
	_, attrs, err := s.controlPlaneResource(r.Context(), "eks", "addon", key)
	if err != nil {
		s.eksError(w, http.StatusInternalServerError, "ServerException", err.Error())
		return
	}
	if attrs == nil {
		s.eksError(w, http.StatusNotFound, "ResourceNotFoundException", "addon not found: "+r.PathValue("addon"))
		return
	}
	writeEKSJSON(w, http.StatusOK, map[string]any{"addon": attrs})
}

func (s *eksService) updateAddon(w http.ResponseWriter, r *http.Request) {
	key := eksChildKey(r.PathValue("cluster"), r.PathValue("addon"))
	_, attrs, _ := s.controlPlaneResource(r.Context(), "eks", "addon", key)
	if attrs == nil {
		s.eksError(w, http.StatusNotFound, "ResourceNotFoundException", "addon not found: "+r.PathValue("addon"))
		return
	}
	body, ok := s.readBody(w, r)
	if !ok {
		return
	}
	if version, _ := body["addonVersion"].(string); version != "" {
		attrs["addonVersion"] = version
	}
	attrs["modifiedAt"] = s.nowTS(r.Context())
	s.register(r.Context(), "eks", "addon", key, s.region(), attrs)
	writeEKSJSON(w, http.StatusOK, map[string]any{"update": map[string]any{
		"id": uuid4(), "status": "Successful", "type": "AddonUpdate", "createdAt": s.nowTS(r.Context()),
	}})
}

func (s *eksService) deleteAddon(w http.ResponseWriter, r *http.Request) {
	key := eksChildKey(r.PathValue("cluster"), r.PathValue("addon"))
	_, attrs, _ := s.controlPlaneResource(r.Context(), "eks", "addon", key)
	if attrs == nil {
		s.eksError(w, http.StatusNotFound, "ResourceNotFoundException", "addon not found: "+r.PathValue("addon"))
		return
	}
	attrs["status"] = "DELETING"
	_ = s.deleteControlPlaneResource(r.Context(), "eks", "addon", key)
	writeEKSJSON(w, http.StatusOK, map[string]any{"addon": attrs})
}

func stringOr(v any, fallback string) string {
	if value, ok := v.(string); ok && value != "" {
		return value
	}
	return fallback
}

func mapOr(v any, fallback map[string]any) map[string]any {
	if value, ok := v.(map[string]any); ok {
		return value
	}
	return fallback
}

func valueOr(v, fallback any) any {
	if v != nil {
		return v
	}
	return fallback
}
