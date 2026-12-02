package aws

// Lambda emulation: REST JSON API (2015-03-31) per SPEC §5.
// CreateFunction (zip), List/Get/DeleteFunction, Invoke (sync) with the
// fallback chain: Docker container → local python3/node subprocess →
// simulated 200. Every invocation writes a log row.

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	dockerclient "github.com/moby/moby/client"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

type lambdaService struct{ svc }

func newLambda(d gateway.Deps) gateway.Service { return &lambdaService{svc{deps: d}} }

func (s *lambdaService) Provider() string { return "aws" }
func (s *lambdaService) Name() string     { return "lambda" }

func (s *lambdaService) Migrations() []db.Migration {
	blob := blobType(s.store())
	return []db.Migration{{
		Name: "aws/lambda/001_init",
		SQL: `
CREATE TABLE IF NOT EXISTS aws_lambda_functions (
	workspace TEXT NOT NULL DEFAULT 'default',
	name TEXT NOT NULL,
	region TEXT NOT NULL DEFAULT '',
	attributes TEXT NOT NULL DEFAULT '{}',
	code ` + blob + `,
	created_at TEXT,
	updated_at TEXT,
	PRIMARY KEY (workspace, name)
);
CREATE TABLE IF NOT EXISTS aws_lambda_invocations (
	workspace TEXT NOT NULL DEFAULT 'default',
	id ` + s.store().AutoID() + `,
	function_name TEXT NOT NULL,
	status INTEGER NOT NULL DEFAULT 200,
	payload TEXT NOT NULL DEFAULT '',
	logs TEXT NOT NULL DEFAULT '',
	simulated INTEGER NOT NULL DEFAULT 0,
	created_at TEXT
);`}}
}

func (s *lambdaService) RegisterHTTP(mux *http.ServeMux) {
	mux.HandleFunc("/2015-03-31/functions", s.serveFunctions)
	mux.HandleFunc("/2015-03-31/functions/", s.serveFunction)
}

// functionAttrs is the canonical function state in the primary table.
type functionAttrs struct {
	FunctionName string `json:"FunctionName"`
	FunctionArn  string `json:"FunctionArn"`
	Runtime      string `json:"Runtime"`
	Role         string `json:"Role"`
	Handler      string `json:"Handler"`
	Description  string `json:"Description"`
	Timeout      int    `json:"Timeout"`
	MemorySize   int    `json:"MemorySize"`
	CodeSize     int64  `json:"CodeSize"`
	CodeSha256   string `json:"CodeSha256"`
	Version      string `json:"Version"`
	RevisionId   string `json:"RevisionId"`
	LastModified string `json:"LastModified"`
	PackageType  string `json:"PackageType"`
	State        string `json:"State"`
}

type createFunctionReq struct {
	FunctionName string `json:"FunctionName"`
	Runtime      string `json:"Runtime"`
	Role         string `json:"Role"`
	Handler      string `json:"Handler"`
	Description  string `json:"Description"`
	Timeout      int    `json:"Timeout"`
	MemorySize   int    `json:"MemorySize"`
	Code         struct {
		ZipFile  string `json:"ZipFile"`
		S3Bucket string `json:"S3Bucket"`
		S3Key    string `json:"S3Key"`
	} `json:"Code"`
}

func (s *lambdaService) serveFunctions(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		s.createFunction(w, r)
	case http.MethodGet:
		s.listFunctions(w, r)
	default:
		lambdaError(w, http.StatusMethodNotAllowed, "MethodNotAllowedException", "method not allowed")
	}
}

func (s *lambdaService) serveFunction(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/2015-03-31/functions/")
	parts := strings.SplitN(rest, "/", 2)
	name := parts[0]
	sub := ""
	if len(parts) == 2 {
		sub = parts[1]
	}
	switch {
	case sub == "invocations" && r.Method == http.MethodPost:
		s.invoke(w, r, name)
	case sub == "" && r.Method == http.MethodGet:
		s.getFunction(r.Context(), w, name)
	case sub == "" && r.Method == http.MethodDelete:
		s.deleteFunction(r.Context(), w, name)
	case sub == "" && (r.Method == http.MethodPut || r.Method == http.MethodPatch):
		s.getFunction(r.Context(), w, name) // update accepted as no-op read for emulator leniency
	default:
		lambdaError(w, http.StatusNotFound, "ResourceNotFoundException", "unknown path: "+r.URL.Path)
	}
}

func lambdaError(w http.ResponseWriter, status int, typ, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	fmt.Fprintf(w, `{"Type":"User","message":%s,"code":%s}`,
		jsonQuote(msg), jsonQuote(typ))
}

func jsonQuote(s string) string {
	q, _ := marshalJSON(s)
	return q
}

func (s *lambdaService) createFunction(w http.ResponseWriter, r *http.Request) {
	var req createFunctionReq
	if err := readJSONBody(r, &req); err != nil {
		lambdaError(w, http.StatusBadRequest, "ValidationException", "invalid JSON body")
		return
	}
	if req.FunctionName == "" {
		lambdaError(w, http.StatusBadRequest, "ValidationException", "FunctionName is required")
		return
	}
	var code []byte
	if req.Code.ZipFile != "" {
		b, err := base64.StdEncoding.DecodeString(req.Code.ZipFile)
		if err != nil {
			lambdaError(w, http.StatusBadRequest, "ValidationException", "ZipFile must be base64-encoded")
			return
		}
		code = b
	} else if req.Code.S3Bucket != "" && req.Code.S3Key != "" {
		// Resolve S3-hosted code from the local S3 store.
		s3 := &s3Service{svc{deps: s.deps}}
		if o, _ := s3.latestObject(r.Context(), req.Code.S3Bucket, req.Code.S3Key); o != nil {
			code = o.Data
		}
	}
	if len(code) == 0 {
		// Code placeholder per SPEC: accept and record an empty package.
		code = nil
	}
	if req.Role == "" {
		req.Role = arn("iam", s.region(), "role/lambda-ex")
	}
	if req.Timeout == 0 {
		req.Timeout = 3
	}
	if req.MemorySize == 0 {
		req.MemorySize = 128
	}
	sha := md5hex(code)
	attrs := functionAttrs{
		FunctionName: req.FunctionName,
		FunctionArn:  arn("lambda", s.region(), "function:"+req.FunctionName),
		Runtime:      req.Runtime,
		Role:         req.Role,
		Handler:      req.Handler,
		Description:  req.Description,
		Timeout:      req.Timeout,
		MemorySize:   req.MemorySize,
		CodeSize:     int64(len(code)),
		CodeSha256:   sha,
		Version:      "$LATEST",
		RevisionId:   uuid4(),
		LastModified: s.store().Now(r.Context()).Format("2006-01-02T15:04:05.000+0000"),
		PackageType:  "Zip",
		State:        "Active",
	}
	aj, _ := marshalJSON(attrs)
	if err := s.putPrimary(r.Context(), "aws_lambda_functions", req.FunctionName, s.region(), aj,
		[]string{"code"}, []any{code}); err != nil {
		lambdaError(w, http.StatusInternalServerError, "ServiceException", err.Error())
		return
	}
	s.register(r.Context(), "lambda", "function", req.FunctionName, s.region(), attrs)
	writeJSON(w, http.StatusCreated, attrs)
}

func (s *lambdaService) functionAttrs(ctx context.Context, name string) *functionAttrs {
	row, _ := s.getPrimary(ctx, "aws_lambda_functions", name)
	if row == nil {
		return nil
	}
	var a functionAttrs
	unmarshalJSON(row.Attributes, &a)
	return &a
}

func (s *lambdaService) listFunctions(w http.ResponseWriter, r *http.Request) {
	rows, err := s.listPrimary(r.Context(), "aws_lambda_functions")
	if err != nil {
		lambdaError(w, http.StatusInternalServerError, "ServiceException", err.Error())
		return
	}
	fns := []functionAttrs{}
	for _, row := range rows {
		var a functionAttrs
		unmarshalJSON(row.Attributes, &a)
		if a.FunctionName == "" {
			a.FunctionName = row.Name
		}
		fns = append(fns, a)
	}
	writeJSON(w, http.StatusOK, map[string]any{"Functions": fns})
}

func (s *lambdaService) getFunction(ctx context.Context, w http.ResponseWriter, name string) {
	a := s.functionAttrs(ctx, name)
	if a == nil {
		lambdaError(w, http.StatusNotFound, "ResourceNotFoundException", "Function not found: "+name)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"Configuration": a,
		"Code": map[string]any{
			"RepositoryType": "S3",
			"Location":       fmt.Sprintf("%s/aws/%s/code/%s", s.providerURL(), "nimbus-lambda-code", name),
		},
	})
}

func (s *lambdaService) deleteFunction(ctx context.Context, w http.ResponseWriter, name string) {
	if s.functionAttrs(ctx, name) == nil {
		lambdaError(w, http.StatusNotFound, "ResourceNotFoundException", "Function not found: "+name)
		return
	}
	s.deletePrimary(ctx, "aws_lambda_functions", name)
	s.deregister(ctx, "lambda", "function", name)
	w.WriteHeader(http.StatusNoContent)
}

// --- Invoke with the SPEC §5 fallback chain ---

type invokeResult struct {
	status    int
	payload   []byte
	logs      string
	simulated bool
	execErr   string
}

func (s *lambdaService) invoke(w http.ResponseWriter, r *http.Request, name string) {
	a := s.functionAttrs(r.Context(), name)
	if a == nil {
		lambdaError(w, http.StatusNotFound, "ResourceNotFoundException", "Function not found: "+name)
		return
	}
	event, _ := io.ReadAll(io.LimitReader(r.Body, 16<<20))
	var code []byte
	s.store().DB().QueryRow(s.store().Rebind(
		`SELECT code FROM aws_lambda_functions WHERE workspace = ? AND name = ?`), workspacectx.From(r.Context()), name).Scan(&code)

	res := s.invokeDocker(a, code, event)
	if res == nil {
		res = s.invokeLocal(a, code, event)
	}
	if res == nil {
		res = &invokeResult{
			status:    200,
			payload:   []byte(`{"statusCode":200,"body":"simulated invocation (no runtime available)"}`),
			logs:      "simulated:true — no Docker daemon and no local python3/node runtime available",
			simulated: true,
		}
	}
	s.recordInvocation(r.Context(), name, res)

	w.Header().Set("Content-Type", "application/json")
	if res.execErr != "" {
		w.Header().Set("X-Amz-Function-Error", "Unhandled")
		w.WriteHeader(http.StatusOK)
		fmt.Fprintf(w, `{"errorMessage":%s,"errorType":"RuntimeError"}`, jsonQuote(res.execErr))
		return
	}
	if res.simulated {
		w.Header().Set("X-Amz-Executed-Version", "$LATEST")
	}
	w.WriteHeader(res.status)
	w.Write(res.payload)
}

func (s *lambdaService) recordInvocation(ctx context.Context, name string, res *invokeResult) {
	sim := 0
	if res.simulated {
		sim = 1
	}
	payload := string(res.payload)
	if len(payload) > 4096 {
		payload = payload[:4096]
	}
	_, err := s.store().DB().Exec(s.store().Rebind(
		`INSERT INTO aws_lambda_invocations (workspace, function_name, status, payload, logs, simulated, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`),
		workspacectx.From(ctx), name, res.status, payload, res.logs, sim, s.nowTS(ctx))
	if err != nil {
		s.deps.LoggerOrDefault().Warn("lambda: record invocation failed", "err", err)
	}
}

// extractZip unpacks a zip archive into a fresh temp dir.
func extractZip(code []byte) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(code), int64(len(code)))
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp("", "nimbus-lambda-*")
	if err != nil {
		return "", err
	}
	for _, f := range zr.File {
		if strings.Contains(f.Name, "..") {
			continue
		}
		p := filepath.Join(dir, f.Name)
		if f.FileInfo().IsDir() {
			os.MkdirAll(p, 0o755)
			continue
		}
		os.MkdirAll(filepath.Dir(p), 0o755)
		rc, err := f.Open()
		if err != nil {
			return "", err
		}
		data, err := io.ReadAll(io.LimitReader(rc, 64<<20))
		rc.Close()
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			return "", err
		}
	}
	return dir, nil
}

// invokeDocker runs the function in a public.ecr.aws/lambda/<runtime> style
// container with the code mounted at /var/task (image overridable via the
// NIMBUS_LAMBDA_IMAGE env prefix). Returns nil when Docker is unavailable or
// the attempt cannot start, so the chain falls through.
func (s *lambdaService) invokeDocker(a *functionAttrs, code, event []byte) *invokeResult {
	d := s.deps.Docker
	if d == nil || !d.Available() || len(code) == 0 || a.Handler == "" {
		return nil
	}
	dir, err := extractZip(code)
	if err != nil {
		return nil
	}
	defer os.RemoveAll(dir)
	image := os.Getenv("NIMBUS_LAMBDA_IMAGE_PREFIX")
	if image == "" {
		image = "public.ecr.aws/lambda/"
	}
	image += a.Runtime
	cli := d.Raw()
	if cli == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(a.Timeout+30)*time.Second)
	defer cancel()
	if _, err := cli.ImageInspect(ctx, image); err != nil {
		rc, perr := cli.ImagePull(ctx, image, dockerclient.ImagePullOptions{})
		if perr != nil {
			return nil
		}
		io.Copy(io.Discard, rc)
		rc.Close()
	}
	cfg := &container.Config{
		Image: image,
		Cmd:   []string{a.Handler},
		Env: []string{
			"AWS_LAMBDA_FUNCTION_NAME=" + a.FunctionName,
			"AWS_LAMBDA_FUNCTION_MEMORY_SIZE=" + fmt.Sprint(a.MemorySize),
			"NIMBUS_EVENT=" + string(event),
		},
	}
	host := &container.HostConfig{Mounts: []mount.Mount{
		{Type: mount.TypeBind, Source: dir, Target: "/var/task"},
	}}
	resp, err := cli.ContainerCreate(ctx, dockerclient.ContainerCreateOptions{
		Config: cfg, HostConfig: host,
	})
	if err != nil {
		return nil // fall back to local/simulated
	}
	id := resp.ID
	defer d.StopRemove(context.Background(), id)
	if _, err := cli.ContainerStart(ctx, id, dockerclient.ContainerStartOptions{}); err != nil {
		return nil
	}
	wait := cli.ContainerWait(ctx, id, dockerclient.ContainerWaitOptions{Condition: container.WaitConditionNotRunning})
	var exitCode int64
	select {
	case werr := <-wait.Error:
		if werr != nil {
			return nil
		}
	case st := <-wait.Result:
		exitCode = st.StatusCode
	case <-ctx.Done():
		return &invokeResult{status: 200, logs: "docker timeout", execErr: "lambda timed out"}
	}
	rc, err := cli.ContainerLogs(ctx, id, dockerclient.ContainerLogsOptions{ShowStdout: true, ShowStderr: true})
	if err != nil {
		return nil
	}
	logs, _ := io.ReadAll(io.LimitReader(rc, 1<<20))
	rc.Close()
	if exitCode != 0 {
		return &invokeResult{status: 200, logs: string(logs), execErr: fmt.Sprintf("container exited %d: %s", exitCode, truncate(string(logs), 512))}
	}
	payload := []byte(`{"statusCode":200}`)
	if t := bytes.TrimSpace(logs); len(t) > 0 {
		payload = t
	}
	return &invokeResult{status: 200, payload: payload, logs: "docker container " + id[:12] + " image " + image}
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// runWithTimeout runs c, killing it when d elapses.
func runWithTimeout(c *exec.Cmd, d time.Duration) error {
	if err := c.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	select {
	case err := <-done:
		return err
	case <-time.After(d):
		c.Process.Kill()
		<-done
		return fmt.Errorf("killed after %s", d)
	}
}

// invokeLocal executes a recognizable handler via a local python3/node
// subprocess when the interpreter is present. Returns nil when the runtime
// or handler is not executable locally.
func (s *lambdaService) invokeLocal(a *functionAttrs, code, event []byte) *invokeResult {
	if len(code) == 0 || a.Handler == "" {
		return nil
	}
	module, fn, found := strings.Cut(a.Handler, ".")
	if !found || module == "" || fn == "" {
		return nil
	}
	var cmd func(dir, eventPath string) *exec.Cmd
	switch {
	case strings.HasPrefix(a.Runtime, "python"):
		if _, err := exec.LookPath("python3"); err != nil {
			return nil
		}
		cmd = func(dir, eventPath string) *exec.Cmd {
			script := fmt.Sprintf(`import sys, json
sys.path.insert(0, %q)
import %s
event = json.load(open(%q))
result = %s.%s(event, None)
print(json.dumps(result))`, dir, module, eventPath, module, fn)
			c := exec.Command("python3", "-c", script)
			c.Dir = dir
			return c
		}
	case strings.HasPrefix(a.Runtime, "nodejs"):
		node, err := exec.LookPath("node")
		if err != nil {
			return nil
		}
		_ = node
		cmd = func(dir, eventPath string) *exec.Cmd {
			script := fmt.Sprintf(`const h = require(%q);
const event = require(%q);
Promise.resolve(h.%s(event, {})).then(r => console.log(JSON.stringify(r))).catch(e => { console.error(e); process.exit(1); });`,
				filepath.Join(dir, module), eventPath, fn)
			c := exec.Command("node", "-e", script)
			c.Dir = dir
			return c
		}
	default:
		return nil
	}
	dir, err := extractZip(code)
	if err != nil {
		return nil
	}
	defer os.RemoveAll(dir)
	if _, err := os.Stat(handlerFile(dir, module, a.Runtime)); err != nil {
		return nil // handler file not recognizable in the zip
	}
	eventPath := filepath.Join(dir, ".nimbus-event.json")
	os.WriteFile(eventPath, event, 0o600)
	c := cmd(dir, eventPath)
	var out, errBuf bytes.Buffer
	c.Stdout, c.Stderr = &out, &errBuf
	// The interpreter is given the function timeout plus slack; the caller's
	// HTTP handler remains the outer bound.
	runErr := runWithTimeout(c, time.Duration(a.Timeout+5)*time.Second)
	if runErr != nil {
		return &invokeResult{
			status:  200,
			logs:    errBuf.String(),
			execErr: fmt.Sprintf("local %s execution failed: %v: %s", a.Runtime, runErr, errBuf.String()),
		}
	}
	payload := bytes.TrimSpace(out.Bytes())
	if len(payload) == 0 {
		payload = []byte("null")
	}
	return &invokeResult{status: 200, payload: payload, logs: errBuf.String()}
}

func handlerFile(dir, module, runtime string) string {
	ext := ".py"
	if strings.HasPrefix(runtime, "nodejs") {
		ext = ".js"
	}
	return filepath.Join(dir, module+ext)
}
