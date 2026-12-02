package nimbustest

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// testResult is one recorded test/subtest outcome.
type testResult struct {
	name string
	d    time.Duration
	err  error
}

// JUnit XML document shapes (subset consumed by CI JUnit reporters).
type junitTestsuite struct {
	XMLName   xml.Name    `xml:"testsuite"`
	Name      string      `xml:"name,attr"`
	Tests     int         `xml:"tests,attr"`
	Failures  int         `xml:"failures,attr"`
	Time      string      `xml:"time,attr"`
	Cases     []junitCase `xml:"testcase"`
	SystemOut string      `xml:"system-out"`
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

// RecordResult records a test/subtest outcome for the JUnit report. New's
// cleanup automatically records the owning test; call this for subtests or
// to attach extra cases (e.g. one per terraform stage).
func (i *Instance) RecordResult(name string, d time.Duration, err error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.results = append(i.results, testResult{name: name, d: d, err: err})
}

// WriteJUnit writes a JUnit XML report to path: one
// <testsuite name="nimbus-<id>">, one <testcase> per recorded result (name,
// classname, time, optional <failure>), and a <system-out> containing the
// request-inspector log summary. Fails the test on error.
func (i *Instance) WriteJUnit(t testing.TB, path string) {
	t.Helper()

	i.mu.Lock()
	results := append([]testResult(nil), i.results...)
	i.mu.Unlock()

	suite := junitTestsuite{
		Name:  "nimbus-" + i.id,
		Tests: len(results),
	}
	var total time.Duration
	for _, r := range results {
		total += r.d
		c := junitCase{
			Name:      r.name,
			Classname: suite.Name,
			Time:      formatSeconds(r.d),
		}
		if r.err != nil {
			suite.Failures++
			c.Failure = &junitFailure{Message: r.err.Error(), Body: r.err.Error()}
		}
		suite.Cases = append(suite.Cases, c)
	}
	suite.Time = formatSeconds(total)
	suite.SystemOut = i.requestLogSummary()

	var buf bytes.Buffer
	buf.WriteString(xml.Header)
	enc := xml.NewEncoder(&buf)
	enc.Indent("", "  ")
	if err := enc.Encode(suite); err != nil {
		t.Errorf("nimbustest: encode junit: %v", err)
		return
	}
	buf.WriteByte('\n')

	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Errorf("nimbustest: create junit dir %s: %v", dir, err)
			return
		}
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Errorf("nimbustest: write junit %s: %v", path, err)
		return
	}
	t.Logf("nimbustest: wrote JUnit report %s (%d tests, %d failures)",
		path, suite.Tests, suite.Failures)
}

// requestLogSummary renders the request-inspector log as plain text for the
// JUnit <system-out> element. Best-effort: a fetch failure is noted inline.
func (i *Instance) requestLogSummary() string {
	recs, err := i.fetchRequests()
	if err != nil {
		return fmt.Sprintf("nimbus request log unavailable: %v", err)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "nimbus request log (%d requests)\n", len(recs))
	for _, r := range recs {
		fmt.Fprintf(&b, "%s %-6s %s provider=%s service=%s status=%d\n",
			r.At.Format(time.RFC3339), r.Method, r.Path, r.Provider, r.Service, r.Status)
	}
	return b.String()
}

// formatSeconds renders a duration as seconds with millisecond precision.
func formatSeconds(d time.Duration) string {
	return strconv.FormatFloat(d.Seconds(), 'f', 3, 64)
}
