// Package fuzz exercises Nimbus's complete public provider-protocol boundary.
// The regular test suite replays every checked-in seed once; the scheduled CI
// job lets Go mutate the same corpus and stores any minimizing crash input.
package fuzz

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/nimbus-all-cloud/emulator/pkg/app"
	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
)

const (
	maxFuzzPath = 4096
	maxFuzzBody = 128 << 10
	maxReply    = 2 << 20
)

type corpusCase struct {
	Method      string `json:"method"`
	Path        string `json:"path"`
	Target      string `json:"target,omitempty"`
	ContentType string `json:"content_type,omitempty"`
	Body        string `json:"body,omitempty"`
}

func bootFuzzApp(f *testing.F) (string, *http.Client) {
	f.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		f.Fatal(err)
	}
	instance, err := app.New(app.Options{
		Gateway: gateway.Config{Port: fmt.Sprint(listener.Addr().(*net.TCPAddr).Port), DefaultRegion: "us-east-1"},
		DB:      db.Config{SQLitePath: filepath.Join(f.TempDir(), "fuzz.db")},
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		listener.Close()
		f.Fatal(err)
	}
	go func() { _ = instance.ListenAndServe(listener) }()
	f.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = instance.Shutdown(ctx)
	})
	return "http://" + listener.Addr().String(), &http.Client{Timeout: 3 * time.Second}
}

func loadCorpus(f *testing.F) {
	f.Helper()
	files, err := filepath.Glob("testdata/provider-protocol/*.json")
	if err != nil || len(files) == 0 {
		f.Fatalf("load provider-protocol corpus: files=%d err=%v", len(files), err)
	}
	for _, file := range files {
		raw, readErr := os.ReadFile(file)
		if readErr != nil {
			f.Fatal(readErr)
		}
		var seed corpusCase
		if err := json.Unmarshal(raw, &seed); err != nil {
			f.Fatalf("decode %s: %v", file, err)
		}
		f.Add(seed.Method, seed.Path, seed.Target, seed.ContentType, seed.Body)
	}
}

func safeMethod(input string) string {
	input = strings.ToUpper(strings.TrimSpace(input))
	if input == "" || len(input) > 24 {
		return http.MethodGet
	}
	for _, value := range input {
		if value > unicode.MaxASCII || !(unicode.IsLetter(value) || value == '-') {
			return http.MethodGet
		}
	}
	return input
}

func safePath(input string) (string, bool) {
	if len(input) == 0 || len(input) > maxFuzzPath || input[0] != '/' || strings.ContainsAny(input, "\r\n\x00") {
		return "", false
	}
	providerPath := false
	for _, prefix := range []string{"/aws", "/azure", "/gcp"} {
		providerPath = providerPath || input == prefix || strings.HasPrefix(input, prefix+"/") || strings.HasPrefix(input, prefix+"?")
	}
	if !providerPath {
		return "", false
	}
	return input, true
}

func safeHeader(input string) string {
	if len(input) > 2048 || strings.ContainsAny(input, "\r\n\x00") {
		return ""
	}
	return input
}

// FuzzProviderProtocol feeds mutations through the same router, middleware,
// service parsers, database, and response writers used by the release image.
// Its invariants are deliberately product-level: every accepted request must
// receive a bounded HTTP response and the process must remain ready.
func FuzzProviderProtocol(f *testing.F) {
	f.Setenv("NIMBUS_AUTH", "0")
	loadCorpus(f)
	base, client := bootFuzzApp(f)
	f.Fuzz(func(t *testing.T, method, path, target, contentType, body string) {
		path, ok := safePath(path)
		if !ok || len(body) > maxFuzzBody {
			return
		}
		request, err := http.NewRequest(safeMethod(method), base+path, bytes.NewBufferString(body))
		if err != nil {
			return
		}
		if target = safeHeader(target); target != "" {
			request.Header.Set("X-Amz-Target", target)
		}
		if contentType = safeHeader(contentType); contentType != "" {
			request.Header.Set("Content-Type", contentType)
		}
		request.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential=nimbus/20260911/us-east-1/s3/aws4_request, SignedHeaders=host, Signature=00")
		response, err := client.Do(request)
		if err != nil {
			t.Fatalf("provider request terminated without an HTTP response: %v", err)
		}
		read, readErr := io.Copy(io.Discard, io.LimitReader(response.Body, maxReply+1))
		response.Body.Close()
		if readErr != nil {
			t.Fatalf("read provider response: %v", readErr)
		}
		if response.StatusCode < 100 || response.StatusCode > 599 {
			t.Fatalf("invalid HTTP status %d", response.StatusCode)
		}
		if read > maxReply {
			t.Fatalf("provider response exceeded %d bytes", maxReply)
		}

		health, err := client.Get(base + "/api/v1/ready")
		if err != nil {
			t.Fatalf("emulator stopped responding after provider input: %v", err)
		}
		defer health.Body.Close()
		if health.StatusCode != http.StatusOK {
			t.Fatalf("emulator became unready after provider input: %s", health.Status)
		}
	})
}
