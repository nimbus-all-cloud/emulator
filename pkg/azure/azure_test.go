package azure

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
)

// newTestEnv builds an in-memory store, applies all Azure migrations and
// wires the gateway router exactly as cmd/server does.
func newTestEnv(t *testing.T) (*db.Store, http.Handler) {
	t.Helper()
	store, err := db.Open(db.Config{SQLitePath: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	deps := gateway.Deps{Store: store}
	services := Services(deps)
	var migrations []db.Migration
	for _, svc := range services {
		migrations = append(migrations, svc.Migrations()...)
	}
	if err := store.ApplyMigrations(migrations); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	router := gateway.NewRouter(deps)
	for _, svc := range services {
		router.RegisterHTTP(svc)
	}
	return store, router
}

func doReq(t *testing.T, h http.Handler, method, path string, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rdr)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decodeJSON(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	out := map[string]any{}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("response is not JSON: %v\nbody: %s", err, rec.Body.String())
	}
	return out
}

func TestServicesShape(t *testing.T) {
	services := Services(gateway.Deps{})
	if len(services) != 7 {
		t.Fatalf("expected 7 services, got %d", len(services))
	}
	want := []string{"resourcegroups", "keyvault", "network", "containerregistry", "functions", "aks", "blob"}
	for i, name := range want {
		if services[i].Name() != name {
			t.Errorf("service %d: want %q, got %q", i, name, services[i].Name())
		}
		if services[i].Provider() != "azure" {
			t.Errorf("service %q: provider must be azure", name)
		}
		if len(services[i].Migrations()) == 0 {
			t.Errorf("service %q: no migrations", name)
		}
	}
}

func TestContainerBlobFlow(t *testing.T) {
	store, h := newTestEnv(t)

	// Create container.
	rec := doReq(t, h, "PUT", "/azure/photos?restype=container", "", nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create container: want 201, got %d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("x-ms-version") == "" || rec.Header().Get("ETag") == "" {
		t.Errorf("create container: missing x-ms headers: %v", rec.Header())
	}

	// Registry entry exists.
	res, err := store.GetResource("azure/blob/container/photos")
	if err != nil || res == nil {
		t.Fatalf("container not registered in resources: res=%v err=%v", res, err)
	}

	// List containers (account level).
	rec = doReq(t, h, "GET", "/azure/?comp=list", "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<Name>photos</Name>") {
		t.Fatalf("list containers: %d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.HasPrefix(rec.Body.String(), "<?xml") {
		t.Errorf("list containers: expected XML, got %s", rec.Body.String())
	}

	// Put blob.
	rec = doReq(t, h, "PUT", "/azure/photos/hello.txt", "hello azure",
		map[string]string{"Content-Type": "text/plain", "x-ms-blob-type": "BlockBlob", "x-ms-meta-author": "nimbus"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("put blob: want 201, got %d body=%s", rec.Code, rec.Body.String())
	}

	// Get blob.
	rec = doReq(t, h, "GET", "/azure/photos/hello.txt", "", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "hello azure" {
		t.Fatalf("get blob: %d body=%q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "text/plain" {
		t.Errorf("get blob content-type: want text/plain, got %q", got)
	}
	if got := rec.Header().Get("x-ms-meta-author"); got != "nimbus" {
		t.Errorf("get blob metadata header: want nimbus, got %q", got)
	}
	if got := rec.Header().Get("x-ms-blob-type"); got != "BlockBlob" {
		t.Errorf("get blob type: want BlockBlob, got %q", got)
	}

	// Head blob.
	rec = doReq(t, h, "HEAD", "/azure/photos/hello.txt", "", nil)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Length") != "11" {
		t.Errorf("head blob: %d content-length=%q", rec.Code, rec.Header().Get("Content-Length"))
	}

	// List blobs in container.
	rec = doReq(t, h, "GET", "/azure/photos?restype=container&comp=list", "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<Name>hello.txt</Name>") {
		t.Fatalf("list blobs: %d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `ContainerName="photos"`) {
		t.Errorf("list blobs: missing ContainerName attr: %s", rec.Body.String())
	}

	// Block blob upload: two staged blocks + commit.
	for _, blk := range []struct{ id, data string }{{"QUJD", "foo"}, {"REVG", "bar"}} {
		rec = doReq(t, h, "PUT", "/azure/photos/big.bin?comp=block&blockid="+blk.id, blk.data, nil)
		if rec.Code != http.StatusCreated {
			t.Fatalf("put block %s: %d body=%s", blk.id, rec.Code, rec.Body.String())
		}
	}
	rec = doReq(t, h, "PUT", "/azure/photos/big.bin?comp=blocklist",
		`<?xml version="1.0"?><BlockList><Latest>QUJD</Latest><Latest>REVG</Latest></BlockList>`,
		map[string]string{"Content-Type": "application/xml"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("put block list: %d body=%s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, h, "GET", "/azure/photos/big.bin", "", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "foobar" {
		t.Fatalf("get committed blob: %d body=%q (want foobar)", rec.Code, rec.Body.String())
	}

	// Delete blob, then it must 404.
	rec = doReq(t, h, "DELETE", "/azure/photos/hello.txt", "", nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("delete blob: want 202, got %d", rec.Code)
	}
	rec = doReq(t, h, "GET", "/azure/photos/hello.txt", "", nil)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "BlobNotFound") {
		t.Fatalf("get deleted blob: %d body=%s", rec.Code, rec.Body.String())
	}

	// Delete container.
	rec = doReq(t, h, "DELETE", "/azure/photos", "", nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("delete container: want 202, got %d", rec.Code)
	}
	if res, _ := store.GetResource("azure/blob/container/photos"); res != nil {
		t.Errorf("container still registered after delete")
	}
	rec = doReq(t, h, "GET", "/azure/photos?restype=container&comp=list", "", nil)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "ContainerNotFound") {
		t.Fatalf("get deleted container: %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestResourceGroupCRUD(t *testing.T) {
	store, h := newTestEnv(t)
	sub := DefaultSubscriptionID
	basePath := "/azure/subscriptions/" + sub + "/resourceGroups"

	// Create.
	rec := doReq(t, h, "PUT", basePath+"/team-a?api-version=2022-09-01",
		`{"location":"westeurope","tags":{"env":"dev"}}`,
		map[string]string{"Content-Type": "application/json"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create rg: want 201, got %d body=%s", rec.Code, rec.Body.String())
	}
	doc := decodeJSON(t, rec)
	if doc["name"] != "team-a" || doc["location"] != "westeurope" {
		t.Errorf("rg doc: %v", doc)
	}
	if doc["type"] != "Microsoft.Resources/resourceGroups" {
		t.Errorf("rg type: %v", doc["type"])
	}
	props := doc["properties"].(map[string]any)
	if props["provisioningState"] != "Succeeded" {
		t.Errorf("provisioningState: %v", props)
	}

	// Registry.
	if res, _ := store.GetResource("azure/resourcegroups/resource_group/team-a"); res == nil {
		t.Fatalf("rg not registered")
	} else if res.Region != "westeurope" {
		t.Errorf("rg region: want westeurope, got %q", res.Region)
	}

	// Update → 200.
	rec = doReq(t, h, "PUT", basePath+"/team-a", `{"location":"westeurope","tags":{"env":"prod"}}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("update rg: want 200, got %d", rec.Code)
	}

	// Get.
	rec = doReq(t, h, "GET", basePath+"/team-a?api-version=2022-09-01", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get rg: %d body=%s", rec.Code, rec.Body.String())
	}
	doc = decodeJSON(t, rec)
	if tags := doc["tags"].(map[string]any); tags["env"] != "prod" {
		t.Errorf("rg tags after update: %v", tags)
	}

	// List.
	rec = doReq(t, h, "GET", basePath+"?api-version=2022-09-01", "", nil)
	doc = decodeJSON(t, rec)
	value, ok := doc["value"].([]any)
	if !ok || len(value) != 1 {
		t.Fatalf("list rgs: %v", doc)
	}

	// Head exists.
	rec = doReq(t, h, "HEAD", basePath+"/team-a", "", nil)
	if rec.Code != http.StatusNoContent {
		t.Errorf("head rg: want 204, got %d", rec.Code)
	}

	// Lowercase segment casing also works (ARM is case-insensitive).
	rec = doReq(t, h, "GET", "/azure/subscriptions/"+sub+"/resourcegroups/team-a", "", nil)
	if rec.Code != http.StatusOK {
		t.Errorf("lowercase resourcegroups: want 200, got %d", rec.Code)
	}

	// Delete.
	rec = doReq(t, h, "DELETE", basePath+"/team-a", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete rg: %d body=%s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, h, "GET", basePath+"/team-a", "", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("get deleted rg: want 404, got %d", rec.Code)
	}
	doc = decodeJSON(t, rec)
	errObj := doc["error"].(map[string]any)
	if errObj["code"] != "ResourceGroupNotFound" {
		t.Errorf("error code: %v", errObj)
	}
	if res, _ := store.GetResource("azure/resourcegroups/resource_group/team-a"); res != nil {
		t.Errorf("rg still registered after delete")
	}
}

func TestKeyVaultSecretsAndKeys(t *testing.T) {
	_, h := newTestEnv(t)
	sub := DefaultSubscriptionID

	// Create vault under a resource group that does not exist yet:
	// emulator leniency must auto-create the RG.
	vaultPath := "/azure/subscriptions/" + sub + "/resourceGroups/kv-rg/providers/Microsoft.KeyVault/vaults/myvault"
	rec := doReq(t, h, "PUT", vaultPath+"?api-version=2023-07-01",
		`{"location":"eastus","properties":{"sku":{"family":"A","name":"standard"},"tenantId":"`+sub+`","accessPolicies":[]}}`,
		map[string]string{"Content-Type": "application/json"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create vault: want 201, got %d body=%s", rec.Code, rec.Body.String())
	}
	doc := decodeJSON(t, rec)
	props := doc["properties"].(map[string]any)
	if props["vaultUri"] != "https://myvault.vault.azure.net/" {
		t.Errorf("vaultUri: %v", props["vaultUri"])
	}

	// The parent RG was auto-created.
	rec = doReq(t, h, "GET", "/azure/subscriptions/"+sub+"/resourceGroups/kv-rg", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("auto-created rg missing: %d body=%s", rec.Code, rec.Body.String())
	}

	// Get vault via ARM.
	rec = doReq(t, h, "GET", vaultPath, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get vault: %d body=%s", rec.Code, rec.Body.String())
	}

	// Set a secret (data plane, path style).
	rec = doReq(t, h, "PUT", "/azure/vaults/myvault/secrets/db-password?api-version=7.4",
		`{"value":"s3cret-v1","contentType":"text/plain"}`,
		map[string]string{"Content-Type": "application/json"})
	if rec.Code != http.StatusOK {
		t.Fatalf("set secret: %d body=%s", rec.Code, rec.Body.String())
	}
	doc = decodeJSON(t, rec)
	if doc["value"] != "s3cret-v1" {
		t.Errorf("secret value: %v", doc["value"])
	}
	id := str(doc, "id")
	if !strings.Contains(id, "myvault.vault.azure.net/secrets/db-password/") {
		t.Errorf("secret id: %q", id)
	}
	version1 := id[strings.LastIndex(id, "/")+1:]

	// New version.
	rec = doReq(t, h, "PUT", "/azure/vaults/myvault/secrets/db-password",
		`{"value":"s3cret-v2"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("set secret v2: %d body=%s", rec.Code, rec.Body.String())
	}

	// Get latest.
	rec = doReq(t, h, "GET", "/azure/vaults/myvault/secrets/db-password", "", nil)
	doc = decodeJSON(t, rec)
	if doc["value"] != "s3cret-v2" {
		t.Fatalf("latest secret: want s3cret-v2, got %v", doc["value"])
	}
	attrs := doc["attributes"].(map[string]any)
	if attrs["enabled"] != true {
		t.Errorf("secret attributes: %v", attrs)
	}

	// Get specific older version.
	rec = doReq(t, h, "GET", "/azure/vaults/myvault/secrets/db-password/"+version1, "", nil)
	doc = decodeJSON(t, rec)
	if doc["value"] != "s3cret-v1" {
		t.Fatalf("versioned secret: want s3cret-v1, got %v", doc["value"])
	}

	// List versions.
	rec = doReq(t, h, "GET", "/azure/vaults/myvault/secrets/db-password/versions", "", nil)
	doc = decodeJSON(t, rec)
	if value := doc["value"].([]any); len(value) != 2 {
		t.Errorf("list versions: want 2, got %d", len(value))
	}

	// List secrets.
	rec = doReq(t, h, "GET", "/azure/vaults/myvault/secrets", "", nil)
	doc = decodeJSON(t, rec)
	value := doc["value"].([]any)
	if len(value) != 1 {
		t.Fatalf("list secrets: want 1, got %d", len(value))
	}

	// Missing secret → 404 OData error.
	rec = doReq(t, h, "GET", "/azure/vaults/myvault/secrets/nope", "", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing secret: want 404, got %d", rec.Code)
	}
	doc = decodeJSON(t, rec)
	if doc["error"].(map[string]any)["code"] != "SecretNotFound" {
		t.Errorf("missing secret error: %v", doc)
	}

	// Keys: create (metadata only), get, list.
	rec = doReq(t, h, "POST", "/azure/vaults/myvault/keys/wrap-key/create",
		`{"kty":"RSA","key_size":2048}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("create key: %d body=%s", rec.Code, rec.Body.String())
	}
	doc = decodeJSON(t, rec)
	key := doc["key"].(map[string]any)
	if key["kty"] != "RSA" || !strings.Contains(str(key, "kid"), "keys/wrap-key/") {
		t.Errorf("key doc: %v", key)
	}
	rec = doReq(t, h, "GET", "/azure/vaults/myvault/keys/wrap-key", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get key: %d", rec.Code)
	}
	rec = doReq(t, h, "GET", "/azure/vaults/myvault/keys", "", nil)
	doc = decodeJSON(t, rec)
	if value := doc["value"].([]any); len(value) != 1 {
		t.Fatalf("list keys: want 1, got %d", len(value))
	}
}

// TestARMResourceFamilies exercises vnet/nsg/registry/functionapp/aks
// create-get-list-delete through the shared ARM implementation.
func TestARMResourceFamilies(t *testing.T) {
	store, h := newTestEnv(t)
	sub := DefaultSubscriptionID

	cases := []struct {
		name     string
		path     string // after /azure
		body     string
		contains []string // expected substrings in GET response
		resID    string   // resources registry id
	}{
		{
			name:     "vnet with inline subnets",
			path:     "/subscriptions/" + sub + "/resourceGroups/net-rg/providers/Microsoft.Network/virtualNetworks/vnet1",
			body:     `{"location":"eastus","properties":{"addressSpace":{"addressPrefixes":["10.1.0.0/16"]},"subnets":[{"name":"s1","properties":{"addressPrefix":"10.1.0.0/24"}}]}}`,
			contains: []string{`"Microsoft.Network/virtualNetworks"`, `"s1"`, `"10.1.0.0/24"`, `"Succeeded"`},
			resID:    "azure/network/vnet/vnet1",
		},
		{
			name:     "nsg with securityRules",
			path:     "/subscriptions/" + sub + "/resourceGroups/net-rg/providers/Microsoft.Network/networkSecurityGroups/nsg1",
			body:     `{"location":"eastus","properties":{"securityRules":[{"name":"allow-ssh","properties":{"protocol":"Tcp","sourceAddressPrefix":"*","destinationAddressPrefix":"*","destinationPortRange":"22","access":"Allow","priority":100,"direction":"Inbound"}}]}}`,
			contains: []string{`"Microsoft.Network/networkSecurityGroups"`, `"allow-ssh"`, `"priority":100`},
			resID:    "azure/network/nsg/nsg1",
		},
		{
			name:     "container registry",
			path:     "/subscriptions/" + sub + "/resourceGroups/acr-rg/providers/Microsoft.ContainerRegistry/registries/myregistry",
			body:     `{"location":"eastus","sku":{"name":"Standard"}}`,
			contains: []string{`"Microsoft.ContainerRegistry/registries"`, `myregistry.azurecr.io`},
			resID:    "azure/containerregistry/registry/myregistry",
		},
		{
			name:     "function app",
			path:     "/subscriptions/" + sub + "/resourceGroups/fn-rg/providers/Microsoft.Web/sites/myfuncapp",
			body:     `{"location":"eastus","kind":"functionapp,linux","properties":{}}`,
			contains: []string{`"Microsoft.Web/sites"`, `myfuncapp.azurewebsites.net`, `"simulated":true`},
			resID:    "azure/functions/function_app/myfuncapp",
		},
		{
			name:     "aks cluster",
			path:     "/subscriptions/" + sub + "/resourceGroups/aks-rg/providers/Microsoft.ContainerService/managedClusters/cluster1",
			body:     `{"location":"eastus","properties":{"dnsPrefix":"cluster1","agentPoolProfiles":[{"name":"agentpool","count":2,"vmSize":"Standard_DS2_v2"}]}}`,
			contains: []string{`"Microsoft.ContainerService/managedClusters"`, `"provisioningState":"Succeeded"`, `.azmk8s.io`, `"simulated":true`},
			resID:    "azure/aks/aks_cluster/cluster1",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := doReq(t, h, "PUT", "/azure"+tc.path+"?api-version=2024-01-01", tc.body,
				map[string]string{"Content-Type": "application/json"})
			if rec.Code != http.StatusCreated {
				t.Fatalf("PUT: want 201, got %d body=%s", rec.Code, rec.Body.String())
			}
			if res, _ := store.GetResource(tc.resID); res == nil {
				t.Fatalf("resource not registered: %s", tc.resID)
			}
			rec = doReq(t, h, "GET", "/azure"+tc.path, "", nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("GET: %d body=%s", rec.Code, rec.Body.String())
			}
			for _, want := range tc.contains {
				if !strings.Contains(rec.Body.String(), want) {
					t.Errorf("GET body missing %q:\n%s", want, rec.Body.String())
				}
			}
			// RG-level list must include it (and parent RG was auto-created).
			listPath := tc.path[:strings.LastIndex(tc.path, "/")]
			rec = doReq(t, h, "GET", "/azure"+listPath, "", nil)
			doc := decodeJSON(t, rec)
			if value := doc["value"].([]any); len(value) != 1 {
				t.Fatalf("list: want 1 item, got %d", len(value))
			}
		})
	}

	// Function invoke: simulated 200.
	invokePath := "/azure/subscriptions/" + sub + "/resourceGroups/fn-rg/providers/Microsoft.Web/sites/myfuncapp/functions/HttpTrigger1/invoke"
	rec := doReq(t, h, "POST", invokePath, `{"name":"nimbus"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("invoke: %d body=%s", rec.Code, rec.Body.String())
	}
	doc := decodeJSON(t, rec)
	if doc["simulated"] != true || doc["function"] != "HttpTrigger1" {
		t.Errorf("invoke doc: %v", doc)
	}

	// AKS credential action.
	rec = doReq(t, h, "POST",
		"/azure/subscriptions/"+sub+"/resourceGroups/aks-rg/providers/Microsoft.ContainerService/managedClusters/cluster1/listClusterUserCredential", "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "kubeconfigs") {
		t.Fatalf("listClusterUserCredential: %d body=%s", rec.Code, rec.Body.String())
	}

	// Delete the vnet.
	rec = doReq(t, h, "DELETE",
		"/azure/subscriptions/"+sub+"/resourceGroups/net-rg/providers/Microsoft.Network/virtualNetworks/vnet1", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete vnet: %d", rec.Code)
	}
	if res, _ := store.GetResource("azure/network/vnet/vnet1"); res != nil {
		t.Errorf("vnet still registered after delete")
	}
}

// TestBlobDataPlaneBeatsNothing ensures specific service patterns out-rank the
// blob catch-alls during router probing (e.g. /vaults/... hits keyvault, not
// a container named "vaults").
func TestDataPlaneRoutingPrecedence(t *testing.T) {
	_, h := newTestEnv(t)
	sub := DefaultSubscriptionID
	rec := doReq(t, h, "PUT",
		"/azure/subscriptions/"+sub+"/resourceGroups/rg/providers/Microsoft.KeyVault/vaults/v1",
		`{"location":"eastus","properties":{}}`, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create vault: %d body=%s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, h, "PUT", "/azure/vaults/v1/secrets/s1", `{"value":"v"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("set secret routed to keyvault: %d body=%s", rec.Code, rec.Body.String())
	}
	// ACR catalog data plane routed to containerregistry.
	rec = doReq(t, h, "PUT",
		"/azure/subscriptions/"+sub+"/resourceGroups/rg/providers/Microsoft.ContainerRegistry/registries/reg1",
		`{"location":"eastus"}`, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create registry: %d body=%s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, h, "GET", "/azure/acr/v1/_catalog", "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"repositories"`) {
		t.Fatalf("acr catalog: %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestJSONBodyRoundTrip(t *testing.T) {
	// Guard: PUT blob then GET returns byte-identical binary content.
	_, h := newTestEnv(t)
	doReq(t, h, "PUT", "/azure/bin", "", nil)
	payload := string(bytes.Repeat([]byte{0x00, 0xff, 0x10}, 64))
	req := httptest.NewRequest("PUT", "/azure/bin/blob", strings.NewReader(payload))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("put binary blob: %d", rec.Code)
	}
	rec = doReq(t, h, "GET", "/azure/bin/blob", "", nil)
	if rec.Body.String() != payload {
		t.Fatalf("binary round trip mismatch: got %d bytes", len(rec.Body.Bytes()))
	}
}
