package mockapi

import "encoding/json"

type Spec struct {
	Name           string          `json:"name"`
	Workspace      string          `json:"workspace,omitempty"`
	Description    string          `json:"description,omitempty"`
	OpenAPIVersion string          `json:"openapi_version"`
	OperationCount int             `json:"operation_count"`
	CreatedAt      string          `json:"created_at"`
	UpdatedAt      string          `json:"updated_at"`
	Document       json.RawMessage `json:"document,omitempty"`
}

type SpecInput struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Document    json.RawMessage `json:"document"`
}

type operation struct {
	Method      string            `json:"method"`
	Path        string            `json:"path"`
	Status      int               `json:"status"`
	ContentType string            `json:"content_type,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
	Body        json.RawMessage   `json:"body,omitempty"`
}
