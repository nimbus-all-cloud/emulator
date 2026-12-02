// Package nimbustest is a one-line drop-in that lets Terratest/Go test
// suites target an ephemeral, in-process Nimbus instance instead of real
// cloud APIs. It is importable as nimbus/terratest and depends only on the
// Go standard library plus the Nimbus internal packages — it does NOT
// import gruntwork-io/terratest.
//
// Typical usage:
//
//	func TestMyStack(t *testing.T) {
//	    inst := nimbustest.New(t)
//	    inst.SetEnv(t) // AWS_ENDPOINT_URL, AWS_REGION, dummy creds, ...
//	    // ... existing terraform.Options / SDK code runs unchanged ...
//	}
//
// Parallel safety: every Instance is fully independent — own ephemeral port,
// own temp-dir SQLite database, no globals. The isolation boundary is the
// instance: "namespace = instance".
package nimbustest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/nimbus-all-cloud/emulator/serverkit"
)

// Instance is a running ephemeral Nimbus server bound to 127.0.0.1 on a
// random port, with state in a private temp-dir SQLite database.
type Instance struct {
	id        string
	server    *serverkit.Server
	endpoint  string // "http://127.0.0.1:PORT"
	region    string
	stateDir  string
	dbPath    string
	client    *http.Client
	junitPath string
	keepState bool
	start     time.Time

	mu      sync.Mutex
	results []testResult
}

// config accumulates Option settings.
type config struct {
	region         string
	fixtureFiles   []string
	fixtureStreams []io.Reader
	junitPath      string
	keepState      bool
	// postBoot hooks run after boot+fixtures (SPEC-PHASE2: e.g. chaos rules).
	postBoot []func(testing.TB, *Instance)
}

// Option customizes an Instance at construction time.
type Option func(*config)

// WithFixtureFile seeds instance state from a .tfstate JSON file (posted to
// the terraform import API after boot). The test fails if the file cannot
// be read or the import returns a non-2xx status.
func WithFixtureFile(path string) Option {
	return func(c *config) { c.fixtureFiles = append(c.fixtureFiles, path) }
}

// WithFixture seeds instance state from a tfstate JSON stream. The stream is
// consumed during New; read errors or non-2xx import responses fail the test.
func WithFixture(r io.Reader) Option {
	return func(c *config) { c.fixtureStreams = append(c.fixtureStreams, r) }
}

// WithRegion sets the default region (default "us-east-1").
func WithRegion(region string) Option {
	return func(c *config) { c.region = region }
}

// WithJUnit auto-writes a JUnit XML report to path during test cleanup.
func WithJUnit(path string) Option {
	return func(c *config) { c.junitPath = path }
}

// WithKeepState keeps the instance temp dir after cleanup (debugging).
func WithKeepState() Option { return func(c *config) { c.keepState = true } }

// New starts an ephemeral in-process Nimbus (127.0.0.1:0, temp-dir SQLite),
// registers t.Cleanup for shutdown+teardown, and fails the test on error.
//
// Boot: net.Listen("tcp", "127.0.0.1:0") → app.New with
// db.Config{SQLitePath: <tmpdir>/nimbus.db} → go app.ListenAndServe(l) →
// poll /api/v1/health until 200 (5s timeout). Any WithFixture*/WithFixture
// state is imported after the health check passes.
func New(t testing.TB, opts ...Option) *Instance {
	t.Helper()

	cfg := config{region: "us-east-1"}
	for _, opt := range opts {
		opt(&cfg)
	}

	stateDir, err := os.MkdirTemp("", "nimbustest-*")
	if err != nil {
		t.Fatalf("nimbustest: create state dir: %v", err)
	}
	inst := &Instance{
		id:        newID(),
		region:    cfg.region,
		stateDir:  stateDir,
		dbPath:    filepath.Join(stateDir, "nimbus.db"),
		client:    &http.Client{Timeout: 10 * time.Second},
		junitPath: cfg.junitPath,
		keepState: cfg.keepState,
		start:     time.Now(),
	}

	// Roll back temp state if boot fails partway through.
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(stateDir)
		}
	}()

	srv, err := serverkit.Start(serverkit.Options{
		Region:     cfg.region,
		SQLitePath: inst.dbPath,
		Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatalf("nimbustest: serverkit.Start: %v", err)
	}
	inst.server = srv
	inst.endpoint = srv.Endpoint()

	inst.waitHealthy(t)
	inst.seedFixtures(t, cfg)
	for _, fn := range cfg.postBoot {
		fn(t, inst)
	}

	t.Cleanup(func() { inst.cleanup(t) })
	ok = true
	return inst
}

// waitHealthy polls /api/v1/health until 200 or a 5s timeout.
func (i *Instance) waitHealthy(t testing.TB) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	url := i.endpoint + "/api/v1/health"
	for {
		resp, err := i.client.Get(url)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		if time.Now().After(deadline) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = i.server.Shutdown(ctx)
			cancel()
			t.Fatalf("nimbustest: instance did not become healthy within 5s (%s)", url)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// seedFixtures imports all configured tfstate fixtures via the terraform
// import API, failing the test on read errors or non-2xx responses.
func (i *Instance) seedFixtures(t testing.TB, cfg config) {
	t.Helper()
	readers := make([]io.Reader, 0, len(cfg.fixtureFiles)+len(cfg.fixtureStreams))
	for _, path := range cfg.fixtureFiles {
		f, err := os.Open(path)
		if err != nil {
			t.Fatalf("nimbustest: open fixture %s: %v", path, err)
		}
		defer f.Close()
		readers = append(readers, f)
	}
	readers = append(readers, cfg.fixtureStreams...)
	for _, r := range readers {
		body, err := io.ReadAll(r)
		if err != nil {
			t.Fatalf("nimbustest: read fixture: %v", err)
		}
		i.importFixture(t, body)
	}
}

// cleanup runs in t.Cleanup: record the owning test's result, write JUnit
// XML if configured (while the server is still up so the request log can be
// fetched), shut the server down (5s ctx), then delete the temp dir unless
// WithKeepState was set.
func (i *Instance) cleanup(t testing.TB) {
	var err error
	if t.Failed() {
		err = fmt.Errorf("test %s failed", t.Name())
	}
	i.RecordResult(t.Name(), time.Since(i.start), err)

	if i.junitPath != "" {
		i.WriteJUnit(t, i.junitPath)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	_ = i.server.Shutdown(ctx)
	cancel()

	if i.keepState {
		t.Logf("nimbustest: keeping state dir %s", i.stateDir)
	} else {
		_ = os.RemoveAll(i.stateDir)
	}
}

// Endpoint returns the base URL of this instance, "http://127.0.0.1:PORT".
func (i *Instance) Endpoint() string { return i.endpoint }

// AWSEndpoint returns the AWS emulation endpoint prefix (Endpoint()+"/aws/").
// Point AWS SDKs / the AWS CLI at it via AWS_ENDPOINT_URL.
func (i *Instance) AWSEndpoint() string { return i.endpoint + "/aws/" }

// AzureEndpoint returns the Azure emulation endpoint prefix.
func (i *Instance) AzureEndpoint() string { return i.endpoint + "/azure/" }

// GCPEndpoint returns the GCP emulation endpoint prefix.
func (i *Instance) GCPEndpoint() string { return i.endpoint + "/gcp/" }

// Region returns the instance's default region.
func (i *Instance) Region() string { return i.region }

// StateDir returns the temp dir holding this instance's SQLite file.
func (i *Instance) StateDir() string { return i.stateDir }

// newID returns a short random hex id used in JUnit suite names.
func newID() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}
