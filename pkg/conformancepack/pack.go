// Package conformancepack validates and executes bounded, declarative cloud
// protocol checks against a Nimbus endpoint. Packs never execute host commands.
package conformancepack

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	pathpkg "path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	Format       = "nimbus-conformance-pack-v1"
	ReportFormat = "nimbus-conformance-report-v1"
	maxPackBytes = 1 << 20
	maxBodyBytes = 1 << 20
)

type Pack struct {
	Format      string            `json:"format"`
	Name        string            `json:"name"`
	Version     string            `json:"version"`
	Description string            `json:"description,omitempty"`
	Defaults    map[string]string `json:"defaults,omitempty"`
	Steps       []Step            `json:"steps"`
}

type Step struct {
	Name    string            `json:"name"`
	Method  string            `json:"method"`
	Path    string            `json:"path"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    string            `json:"body,omitempty"`
	Expect  Expectation       `json:"expect"`
	Extract map[string]string `json:"extract,omitempty"`
}

type Expectation struct {
	Status        []int             `json:"status,omitempty"`
	Headers       map[string]string `json:"headers,omitempty"`
	JSON          map[string]any    `json:"json,omitempty"`
	BodyContains  []string          `json:"body_contains,omitempty"`
	MaxDurationMS int64             `json:"max_duration_ms,omitempty"`
}

type Result struct {
	Name       string   `json:"name"`
	Status     string   `json:"status"`
	HTTPStatus int      `json:"http_status,omitempty"`
	DurationMS int64    `json:"duration_ms"`
	Failures   []string `json:"failures"`
}

type Report struct {
	Format      string            `json:"format"`
	Pack        string            `json:"pack"`
	Version     string            `json:"version"`
	PackSHA256  string            `json:"pack_sha256"`
	Endpoint    string            `json:"endpoint"`
	Workspace   string            `json:"workspace"`
	StartedAt   string            `json:"started_at"`
	CompletedAt string            `json:"completed_at"`
	Passed      int               `json:"passed"`
	Failed      int               `json:"failed"`
	Results     []Result          `json:"results"`
	Variables   map[string]string `json:"variables"`
}

type Runner struct {
	Endpoint  string
	Token     string
	Workspace string
	Variables map[string]string
	Client    *http.Client
}

var (
	safeName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._ -]{0,99}$`)
	safeVar  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
	variable = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]{0,63})\}`)
)

func Parse(raw []byte) (Pack, string, error) {
	if len(raw) == 0 || len(raw) > maxPackBytes {
		return Pack{}, "", errors.New("pack must be between 1 byte and 1 MiB")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	decoder.UseNumber()
	var pack Pack
	if err := decoder.Decode(&pack); err != nil {
		return Pack{}, "", fmt.Errorf("decode pack: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return Pack{}, "", errors.New("pack contains trailing data")
	}
	if err := Validate(pack); err != nil {
		return Pack{}, "", err
	}
	digest := sha256.Sum256(raw)
	return pack, hex.EncodeToString(digest[:]), nil
}

func Validate(pack Pack) error {
	if pack.Format != Format {
		return fmt.Errorf("format must be %q", Format)
	}
	if !safeName.MatchString(pack.Name) || !safeName.MatchString(pack.Version) {
		return errors.New("name and version must be printable and 1-100 characters")
	}
	if len(pack.Description) > 1000 || strings.ContainsAny(pack.Description, "\x00\r") {
		return errors.New("description is invalid")
	}
	if len(pack.Defaults) > 64 {
		return errors.New("defaults may contain at most 64 variables")
	}
	for name, value := range pack.Defaults {
		if !safeVar.MatchString(name) || len(value) > 4096 || strings.ContainsRune(value, 0) {
			return fmt.Errorf("default variable %q is invalid", name)
		}
	}
	if len(pack.Steps) == 0 || len(pack.Steps) > 128 {
		return errors.New("pack must contain 1-128 steps")
	}
	seen := map[string]bool{}
	for index, step := range pack.Steps {
		if !safeName.MatchString(step.Name) || seen[step.Name] {
			return fmt.Errorf("steps[%d].name is invalid or duplicated", index)
		}
		seen[step.Name] = true
		method := strings.ToUpper(step.Method)
		switch method {
		case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		default:
			return fmt.Errorf("steps[%d].method is not allowed", index)
		}
		if !safePackPath(step.Path) {
			return fmt.Errorf("steps[%d].path must be a safe endpoint-relative path", index)
		}
		if len(step.Headers) > 64 || len(step.Body) > maxBodyBytes {
			return fmt.Errorf("steps[%d] exceeds header or body limits", index)
		}
		for key, value := range step.Headers {
			canonical := http.CanonicalHeaderKey(key)
			if key != strings.TrimSpace(key) || !validHeaderName(key) ||
				!validHeaderValue(value) || forbiddenPackHeader(canonical, value) {
				return fmt.Errorf("steps[%d] contains an unsafe header", index)
			}
		}
		if len(step.Expect.Status) > 16 || len(step.Expect.Headers) > 32 || len(step.Expect.JSON) > 64 || len(step.Expect.BodyContains) > 32 {
			return fmt.Errorf("steps[%d] exceeds expectation limits", index)
		}
		for _, status := range step.Expect.Status {
			if status < 100 || status > 599 {
				return fmt.Errorf("steps[%d] contains an invalid expected status", index)
			}
		}
		if step.Expect.MaxDurationMS < 0 || step.Expect.MaxDurationMS > 300000 {
			return fmt.Errorf("steps[%d].expect.max_duration_ms is invalid", index)
		}
		for pointer := range step.Expect.JSON {
			if err := validatePointer(pointer); err != nil {
				return fmt.Errorf("steps[%d].expect.json: %w", index, err)
			}
		}
		if len(step.Extract) > 32 {
			return fmt.Errorf("steps[%d] has too many extracts", index)
		}
		for name, pointer := range step.Extract {
			if !safeVar.MatchString(name) {
				return fmt.Errorf("steps[%d] extract variable %q is invalid", index, name)
			}
			if err := validatePointer(pointer); err != nil {
				return fmt.Errorf("steps[%d].extract: %w", index, err)
			}
		}
	}
	return nil
}

func validatePointer(pointer string) error {
	if pointer == "" {
		return nil
	}
	if !strings.HasPrefix(pointer, "/") || len(pointer) > 1024 || strings.ContainsRune(pointer, 0) {
		return fmt.Errorf("JSON pointer %q is invalid", pointer)
	}
	return nil
}

func (runner Runner) Run(pack Pack, digest string) (Report, error) {
	if err := Validate(pack); err != nil {
		return Report{}, err
	}
	endpoint, err := url.Parse(strings.TrimRight(strings.TrimSpace(runner.Endpoint), "/"))
	if err != nil || endpoint.Host == "" || (endpoint.Scheme != "http" && endpoint.Scheme != "https") || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		return Report{}, errors.New("endpoint must be an absolute HTTP(S) URL without credentials, query, or fragment")
	}
	variables := make(map[string]string, len(pack.Defaults)+len(runner.Variables))
	for name, value := range pack.Defaults {
		variables[name] = value
	}
	for name, value := range runner.Variables {
		if !safeVar.MatchString(name) || len(value) > 4096 || strings.ContainsRune(value, 0) {
			return Report{}, fmt.Errorf("variable %q is invalid", name)
		}
		variables[name] = value
	}
	workspace := strings.TrimSpace(runner.Workspace)
	if workspace == "" {
		workspace = "default"
	}
	client := runner.Client
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Minute}
	}
	// Packs are endpoint-relative by contract. Never carry the Nimbus token or
	// workspace header to a redirect target, even when the caller supplies a
	// custom client with redirect following enabled.
	safeClient := *client
	safeClient.CheckRedirect = func(*http.Request, []*http.Request) error {
		return errors.New("conformance redirects are disabled")
	}
	started := time.Now().UTC()
	report := Report{Format: ReportFormat, Pack: pack.Name, Version: pack.Version, PackSHA256: digest, Endpoint: endpoint.String(), Workspace: workspace, StartedAt: started.Format(time.RFC3339Nano), Results: []Result{}}
	for _, step := range pack.Steps {
		result := Result{Name: step.Name, Status: "failed", Failures: []string{}}
		method := strings.ToUpper(step.Method)
		path, err := expand(step.Path, variables)
		if err != nil {
			result.Failures = append(result.Failures, err.Error())
			report.Failed++
			report.Results = append(report.Results, result)
			continue
		}
		if !safePackPath(path) {
			result.Failures = append(result.Failures, "expanded path is not a safe endpoint-relative path")
			report.Failed++
			report.Results = append(report.Results, result)
			continue
		}
		body, err := expand(step.Body, variables)
		if err != nil {
			result.Failures = append(result.Failures, err.Error())
			report.Failed++
			report.Results = append(report.Results, result)
			continue
		}
		resolved, err := endpoint.Parse(path)
		if err != nil || resolved.Host != endpoint.Host || resolved.Scheme != endpoint.Scheme || !safePackPath(resolved.Path) {
			result.Failures = append(result.Failures, "path escaped the configured Nimbus endpoint")
			report.Failed++
			report.Results = append(report.Results, result)
			continue
		}
		request, err := http.NewRequest(method, resolved.String(), strings.NewReader(body))
		if err == nil {
			for key, value := range step.Headers {
				value, err = expand(value, variables)
				if err != nil || !validHeaderValue(value) || forbiddenPackHeader(http.CanonicalHeaderKey(key), value) {
					if err == nil {
						err = errors.New("expanded request header is unsafe")
					}
					break
				}
				request.Header.Set(key, value)
			}
		}
		if err != nil {
			result.Failures = append(result.Failures, "request configuration is invalid")
			report.Failed++
			report.Results = append(report.Results, result)
			continue
		}
		request.Header.Set("X-Nimbus-Workspace", workspace)
		if runner.Token != "" {
			request.Header.Set("X-Nimbus-Token", runner.Token)
		}
		callStarted := time.Now()
		response, callErr := safeClient.Do(request)
		result.DurationMS = time.Since(callStarted).Milliseconds()
		if callErr != nil {
			result.Failures = append(result.Failures, "request failed before Nimbus returned a response")
		} else {
			result.HTTPStatus = response.StatusCode
			raw, readErr := io.ReadAll(io.LimitReader(response.Body, maxBodyBytes+1))
			_ = response.Body.Close()
			if readErr != nil || len(raw) > maxBodyBytes {
				result.Failures = append(result.Failures, "response body is unreadable or exceeds 1 MiB")
			} else {
				result.Failures = append(result.Failures, checkResponse(step.Expect, response, raw, variables)...)
				if len(step.Extract) > 0 {
					var document any
					if err := json.Unmarshal(raw, &document); err != nil {
						result.Failures = append(result.Failures, "extract requires a JSON response")
					} else {
						names := sortedKeys(step.Extract)
						for _, name := range names {
							value, found := jsonPointer(document, step.Extract[name])
							if !found {
								result.Failures = append(result.Failures, fmt.Sprintf("extract %s: JSON pointer %s was not found", name, step.Extract[name]))
								continue
							}
							variables[name] = scalarString(value)
						}
					}
				}
			}
		}
		if step.Expect.MaxDurationMS > 0 && result.DurationMS > step.Expect.MaxDurationMS {
			result.Failures = append(result.Failures, fmt.Sprintf("duration %dms exceeded %dms", result.DurationMS, step.Expect.MaxDurationMS))
		}
		if len(result.Failures) == 0 {
			result.Status = "passed"
			report.Passed++
		} else {
			report.Failed++
		}
		report.Results = append(report.Results, result)
	}
	report.CompletedAt = time.Now().UTC().Format(time.RFC3339Nano)
	report.Variables = redactVariables(variables)
	return report, nil
}

func safePackPath(path string) bool {
	if len(path) == 0 || len(path) > 4096 || !strings.HasPrefix(path, "/") ||
		strings.HasPrefix(path, "//") || strings.ContainsAny(path, "\x00\r\n#") {
		return false
	}
	parsed, err := url.ParseRequestURI(path)
	if err != nil || !strings.HasPrefix(parsed.Path, "/") {
		return false
	}
	lower := strings.ToLower(pathpkg.Clean(parsed.Path))
	for _, controlPath := range []string{"/api", "/dashboard", "/login", "/metrics", "/openapi", "/docs"} {
		if lower == controlPath || strings.HasPrefix(lower, controlPath+"/") || strings.HasPrefix(lower, controlPath+"?") {
			return false
		}
	}
	return true
}

func checkResponse(expect Expectation, response *http.Response, raw []byte, variables map[string]string) []string {
	failures := []string{}
	statuses := expect.Status
	if len(statuses) == 0 {
		for status := 200; status < 300; status++ {
			statuses = append(statuses, status)
		}
	}
	matched := false
	for _, status := range statuses {
		matched = matched || status == response.StatusCode
	}
	if !matched {
		failures = append(failures, fmt.Sprintf("status %d was not expected", response.StatusCode))
	}
	for key, wanted := range expect.Headers {
		wanted, err := expand(wanted, variables)
		if err != nil {
			failures = append(failures, err.Error())
			continue
		}
		if response.Header.Get(key) != wanted {
			failures = append(failures, fmt.Sprintf("header %s did not match", key))
		}
	}
	for _, wanted := range expect.BodyContains {
		wanted, err := expand(wanted, variables)
		if err != nil {
			failures = append(failures, err.Error())
		} else if !bytes.Contains(raw, []byte(wanted)) {
			failures = append(failures, "response body did not contain an expected value")
		}
	}
	if len(expect.JSON) > 0 {
		var document any
		if err := json.Unmarshal(raw, &document); err != nil {
			failures = append(failures, "JSON expectations require a JSON response")
		} else {
			for pointer, wanted := range expect.JSON {
				actual, found := jsonPointer(document, pointer)
				if !found || !jsonEqual(actual, wanted, variables) {
					failures = append(failures, fmt.Sprintf("JSON pointer %s did not match", pointer))
				}
			}
		}
	}
	return failures
}

func expand(input string, values map[string]string) (string, error) {
	matches := variable.FindAllStringSubmatchIndex(input, -1)
	if len(matches) == 0 {
		return input, nil
	}
	var result strings.Builder
	result.Grow(len(input))
	last := 0
	for _, match := range matches {
		name := input[match[2]:match[3]]
		value, ok := values[name]
		if !ok {
			return "", fmt.Errorf("variable %s is not defined", name)
		}
		literal := input[last:match[0]]
		if result.Len()+len(literal)+len(value) > maxBodyBytes {
			return "", errors.New("expanded conformance value exceeds 1 MiB")
		}
		result.WriteString(literal)
		result.WriteString(value)
		last = match[1]
	}
	if result.Len()+len(input[last:]) > maxBodyBytes {
		return "", errors.New("expanded conformance value exceeds 1 MiB")
	}
	result.WriteString(input[last:])
	return result.String(), nil
}

func validHeaderName(name string) bool {
	if name == "" || len(name) > 256 {
		return false
	}
	for index := 0; index < len(name); index++ {
		char := name[index]
		if (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') ||
			(char >= '0' && char <= '9') || strings.ContainsRune("!#$%&'*+-.^_`|~", rune(char)) {
			continue
		}
		return false
	}
	return true
}

func validHeaderValue(value string) bool {
	if len(value) > 8<<10 {
		return false
	}
	for index := 0; index < len(value); index++ {
		char := value[index]
		if (char < 0x20 && char != '\t') || char == 0x7f {
			return false
		}
	}
	return true
}

func forbiddenPackHeader(name, value string) bool {
	switch name {
	case "Connection", "Content-Length", "Cookie", "Host", "Proxy-Authorization",
		"Te", "Trailer", "Transfer-Encoding", "Upgrade", "X-Nimbus-Token":
		return true
	case "Authorization":
		return strings.HasPrefix(strings.ToLower(strings.TrimSpace(value)), "bearer ")
	default:
		return false
	}
}

func jsonPointer(document any, pointer string) (any, bool) {
	if pointer == "" {
		return document, true
	}
	current := document
	for _, raw := range strings.Split(strings.TrimPrefix(pointer, "/"), "/") {
		part := strings.ReplaceAll(strings.ReplaceAll(raw, "~1", "/"), "~0", "~")
		switch typed := current.(type) {
		case map[string]any:
			var ok bool
			current, ok = typed[part]
			if !ok {
				return nil, false
			}
		case []any:
			index, err := strconv.Atoi(part)
			if err != nil || index < 0 || index >= len(typed) {
				return nil, false
			}
			current = typed[index]
		default:
			return nil, false
		}
	}
	return current, true
}

func jsonEqual(actual, wanted any, variables map[string]string) bool {
	if text, ok := wanted.(string); ok {
		expanded, err := expand(text, variables)
		if err != nil {
			return false
		}
		wanted = expanded
	}
	a, _ := json.Marshal(actual)
	b, _ := json.Marshal(wanted)
	return bytes.Equal(a, b)
}

func scalarString(value any) string {
	if text, ok := value.(string); ok {
		return text
	}
	raw, _ := json.Marshal(value)
	return string(raw)
}

func sortedKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func redactVariables(values map[string]string) map[string]string {
	result := make(map[string]string, len(values))
	for name := range values {
		// Values may be customer identifiers or secrets even when their names do
		// not look sensitive. Evidence records presence, never contents.
		result[name] = "[REDACTED]"
	}
	return result
}
