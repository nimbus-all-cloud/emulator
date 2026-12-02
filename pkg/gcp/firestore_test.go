package gcp

import (
	"testing"
)

// TestFirestoreCRUDAndQuery covers createDocument, getDocument, patch,
// listDocuments, delete and runQuery (equality filter + orderBy + limit).
func TestFirestoreCRUDAndQuery(t *testing.T) {
	store, h := newTestEnv(t)
	base := "/gcp/v1/projects/nimbus-project/databases/(default)/documents"

	// createDocument with explicit documentId.
	rec := doReq(t, h, "POST", base+"/cities?documentId=sf",
		`{"fields":{"name":{"stringValue":"San Francisco"},"pop":{"integerValue":"800000"},"ca":{"booleanValue":true}}}`, nil)
	if rec.Code != 200 {
		t.Fatalf("createDocument: %d %s", rec.Code, rec.Body.String())
	}
	out := decodeJSON(t, rec)
	if out["name"] != "projects/nimbus-project/databases/(default)/documents/cities/sf" {
		t.Fatalf("document name: %v", out)
	}
	fields := out["fields"].(map[string]any)
	if fields["pop"].(map[string]any)["integerValue"] != "800000" {
		t.Fatalf("fields not value-typed: %v", fields)
	}

	// Collection registry entry created.
	res, err := store.ListResources("gcp", "firestore")
	if err != nil || len(res) != 1 || res[0].Type != "collection" {
		t.Fatalf("collection registry: %v %v", res, err)
	}

	// More documents.
	doReq(t, h, "POST", base+"/cities?documentId=la",
		`{"fields":{"name":{"stringValue":"Los Angeles"},"pop":{"integerValue":"4000000"}}}`, nil)
	doReq(t, h, "POST", base+"/cities?documentId=oak",
		`{"fields":{"name":{"stringValue":"Oakland"},"pop":{"integerValue":"400000"}}}`, nil)

	// getDocument.
	rec = doReq(t, h, "GET", base+"/cities/sf", "", nil)
	if rec.Code != 200 {
		t.Fatalf("getDocument: %d %s", rec.Code, rec.Body.String())
	}
	if decodeJSON(t, rec)["fields"].(map[string]any)["name"].(map[string]any)["stringValue"] != "San Francisco" {
		t.Fatalf("getDocument fields: %s", rec.Body.String())
	}

	// patch merges fields.
	rec = doReq(t, h, "PATCH", base+"/cities/sf",
		`{"fields":{"pop":{"integerValue":"815000"}}}`, nil)
	if rec.Code != 200 {
		t.Fatalf("patch: %d %s", rec.Code, rec.Body.String())
	}
	out = decodeJSON(t, rec)
	fields = out["fields"].(map[string]any)
	if fields["pop"].(map[string]any)["integerValue"] != "815000" ||
		fields["name"].(map[string]any)["stringValue"] != "San Francisco" {
		t.Fatalf("patch did not merge: %v", fields)
	}

	// listDocuments.
	rec = doReq(t, h, "GET", base+"/cities", "", nil)
	out = decodeJSON(t, rec)
	if docs, _ := out["documents"].([]any); len(docs) != 3 {
		t.Fatalf("listDocuments: %s", rec.Body.String())
	}

	// runQuery: equality filter.
	rec = doReq(t, h, "POST", base+":runQuery",
		`{"structuredQuery":{"from":[{"collectionId":"cities"}],`+
			`"where":{"fieldFilter":{"field":{"fieldPath":"name"},"op":"EQUAL","value":{"stringValue":"Oakland"}}}}}`, nil)
	if rec.Code != 200 {
		t.Fatalf("runQuery equal: %d %s", rec.Code, rec.Body.String())
	}
	var results []map[string]any
	decodeResults(t, rec.Body.Bytes(), &results)
	if len(results) != 1 || results[0]["document"].(map[string]any)["name"] != "projects/nimbus-project/databases/(default)/documents/cities/oak" {
		t.Fatalf("runQuery equality: %s", rec.Body.String())
	}

	// runQuery: numeric comparison + orderBy desc + limit.
	rec = doReq(t, h, "POST", base+":runQuery",
		`{"structuredQuery":{"from":[{"collectionId":"cities"}],`+
			`"where":{"fieldFilter":{"field":{"fieldPath":"pop"},"op":"GREATER_THAN","value":{"integerValue":"500000"}}},`+
			`"orderBy":[{"field":{"fieldPath":"pop"},"direction":"DESCENDING"}],`+
			`"limit":1}}`, nil)
	decodeResults(t, rec.Body.Bytes(), &results)
	if len(results) != 1 {
		t.Fatalf("runQuery orderBy/limit: %s", rec.Body.String())
	}
	doc := results[0]["document"].(map[string]any)
	if doc["fields"].(map[string]any)["pop"].(map[string]any)["integerValue"] != "4000000" {
		t.Fatalf("runQuery orderBy/limit wrong doc: %s", rec.Body.String())
	}

	// delete; registry entry remains while docs exist, removed when empty.
	for _, id := range []string{"sf", "la"} {
		doReq(t, h, "DELETE", base+"/cities/"+id, "", nil)
	}
	res, _ = store.ListResources("gcp", "firestore")
	if len(res) != 1 {
		t.Fatalf("collection registry should survive non-empty collection: %v", res)
	}
	doReq(t, h, "DELETE", base+"/cities/oak", "", nil)
	res, _ = store.ListResources("gcp", "firestore")
	if len(res) != 0 {
		t.Fatalf("collection registry should be deregistered when empty: %v", res)
	}
	rec = doReq(t, h, "GET", base+"/cities/sf", "", nil)
	if rec.Code != 404 {
		t.Fatalf("get deleted document: want 404, got %d", rec.Code)
	}
}
