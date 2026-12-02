package mockapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

var supportedMethods = map[string]bool{
	"get": true, "post": true, "put": true, "patch": true, "delete": true,
	"head": true, "options": true, "trace": true,
}

func compileDocument(raw []byte) (string, []operation, []byte, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var root map[string]any
	if err := decoder.Decode(&root); err != nil {
		return "", nil, nil, fmt.Errorf("document must be OpenAPI JSON: %w", err)
	}
	if root == nil {
		return "", nil, nil, errors.New("document must be a JSON object")
	}
	version, _ := root["openapi"].(string)
	if !strings.HasPrefix(version, "3.") || len(version) > 32 {
		return "", nil, nil, errors.New("openapi must declare a supported 3.x version")
	}
	paths, ok := root["paths"].(map[string]any)
	if !ok || len(paths) == 0 {
		return "", nil, nil, errors.New("openapi paths must contain at least one path")
	}
	operations := []operation{}
	for path, rawItem := range paths {
		if !validTemplate(path) {
			return "", nil, nil, fmt.Errorf("invalid OpenAPI path %q", path)
		}
		item, ok := rawItem.(map[string]any)
		if !ok {
			return "", nil, nil, fmt.Errorf("path %q must be an object", path)
		}
		for method, rawOperation := range item {
			lower := strings.ToLower(method)
			if !supportedMethods[lower] {
				continue
			}
			value, ok := rawOperation.(map[string]any)
			if !ok {
				return "", nil, nil, fmt.Errorf("%s %s must be an object", strings.ToUpper(lower), path)
			}
			compiled, err := compileOperation(root, strings.ToUpper(lower), path, value)
			if err != nil {
				return "", nil, nil, err
			}
			operations = append(operations, compiled)
		}
	}
	if len(operations) == 0 {
		return "", nil, nil, errors.New("openapi document contains no supported operations")
	}
	sort.Slice(operations, func(i, j int) bool {
		if operations[i].Path == operations[j].Path {
			return operations[i].Method < operations[j].Method
		}
		return operations[i].Path < operations[j].Path
	})
	canonical, err := json.Marshal(root)
	return version, operations, canonical, err
}

func validTemplate(path string) bool {
	if !strings.HasPrefix(path, "/") || len(path) > 2048 || strings.ContainsAny(path, "\r\n?#") {
		return false
	}
	for _, segment := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		if strings.Contains(segment, "{") || strings.Contains(segment, "}") {
			if !strings.HasPrefix(segment, "{") || !strings.HasSuffix(segment, "}") ||
				len(segment) < 3 || strings.ContainsAny(segment[1:len(segment)-1], "{} \t") {
				return false
			}
		}
	}
	return true
}

func compileOperation(root map[string]any, method, path string, input map[string]any) (operation, error) {
	responses, ok := input["responses"].(map[string]any)
	if !ok || len(responses) == 0 {
		return operation{}, fmt.Errorf("%s %s must declare responses", method, path)
	}
	statusKey, status, err := selectResponse(responses)
	if err != nil {
		return operation{}, fmt.Errorf("%s %s: %w", method, path, err)
	}
	response, ok := responses[statusKey].(map[string]any)
	if !ok {
		return operation{}, fmt.Errorf("%s %s response %s must be an object", method, path, statusKey)
	}
	compiled := operation{Method: method, Path: path, Status: status, Headers: map[string]string{}}
	if rawHeaders, ok := response["headers"].(map[string]any); ok {
		keys := sortedKeys(rawHeaders)
		for _, name := range keys {
			header, _ := rawHeaders[name].(map[string]any)
			value := synthesize(root, header["schema"], 0)
			if example, exists := header["example"]; exists {
				value = example
			}
			if value != nil {
				compiled.Headers[name] = fmt.Sprint(value)
			}
		}
	}
	content, _ := response["content"].(map[string]any)
	if len(content) == 0 {
		return compiled, nil
	}
	mediaType := selectMediaType(content)
	media, ok := content[mediaType].(map[string]any)
	if !ok {
		return operation{}, fmt.Errorf("%s %s response content %s must be an object", method, path, mediaType)
	}
	var body any
	var exists bool
	if body, exists = media["example"]; !exists {
		if examples, ok := media["examples"].(map[string]any); ok && len(examples) > 0 {
			first := examples[sortedKeys(examples)[0]]
			if example, ok := first.(map[string]any); ok {
				body, exists = example["value"]
			}
		}
	}
	if !exists {
		body = synthesize(root, media["schema"], 0)
	}
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return operation{}, fmt.Errorf("%s %s response example: %w", method, path, err)
		}
		compiled.Body = encoded
	}
	compiled.ContentType = mediaType
	return compiled, nil
}

func selectResponse(responses map[string]any) (string, int, error) {
	type candidate struct {
		key    string
		status int
	}
	candidates := []candidate{}
	for key := range responses {
		status, err := strconv.Atoi(key)
		if err == nil && status >= 200 && status <= 299 {
			candidates = append(candidates, candidate{key: key, status: status})
		}
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].status < candidates[j].status })
	if len(candidates) > 0 {
		return candidates[0].key, candidates[0].status, nil
	}
	if _, exists := responses["default"]; exists {
		return "default", http.StatusOK, nil
	}
	return "", 0, errors.New("must declare a 2xx or default response")
}

func selectMediaType(content map[string]any) string {
	if _, exists := content["application/json"]; exists {
		return "application/json"
	}
	keys := sortedKeys(content)
	return keys[0]
}

func sortedKeys(values map[string]any) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func synthesize(root map[string]any, raw any, depth int) any {
	if depth > 12 {
		return nil
	}
	schema, ok := raw.(map[string]any)
	if !ok {
		return nil
	}
	if ref, _ := schema["$ref"].(string); ref != "" {
		return synthesize(root, resolveRef(root, ref), depth+1)
	}
	for _, key := range []string{"example", "default"} {
		if value, exists := schema[key]; exists {
			return value
		}
	}
	if values, ok := schema["enum"].([]any); ok && len(values) > 0 {
		return values[0]
	}
	for _, key := range []string{"allOf", "oneOf", "anyOf"} {
		values, ok := schema[key].([]any)
		if !ok || len(values) == 0 {
			continue
		}
		if key != "allOf" {
			return synthesize(root, values[0], depth+1)
		}
		merged := map[string]any{}
		for _, value := range values {
			if object, ok := synthesize(root, value, depth+1).(map[string]any); ok {
				for name, field := range object {
					merged[name] = field
				}
			}
		}
		return merged
	}
	kind, _ := schema["type"].(string)
	if kind == "" {
		if _, exists := schema["properties"]; exists {
			kind = "object"
		}
	}
	switch kind {
	case "object":
		output := map[string]any{}
		properties, _ := schema["properties"].(map[string]any)
		for _, name := range sortedKeys(properties) {
			output[name] = synthesize(root, properties[name], depth+1)
		}
		return output
	case "array":
		item := synthesize(root, schema["items"], depth+1)
		if item == nil {
			return []any{}
		}
		return []any{item}
	case "integer":
		return 0
	case "number":
		return 0.0
	case "boolean":
		return false
	case "string":
		switch schema["format"] {
		case "date-time":
			return "2000-01-01T00:00:00Z"
		case "date":
			return "2000-01-01"
		case "uuid":
			return "00000000-0000-4000-8000-000000000000"
		case "email":
			return "user@example.test"
		default:
			return "string"
		}
	default:
		return nil
	}
}

func resolveRef(root map[string]any, ref string) any {
	if !strings.HasPrefix(ref, "#/") {
		return nil
	}
	var current any = root
	for _, token := range strings.Split(strings.TrimPrefix(ref, "#/"), "/") {
		token = strings.ReplaceAll(strings.ReplaceAll(token, "~1", "/"), "~0", "~")
		object, ok := current.(map[string]any)
		if !ok {
			return nil
		}
		current, ok = object[token]
		if !ok {
			return nil
		}
	}
	return current
}
