package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/fidelity"
)

const usage = `nimbus-drift replay --cassette FILE [--endpoint URL] [--token TOKEN]
      [--workspace NAME] [--report FILE] [--junit FILE] [--keep]
      Replay a reviewed cassette against Nimbus and emit drift evidence.`

type driftReport struct {
	Format         string                `json:"format"`
	Cassette       string                `json:"cassette"`
	CassetteSHA256 string                `json:"cassette_sha256"`
	CaptureID      string                `json:"capture_id"`
	Replay         fidelity.ReplayRun    `json:"replay"`
	Diffs          []fidelity.ReplayDiff `json:"diffs"`
	CalibratedAt   string                `json:"calibrated_at"`
}

type apiClient struct {
	endpoint, token, workspace string
}

type junitSuite struct {
	XMLName  xml.Name    `xml:"testsuite"`
	Name     string      `xml:"name,attr"`
	Tests    int         `xml:"tests,attr"`
	Failures int         `xml:"failures,attr"`
	Cases    []junitCase `xml:"testcase"`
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

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 || args[0] != "replay" {
		fmt.Fprintln(os.Stderr, "Usage:\n  "+usage)
		return 2
	}
	flags := flag.NewFlagSet("nimbus-drift replay", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	cassettePath := flags.String("cassette", "", "sanitized nimbus-cassette-v1 JSON")
	endpoint := flags.String("endpoint", os.Getenv("NIMBUS_ENDPOINT"), "Nimbus admin endpoint")
	token := flags.String("token", os.Getenv("NIMBUS_TOKEN"), "Nimbus API token")
	workspace := flags.String("workspace", envOr("NIMBUS_WORKSPACE", "default"), "Nimbus workspace")
	reportPath := flags.String("report", "-", "JSON report path or - for stdout")
	junitPath := flags.String("junit", "", "optional JUnit XML path")
	keep := flags.Bool("keep", false, "keep imported capture and replay evidence in Nimbus")
	if err := flags.Parse(args[1:]); err != nil {
		return 2
	}
	if *cassettePath == "" || strings.TrimSpace(*endpoint) == "" || flags.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "nimbus-drift replay: --cassette and --endpoint/NIMBUS_ENDPOINT are required")
		return 2
	}
	controlEndpoint, err := validateEndpoint(*endpoint)
	if err != nil {
		fmt.Fprintln(os.Stderr, "nimbus-drift replay:", err)
		return 2
	}
	raw, err := os.ReadFile(*cassettePath)
	if err != nil || len(raw) == 0 || len(raw) > 64<<20 {
		fmt.Fprintln(os.Stderr, "nimbus-drift replay: cassette is unreadable, empty, or exceeds 64 MiB")
		return 1
	}
	var cassette fidelity.Cassette
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if err := decoder.Decode(&cassette); err != nil || cassette.Format != "nimbus-cassette-v1" {
		fmt.Fprintln(os.Stderr, "nimbus-drift replay: cassette must be nimbus-cassette-v1 JSON")
		return 1
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		fmt.Fprintln(os.Stderr, "nimbus-drift replay: cassette must contain exactly one JSON document")
		return 1
	}
	client := apiClient{endpoint: controlEndpoint, token: *token, workspace: *workspace}
	var capture fidelity.Capture
	if err := client.request(context.Background(), http.MethodPost, "/api/v1/fidelity/captures/import", cassette, &capture); err != nil {
		fmt.Fprintln(os.Stderr, "nimbus-drift replay: import:", err)
		return 1
	}
	if !*keep {
		defer func() {
			_ = client.request(context.Background(), http.MethodDelete, "/api/v1/fidelity/captures/"+url.PathEscape(capture.ID), nil, nil)
		}()
	}
	isolated := true
	var replay fidelity.ReplayRun
	if err := client.request(context.Background(), http.MethodPost, "/api/v1/fidelity/captures/"+url.PathEscape(capture.ID)+"/replay", fidelity.ReplayInput{Isolated: &isolated}, &replay); err != nil {
		fmt.Fprintln(os.Stderr, "nimbus-drift replay: replay:", err)
		return 1
	}
	var response struct {
		Diffs []fidelity.ReplayDiff `json:"diffs"`
	}
	if err := client.request(context.Background(), http.MethodGet, "/api/v1/fidelity/replays/"+url.PathEscape(replay.ID)+"/diffs", nil, &response); err != nil {
		fmt.Fprintln(os.Stderr, "nimbus-drift replay: diffs:", err)
		return 1
	}
	digest := sha256.Sum256(raw)
	report := driftReport{Format: "nimbus-drift-report-v1", Cassette: filepath.Base(*cassettePath), CassetteSHA256: hex.EncodeToString(digest[:]), CaptureID: capture.ID, Replay: replay, Diffs: response.Diffs, CalibratedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	encoded, _ := json.MarshalIndent(report, "", "  ")
	if err := writeArtifact(*reportPath, append(encoded, '\n')); err != nil {
		fmt.Fprintln(os.Stderr, "nimbus-drift replay: write report:", err)
		return 1
	}
	if *junitPath != "" {
		encoded, err := driftJUnit(report)
		if err != nil || writeArtifact(*junitPath, encoded) != nil {
			fmt.Fprintln(os.Stderr, "nimbus-drift replay: write JUnit failed")
			return 1
		}
	}
	fmt.Fprintf(os.Stderr, "nimbus-drift replay: matched=%d mismatched=%d skipped=%d errors=%d\n", replay.Matched, replay.Mismatched, replay.Skipped, replay.Errors)
	if replay.Status != "completed" || replay.Mismatched > 0 || replay.Skipped > 0 || replay.Errors > 0 {
		return 1
	}
	return 0
}

func (client apiClient) request(ctx context.Context, method, path string, payload any, output any) error {
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	request, err := http.NewRequestWithContext(ctx, method, client.endpoint+path, body)
	if err != nil {
		return err
	}
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if client.token != "" {
		request.Header.Set("Authorization", "Bearer "+client.token)
	}
	request.Header.Set("X-Nimbus-Workspace", client.workspace)
	httpClient := http.Client{
		Timeout: 15 * time.Minute,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return fmt.Errorf("redirects are disabled for authenticated Nimbus API requests")
		},
	}
	response, err := httpClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	const limit = 64 << 20
	raw, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return err
	}
	if len(raw) > limit {
		return fmt.Errorf("HTTP response exceeds %d bytes", limit)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		var failure struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &failure)
		if failure.Error == "" {
			failure.Error = strings.TrimSpace(string(raw))
		}
		return fmt.Errorf("HTTP %d: %s", response.StatusCode, failure.Error)
	}
	if output != nil && len(raw) > 0 {
		return json.Unmarshal(raw, output)
	}
	return nil
}

func validateEndpoint(raw string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || parsed.Hostname() == "" || parsed.Opaque != "" {
		return "", fmt.Errorf("Nimbus endpoint must be an absolute HTTP(S) URL")
	}
	parsed.Scheme = strings.ToLower(parsed.Scheme)
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", fmt.Errorf("Nimbus endpoint must use HTTP or HTTPS")
	}
	if parsed.User != nil {
		return "", fmt.Errorf("Nimbus endpoint must not contain user information")
	}
	if parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return "", fmt.Errorf("Nimbus endpoint must not contain a query string or fragment")
	}
	return strings.TrimRight(parsed.String(), "/"), nil
}

func writeArtifact(path string, content []byte) error {
	if path == "-" {
		_, err := os.Stdout.Write(content)
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, content, 0o600)
}

func driftJUnit(report driftReport) ([]byte, error) {
	suite := junitSuite{Name: "nimbus-drift-" + report.Replay.ID, Tests: len(report.Diffs), Failures: report.Replay.Mismatched + report.Replay.Errors + report.Replay.Skipped}
	for _, diff := range report.Diffs {
		item := junitCase{Name: fmt.Sprintf("interaction-%d", diff.Sequence), Classname: "nimbus.drift", Time: fmt.Sprintf("%.3f", float64(diff.LatencyMS)/1000)}
		if diff.Outcome != "matched" {
			message := diff.Error
			if message == "" {
				message = diff.Outcome
			}
			details, _ := json.Marshal(diff.Differences)
			item.Failure = &junitFailure{Message: message, Body: string(details)}
		}
		suite.Cases = append(suite.Cases, item)
	}
	raw, err := xml.MarshalIndent(suite, "", "  ")
	if err != nil {
		return nil, err
	}
	return append([]byte(xml.Header), append(raw, '\n')...), nil
}

func envOr(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}
