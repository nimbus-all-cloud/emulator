package mockapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

var exampleDocument = json.RawMessage(`{
  "openapi": "3.1.0",
  "info": {"title": "Accounts", "version": "1.0.0"},
  "paths": {
    "/users/{id}": {
      "get": {
        "responses": {
          "200": {
            "description": "found",
            "headers": {"X-Example": {"schema": {"type": "string", "default": "yes"}}},
            "content": {"application/json": {"example": {"id": "u-1", "name": "Ada"}}}
          }
        }
      },
      "post": {
        "responses": {
          "201": {
            "description": "created",
            "content": {"application/json": {"schema": {"$ref": "#/components/schemas/User"}}}
          }
        }
      }
    }
  },
  "components": {
    "schemas": {
      "User": {
        "type": "object",
        "properties": {
          "active": {"type": "boolean"},
          "email": {"type": "string", "format": "email"},
          "id": {"type": "string", "format": "uuid"}
        }
      }
    }
  }
}`)

func newManager(t *testing.T) (*Manager, *db.Store) {
	t.Helper()
	store, err := db.Open(db.Config{SQLitePath: filepath.Join(t.TempDir(), "mocks.db")})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyMigrations(Migrations()); err != nil {
		store.Close()
		t.Fatal(err)
	}
	manager, err := New(store)
	if err != nil {
		store.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return manager, store
}

func mockContext(workspace string) context.Context {
	return workspacectx.With(context.Background(), workspace)
}

func TestCompileServePersistAndIsolateOpenAPIMock(t *testing.T) {
	manager, store := newManager(t)
	spec, err := manager.Create(mockContext("alpha"), SpecInput{
		Name: "accounts", Description: "Account test API", Document: exampleDocument,
	})
	if err != nil {
		t.Fatal(err)
	}
	if spec.OpenAPIVersion != "3.1.0" || spec.OperationCount != 2 {
		t.Fatalf("spec = %#v", spec)
	}
	mux := http.NewServeMux()
	RegisterRoutes(mux, manager)

	call := func(workspace, method, path string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, nil)
		request = request.WithContext(mockContext(workspace))
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, request)
		return response
	}
	response := call("alpha", http.MethodGet, "/mock/accounts/users/123")
	if response.Code != http.StatusOK || response.Header().Get("X-Example") != "yes" ||
		!strings.Contains(response.Body.String(), `"name":"Ada"`) {
		t.Fatalf("GET response = %d %#v %s", response.Code, response.Header(), response.Body.String())
	}
	response = call("alpha", http.MethodPost, "/mock/accounts/users/123")
	if response.Code != http.StatusCreated ||
		!strings.Contains(response.Body.String(), `"email":"user@example.test"`) ||
		!strings.Contains(response.Body.String(), `"active":false`) {
		t.Fatalf("POST response = %d %s", response.Code, response.Body.String())
	}
	response = call("alpha", http.MethodPut, "/mock/accounts/users/123")
	if response.Code != http.StatusMethodNotAllowed || response.Header().Get("Allow") != "GET, POST" {
		t.Fatalf("method response = %d %#v %s", response.Code, response.Header(), response.Body.String())
	}
	if response = call("beta", http.MethodGet, "/mock/accounts/users/123"); response.Code != http.StatusNotFound {
		t.Fatalf("cross-workspace response = %d %s", response.Code, response.Body.String())
	}

	restarted, err := New(store)
	if err != nil {
		t.Fatal(err)
	}
	persisted, operations, err := restarted.Get(mockContext("alpha"), "accounts")
	if err != nil || persisted.OperationCount != 2 || len(operations) != 2 {
		t.Fatalf("persisted = %#v operations=%d err=%v", persisted, len(operations), err)
	}
}

func TestMockValidationAndManagerBoundary(t *testing.T) {
	manager, _ := newManager(t)
	if _, err := manager.Create(context.Background(), SpecInput{
		Name: "invalid", Document: json.RawMessage(`{"swagger":"2.0","paths":{}}`),
	}); err == nil {
		t.Fatal("Swagger 2 document accepted")
	}
	mux := http.NewServeMux()
	RegisterRoutes(mux, manager)
	body := `{"name":"accounts","document":` + string(exampleDocument) + `}`
	request := httptest.NewRequest(http.MethodPost, "/api/v1/mocks", strings.NewReader(body))
	ctx := workspacectx.With(request.Context(), "alpha")
	ctx = workspacectx.WithIdentity(ctx, workspacectx.Identity{Principal: "dev", Role: "developer"})
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request.WithContext(ctx))
	if response.Code != http.StatusForbidden {
		t.Fatalf("developer management response = %d %s", response.Code, response.Body.String())
	}
}
