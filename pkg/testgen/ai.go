package testgen

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type AIConfig struct {
	Endpoint string
	Model    string
	Token    string
	Timeout  time.Duration
}

// Suggest asks an operator-configured gateway for structured test cases. The
// payload contains schema only; callers remain responsible for review.
func Suggest(ctx context.Context, config AIConfig, schema Schema) ([]TestCase, error) {
	endpoint, err := url.Parse(strings.TrimSpace(config.Endpoint))
	if err != nil || endpoint.Host == "" || endpoint.User != nil || (endpoint.Scheme != "https" && !(endpoint.Scheme == "http" && loopbackHost(endpoint.Hostname()))) {
		return nil, errors.New("AI endpoint must be HTTPS (loopback HTTP is allowed for local testing)")
	}
	if strings.TrimSpace(config.Model) == "" || len(config.Model) > 200 {
		return nil, errors.New("AI model identifier is required")
	}
	payload := map[string]any{
		"format": "nimbus-terratest-suggestion-request-v1", "model": config.Model, "schema": schema,
		"instructions": "Return 1-20 plan-only test cases. Never propose apply/destroy, credentials, network targets, or variables absent from schema.",
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(encoded))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	if config.Token != "" {
		request.Header.Set("Authorization", "Bearer "+config.Token)
	}
	timeout := config.Timeout
	if timeout <= 0 || timeout > 2*time.Minute {
		timeout = 30 * time.Second
	}
	client := &http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("AI endpoint redirects are disabled") }}
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("AI test suggestion request: %w", err)
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
	if err != nil || len(raw) > 1<<20 {
		return nil, errors.New("AI test suggestion response is unreadable or exceeds 1 MiB")
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("AI test suggestion endpoint returned HTTP %d", response.StatusCode)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	decoder.UseNumber()
	var result struct {
		Format string     `json:"format"`
		Cases  []TestCase `json:"cases"`
	}
	if err := decoder.Decode(&result); err != nil || result.Format != "nimbus-terratest-suggestions-v1" {
		return nil, errors.New("AI endpoint returned an invalid Nimbus suggestion document")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return nil, errors.New("AI endpoint returned trailing data")
	}
	return ValidateCases(schema, result.Cases)
}

func loopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
