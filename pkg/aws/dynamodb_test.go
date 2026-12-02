package aws

// DynamoDB flow tests: CreateTable, PutItem, GetItem, Query (partition key
// equality + sort comparisons), Scan with Limit, UpdateItem (SET basic).

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func mkItem(id, sk string) map[string]any {
	return map[string]any{
		"id":   map[string]any{"S": id},
		"ts":   map[string]any{"N": sk},
		"data": map[string]any{"S": "payload-" + id + "-" + sk},
	}
}

func TestDynamoDBPutGetQuery(t *testing.T) {
	srv, store := newAWSHarness(t)
	base := srv.URL + "/aws/"

	// CreateTable with HASH + RANGE keys.
	code, body := jsonTarget(t, base, "DynamoDB_20120810.CreateTable", map[string]any{
		"TableName": "metrics",
		"KeySchema": []any{
			map[string]any{"AttributeName": "id", "KeyType": "HASH"},
			map[string]any{"AttributeName": "ts", "KeyType": "RANGE"},
		},
		"AttributeDefinitions": []any{
			map[string]any{"AttributeName": "id", "AttributeType": "S"},
			map[string]any{"AttributeName": "ts", "AttributeType": "N"},
		},
		"ProvisionedThroughput": map[string]any{"ReadCapacityUnits": 5, "WriteCapacityUnits": 5},
	})
	if code != http.StatusOK || !strings.Contains(string(body), `"TableStatus":"ACTIVE"`) {
		t.Fatalf("CreateTable: %d %s", code, body)
	}
	res, _ := store.ListResources("aws", "dynamodb")
	if len(res) != 1 || res[0].Type != "table" {
		t.Fatalf("registry: %+v", res)
	}

	// Duplicate create → ResourceInUseException.
	code, body = jsonTarget(t, base, "DynamoDB_20120810.CreateTable", map[string]any{
		"TableName": "metrics",
		"KeySchema": []any{map[string]any{"AttributeName": "id", "KeyType": "HASH"}},
	})
	if code != http.StatusBadRequest || !strings.Contains(string(body), "ResourceInUseException") {
		t.Fatalf("duplicate CreateTable: %d %s", code, body)
	}

	// PutItem × 3 (two ids, three sort keys).
	for _, it := range []map[string]any{mkItem("u1", "1"), mkItem("u1", "2"), mkItem("u2", "5")} {
		code, body = jsonTarget(t, base, "DynamoDB_20120810.PutItem", map[string]any{
			"TableName": "metrics", "Item": it,
		})
		if code != http.StatusOK {
			t.Fatalf("PutItem: %d %s", code, body)
		}
	}

	// GetItem
	code, body = jsonTarget(t, base, "DynamoDB_20120810.GetItem", map[string]any{
		"TableName": "metrics",
		"Key":       map[string]any{"id": map[string]any{"S": "u1"}, "ts": map[string]any{"N": "1"}},
	})
	if !strings.Contains(string(body), "payload-u1-1") {
		t.Fatalf("GetItem: %d %s", code, body)
	}

	// Query: partition key equality only.
	code, body = jsonTarget(t, base, "DynamoDB_20120810.Query", map[string]any{
		"TableName":                 "metrics",
		"KeyConditionExpression":    "id = :h",
		"ExpressionAttributeValues": map[string]any{":h": map[string]any{"S": "u1"}},
	})
	var qresp struct {
		Items []map[string]any `json:"Items"`
		Count int              `json:"Count"`
	}
	if err := json.Unmarshal(body, &qresp); err != nil || qresp.Count != 2 {
		t.Fatalf("Query eq: %d %s (%v)", code, body, err)
	}

	// Query: sort key comparison (ts >= 2).
	code, body = jsonTarget(t, base, "DynamoDB_20120810.Query", map[string]any{
		"TableName":                 "metrics",
		"KeyConditionExpression":    "id = :h AND #t >= :s",
		"ExpressionAttributeNames":  map[string]any{"#t": "ts"},
		"ExpressionAttributeValues": map[string]any{":h": map[string]any{"S": "u1"}, ":s": map[string]any{"N": "2"}},
	})
	qresp = struct {
		Items []map[string]any `json:"Items"`
		Count int              `json:"Count"`
	}{}
	json.Unmarshal(body, &qresp)
	if qresp.Count != 1 {
		t.Fatalf("Query sort >=: %s", body)
	}

	// Query: BETWEEN on sort key.
	code, body = jsonTarget(t, base, "DynamoDB_20120810.Query", map[string]any{
		"TableName":                 "metrics",
		"KeyConditionExpression":    "id = :h AND ts BETWEEN :a AND :b",
		"ExpressionAttributeValues": map[string]any{":h": map[string]any{"S": "u1"}, ":a": map[string]any{"N": "1"}, ":b": map[string]any{"N": "2"}},
	})
	json.Unmarshal(body, &qresp)
	if qresp.Count != 2 {
		t.Fatalf("Query BETWEEN: %s", body)
	}

	// Scan with Limit=1.
	code, body = jsonTarget(t, base, "DynamoDB_20120810.Scan", map[string]any{
		"TableName": "metrics", "Limit": 1,
	})
	var sresp struct {
		Items        []any `json:"Items"`
		Count        int   `json:"Count"`
		ScannedCount int   `json:"ScannedCount"`
	}
	json.Unmarshal(body, &sresp)
	if sresp.Count != 1 || sresp.ScannedCount != 3 {
		t.Fatalf("Scan: %s", body)
	}

	// DescribeTable reports 3 items.
	code, body = jsonTarget(t, base, "DynamoDB_20120810.DescribeTable", map[string]any{"TableName": "metrics"})
	if !strings.Contains(string(body), `"ItemCount":3`) {
		t.Fatalf("DescribeTable: %s", body)
	}

	// UpdateItem SET basic.
	code, body = jsonTarget(t, base, "DynamoDB_20120810.UpdateItem", map[string]any{
		"TableName":                 "metrics",
		"Key":                       map[string]any{"id": map[string]any{"S": "u1"}, "ts": map[string]any{"N": "1"}},
		"UpdateExpression":          "SET #d = :v",
		"ExpressionAttributeNames":  map[string]any{"#d": "data"},
		"ExpressionAttributeValues": map[string]any{":v": map[string]any{"S": "updated"}},
		"ReturnValues":              "ALL_NEW",
	})
	if code != http.StatusOK || !strings.Contains(string(body), "updated") {
		t.Fatalf("UpdateItem: %d %s", code, body)
	}

	// DeleteItem + DeleteTable.
	code, _ = jsonTarget(t, base, "DynamoDB_20120810.DeleteItem", map[string]any{
		"TableName": "metrics",
		"Key":       map[string]any{"id": map[string]any{"S": "u1"}, "ts": map[string]any{"N": "1"}},
	})
	if code != http.StatusOK {
		t.Fatalf("DeleteItem: %d", code)
	}
	code, body = jsonTarget(t, base, "DynamoDB_20120810.ListTables", map[string]any{})
	if !strings.Contains(string(body), "metrics") {
		t.Fatalf("ListTables: %s", body)
	}
	code, _ = jsonTarget(t, base, "DynamoDB_20120810.DeleteTable", map[string]any{"TableName": "metrics"})
	if code != http.StatusOK {
		t.Fatalf("DeleteTable: %d", code)
	}
	res, _ = store.ListResources("aws", "dynamodb")
	if len(res) != 0 {
		t.Fatalf("registry after delete: %+v", res)
	}

	// GetItem on missing table → ResourceNotFoundException JSON error.
	code, body = jsonTarget(t, base, "DynamoDB_20120810.GetItem", map[string]any{
		"TableName": "metrics", "Key": map[string]any{"id": map[string]any{"S": "x"}},
	})
	if code != http.StatusBadRequest || !strings.Contains(string(body), "ResourceNotFoundException") {
		t.Fatalf("GetItem missing table: %d %s", code, body)
	}
}
