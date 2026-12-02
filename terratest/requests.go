package nimbustest

import (
	"encoding/json"
	"fmt"
	"io"
	"testing"
	"time"
)

// RequestRecord is one entry of the instance's request-inspector log
// (SPEC §3.6: every provider call is recorded in api_requests).
type RequestRecord struct {
	Method   string
	Path     string
	Provider string
	Service  string
	Status   int
	At       time.Time
}

// requestsFeed mirrors the GET /api/v1/requests JSON envelope.
type requestsFeed struct {
	Requests []struct {
		Ts       string `json:"ts"`
		Provider string `json:"provider"`
		Service  string `json:"service"`
		Method   string `json:"method"`
		Path     string `json:"path"`
		Status   int    `json:"status"`
	} `json:"requests"`
}

// fetchRequests retrieves the request-inspector log; it returns an error
// instead of failing the test so WriteJUnit can degrade gracefully.
func (i *Instance) fetchRequests() ([]RequestRecord, error) {
	resp, err := i.client.Get(i.Endpoint() + "/api/v1/requests?limit=1000")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		return nil, fmt.Errorf("status %s: %s", resp.Status, body)
	}
	var feed requestsFeed
	if err := json.NewDecoder(resp.Body).Decode(&feed); err != nil {
		return nil, fmt.Errorf("decode requests feed: %w", err)
	}
	out := make([]RequestRecord, 0, len(feed.Requests))
	for _, r := range feed.Requests {
		at, _ := time.Parse(time.RFC3339Nano, r.Ts)
		out = append(out, RequestRecord{
			Method:   r.Method,
			Path:     r.Path,
			Provider: r.Provider,
			Service:  r.Service,
			Status:   r.Status,
			At:       at,
		})
	}
	return out, nil
}

// Requests returns the request-inspector log for this instance
// (GET /api/v1/requests), for evidence/assertions. Fails the test on error.
func (i *Instance) Requests(t testing.TB) []RequestRecord {
	t.Helper()
	recs, err := i.fetchRequests()
	if err != nil {
		t.Fatalf("nimbustest: fetch request log: %v", err)
	}
	return recs
}
