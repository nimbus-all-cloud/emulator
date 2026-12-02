package auth_test

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"
)

func TestSCIMUserAndGroupLifecycle(t *testing.T) {
	t.Setenv("NIMBUS_AUTH", "1")
	t.Setenv("NIMBUS_ADMIN_PASSWORD", adminPassword)
	t.Setenv("NIMBUS_SCIM_TOKEN", "nim_scim_test_token_0123456789abcdef")
	base := bootApp(t)
	client := newClient(t)

	if status, _ := do(t, client, http.MethodGet, base+"/api/v1/scim/v2/Users", nil, nil); status != http.StatusUnauthorized {
		t.Fatalf("SCIM without bearer = %d, want 401", status)
	}
	headers := bearer("nim_scim_test_token_0123456789abcdef")
	if status, body := do(t, client, http.MethodGet, base+"/api/v1/scim/v2/ServiceProviderConfig", nil, headers); status != http.StatusOK || body["patch"].(map[string]any)["supported"] != true {
		t.Fatalf("ServiceProviderConfig = %d %#v", status, body)
	}
	if status, body := do(t, client, http.MethodGet, base+"/api/v1/scim/v2/ResourceTypes", nil, headers); status != http.StatusOK || body["totalResults"] != float64(2) {
		t.Fatalf("ResourceTypes = %d %#v", status, body)
	}
	if status, body := do(t, client, http.MethodGet, base+"/api/v1/scim/v2/Schemas", nil, headers); status != http.StatusOK || body["totalResults"] != float64(2) {
		t.Fatalf("Schemas = %d %#v", status, body)
	}

	status, created := do(t, client, http.MethodPost, base+"/api/v1/scim/v2/Users", map[string]any{
		"schemas":    []string{"urn:ietf:params:scim:schemas:core:2.0:User"},
		"externalId": "idp-user-42", "userName": "alice.scim", "displayName": "Alice SCIM", "active": true,
	}, headers)
	if status != http.StatusCreated {
		t.Fatalf("create SCIM user = %d %#v", status, created)
	}
	userID := created["id"].(string)
	if created["externalId"] != "idp-user-42" || created["active"] != true {
		t.Fatalf("unexpected SCIM user: %#v", created)
	}

	filter := url.QueryEscape("userName eq \"alice.scim\"")
	status, listed := do(t, client, http.MethodGet, base+"/api/v1/scim/v2/Users?filter="+filter, nil, headers)
	if status != http.StatusOK || listed["totalResults"].(float64) != 1 {
		t.Fatalf("filtered SCIM users = %d %#v", status, listed)
	}

	status, group := do(t, client, http.MethodPost, base+"/api/v1/scim/v2/Groups", map[string]any{
		"schemas":    []string{"urn:ietf:params:scim:schemas:core:2.0:Group"},
		"externalId": "idp-group-7", "displayName": "platform-engineers",
		"members": []map[string]string{{"value": userID}},
	}, headers)
	if status != http.StatusCreated {
		t.Fatalf("create SCIM group = %d %#v", status, group)
	}
	groupID := group["id"].(string)
	if len(group["members"].([]any)) != 1 {
		t.Fatalf("SCIM group member missing: %#v", group)
	}

	status, group = do(t, client, http.MethodPatch, base+"/api/v1/scim/v2/Groups/"+groupID, map[string]any{
		"schemas":    []string{"urn:ietf:params:scim:api:messages:2.0:PatchOp"},
		"Operations": []map[string]any{{"op": "remove", "path": fmt.Sprintf("members[value eq %q]", userID)}},
	}, headers)
	if status != http.StatusOK || len(group["members"].([]any)) != 0 {
		t.Fatalf("remove SCIM group member = %d %#v", status, group)
	}

	status, patched := do(t, client, http.MethodPatch, base+"/api/v1/scim/v2/Users/"+userID, map[string]any{
		"schemas":    []string{"urn:ietf:params:scim:api:messages:2.0:PatchOp"},
		"Operations": []map[string]any{{"op": "replace", "path": "active", "value": false}},
	}, headers)
	if status != http.StatusOK || patched["active"] != false {
		t.Fatalf("deactivate SCIM user = %d %#v", status, patched)
	}

	if status, _ := do(t, client, http.MethodDelete, base+"/api/v1/scim/v2/Groups/"+groupID, nil, headers); status != http.StatusNoContent {
		t.Fatalf("delete SCIM group = %d, want 204", status)
	}
	if status, _ := do(t, client, http.MethodGet, base+"/api/v1/scim/v2/Groups/"+groupID, nil, headers); status != http.StatusNotFound {
		t.Fatalf("get deleted SCIM group = %d, want 404", status)
	}
	if status, _ := do(t, client, http.MethodPatch, base+"/api/v1/scim/v2/Users/"+userID, map[string]any{
		"schemas":    []string{"urn:ietf:params:scim:api:messages:2.0:PatchOp"},
		"Operations": []map[string]any{{"op": "replace", "path": "active", "value": true}},
	}, headers); status != http.StatusOK {
		t.Fatalf("reactivate SCIM user = %d, want 200", status)
	}
	if status, _ := do(t, client, http.MethodDelete, base+"/api/v1/scim/v2/Users/"+userID, nil, headers); status != http.StatusNoContent {
		t.Fatalf("deprovision SCIM user = %d, want 204", status)
	}
	if status, body := do(t, client, http.MethodGet, base+"/api/v1/scim/v2/Users/"+userID, nil, headers); status != http.StatusOK || body["active"] != false {
		t.Fatalf("get deprovisioned SCIM user = %d %#v", status, body)
	}
}
