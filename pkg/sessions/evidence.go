package sessions

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
)

type evidenceManifest struct {
	FormatVersion int            `json:"format_version"`
	GeneratedAt   string         `json:"generated_at"`
	Session       *Session       `json:"session"`
	Files         []string       `json:"files"`
	Counts        evidenceCounts `json:"counts"`
}

type evidenceCounts struct {
	Requests int `json:"requests"`
	Audits   int `json:"audits"`
	Findings int `json:"findings"`
}

type junitSuite struct {
	XMLName   xml.Name    `xml:"testsuite"`
	Name      string      `xml:"name,attr"`
	Tests     int         `xml:"tests,attr"`
	Failures  int         `xml:"failures,attr"`
	Timestamp string      `xml:"timestamp,attr,omitempty"`
	Cases     []junitCase `xml:"testcase"`
	SystemOut string      `xml:"system-out,omitempty"`
}

type junitCase struct {
	Name      string        `xml:"name,attr"`
	Classname string        `xml:"classname,attr"`
	Time      string        `xml:"time,attr"`
	Failure   *junitFailure `xml:"failure,omitempty"`
}

type junitFailure struct {
	Message string `xml:"message,attr"`
	Body    string `xml:",chardata"`
}

// WriteEvidence writes a gzip-compressed tar archive containing the immutable
// session manifest plus request, audit, topology, JUnit, and SARIF evidence.
func (m *Manager) WriteEvidence(ctx context.Context, id string, output io.Writer) error {
	session, err := m.Get(ctx, id)
	if err != nil {
		return err
	}
	topology, err := m.Topology(ctx, id)
	if err != nil {
		return err
	}
	requests, err := m.store.ListRequestsFilteredContext(ctx, 100000, 0, db.RequestFilter{SessionID: id})
	if err != nil {
		return err
	}
	audits, err := m.store.ListAuditFilteredContext(ctx, 100000, 0, db.AuditFilter{SessionID: id})
	if err != nil {
		return err
	}
	if requests == nil {
		requests = []db.RequestEntry{}
	}
	if audits == nil {
		audits = []db.AuditEntry{}
	}
	sarif, findings := buildSARIF(requests)
	junit := buildJUnit(session, requests)
	files := []string{"manifest.json", "requests.json", "audit.json", "topology.json", "findings.sarif", "junit.xml"}
	manifest := evidenceManifest{
		FormatVersion: 1,
		GeneratedAt:   m.currentTime().Format(time.RFC3339Nano),
		Session:       session,
		Files:         files,
		Counts:        evidenceCounts{Requests: len(requests), Audits: len(audits), Findings: findings},
	}

	jsonFile := func(value any) ([]byte, error) {
		raw, err := json.MarshalIndent(value, "", "  ")
		return append(raw, '\n'), err
	}
	manifestJSON, err := jsonFile(manifest)
	if err != nil {
		return err
	}
	requestsJSON, err := jsonFile(map[string]any{"requests": requests})
	if err != nil {
		return err
	}
	auditJSON, err := jsonFile(map[string]any{"entries": audits})
	if err != nil {
		return err
	}
	topologyJSON, err := jsonFile(topology)
	if err != nil {
		return err
	}
	sarifJSON, err := jsonFile(sarif)
	if err != nil {
		return err
	}
	junitXML, err := xml.MarshalIndent(junit, "", "  ")
	if err != nil {
		return err
	}
	junitXML = append([]byte(xml.Header), append(junitXML, '\n')...)

	gz := gzip.NewWriter(output)
	tarWriter := tar.NewWriter(gz)
	entries := []struct {
		name string
		data []byte
	}{
		{"manifest.json", manifestJSON},
		{"requests.json", requestsJSON},
		{"audit.json", auditJSON},
		{"topology.json", topologyJSON},
		{"findings.sarif", sarifJSON},
		{"junit.xml", junitXML},
	}
	for _, entry := range entries {
		header := &tar.Header{Name: entry.name, Mode: 0o644, Size: int64(len(entry.data)), ModTime: m.currentTime()}
		if err := tarWriter.WriteHeader(header); err != nil {
			return err
		}
		if _, err := tarWriter.Write(entry.data); err != nil {
			return err
		}
	}
	if err := tarWriter.Close(); err != nil {
		return err
	}
	return gz.Close()
}

func buildJUnit(session *Session, requests []db.RequestEntry) junitSuite {
	suite := junitSuite{
		Name:      "nimbus-session-" + session.ID,
		Tests:     len(requests),
		Timestamp: session.StartedAt,
		Cases:     make([]junitCase, 0, len(requests)),
	}
	var summary strings.Builder
	for _, request := range requests {
		className := strings.Trim(strings.Join([]string{"nimbus", request.Provider, request.Service}, "."), ".")
		item := junitCase{
			Name:      request.Method + " " + request.Path,
			Classname: className,
			Time:      strconv.FormatFloat(float64(request.LatencyMs)/1000, 'f', 3, 64),
		}
		if request.Status >= 400 {
			suite.Failures++
			item.Failure = &junitFailure{
				Message: fmt.Sprintf("HTTP %d", request.Status),
				Body:    request.ResponseBody,
			}
		}
		fmt.Fprintf(&summary, "%s %s -> %d (%dms)\n", request.Method, request.Path, request.Status, request.LatencyMs)
		suite.Cases = append(suite.Cases, item)
	}
	suite.SystemOut = summary.String()
	return suite
}

func buildSARIF(requests []db.RequestEntry) (map[string]any, int) {
	results := []map[string]any{}
	for _, request := range requests {
		if request.Status < 400 {
			continue
		}
		ruleID := "NIMBUS_HTTP_4XX"
		level := "warning"
		if request.Status >= 500 {
			ruleID = "NIMBUS_HTTP_5XX"
			level = "error"
		}
		results = append(results, map[string]any{
			"ruleId": ruleID,
			"level":  level,
			"message": map[string]any{
				"text": fmt.Sprintf("%s %s returned HTTP %d", request.Method, request.Path, request.Status),
			},
			"properties": map[string]any{
				"provider": request.Provider, "service": request.Service,
				"request_id": request.RequestID, "latency_ms": request.LatencyMs,
			},
		})
	}
	return map[string]any{
		"$schema": "https://json.schemastore.org/sarif-2.1.0.json",
		"version": "2.1.0",
		"runs": []any{map[string]any{
			"tool": map[string]any{"driver": map[string]any{
				"name": "Nimbus API evidence",
				"rules": []any{
					map[string]any{"id": "NIMBUS_HTTP_4XX", "shortDescription": map[string]string{"text": "Cloud API client error"}},
					map[string]any{"id": "NIMBUS_HTTP_5XX", "shortDescription": map[string]string{"text": "Cloud API server error"}},
				},
			}},
			"results": results,
		}},
	}, len(results)
}
