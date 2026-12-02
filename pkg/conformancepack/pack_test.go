package conformancepack

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRunOrderedPackWithExtraction(t *testing.T) {
	var receivedToken, receivedWorkspace string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedToken, receivedWorkspace = r.Header.Get("X-Nimbus-Token"), r.Header.Get("X-Nimbus-Workspace")
		w.Header().Set("X-Test", "ok")
		if r.URL.Path == "/aws/create" {
			_, _ = w.Write([]byte(`{"id":"resource-7","name":"demo"}`))
			return
		}
		if r.URL.Path != "/aws/resource-7" {
			t.Fatalf("path = %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"state":"ready","name":"demo"}`))
	}))
	defer server.Close()
	pack := Pack{Format: Format, Name: "customer smoke", Version: "1", Defaults: map[string]string{"NAME": "demo"}, Steps: []Step{
		{Name: "create", Method: "POST", Path: "/aws/create", Body: `${NAME}`, Expect: Expectation{Status: []int{200}, Headers: map[string]string{"X-Test": "ok"}, JSON: map[string]any{"/name": "${NAME}"}}, Extract: map[string]string{"RESOURCE_ID": "/id"}},
		{Name: "read", Method: "GET", Path: "/aws/${RESOURCE_ID}", Expect: Expectation{JSON: map[string]any{"/state": "ready"}}},
	}}
	report, err := (Runner{Endpoint: server.URL, Token: "nim_secret", Workspace: "payments"}).Run(pack, "abc")
	if err != nil {
		t.Fatal(err)
	}
	if report.Passed != 2 || report.Failed != 0 || report.Variables["RESOURCE_ID"] != "[REDACTED]" {
		t.Fatalf("report = %+v", report)
	}
	if receivedToken != "nim_secret" || receivedWorkspace != "payments" {
		t.Fatalf("headers = %q %q", receivedToken, receivedWorkspace)
	}
}

func TestParseRejectsCommandsUnsafeHeadersAndUnknownFields(t *testing.T) {
	for _, raw := range []string{
		`{"format":"nimbus-conformance-pack-v1","name":"x","version":"1","steps":[{"name":"x","method":"EXEC","path":"/aws/","expect":{}}]}`,
		`{"format":"nimbus-conformance-pack-v1","name":"x","version":"1","steps":[{"name":"x","method":"GET","path":"//evil.test/","expect":{}}]}`,
		`{"format":"nimbus-conformance-pack-v1","name":"x","version":"1","steps":[{"name":"x","method":"GET","path":"/aws/","headers":{"X-Nimbus-Token":"stolen"},"expect":{}}]}`,
		`{"format":"nimbus-conformance-pack-v1","name":"x","version":"1","steps":[{"name":"x","method":"GET","path":"/aws/","headers":{"Authorization":"Bearer nim_stolen"},"expect":{}}]}`,
		`{"format":"nimbus-conformance-pack-v1","name":"x","version":"1","steps":[{"name":"x","method":"GET","path":"/aws/","headers":{"Cookie":"nim_sess=stolen"},"expect":{}}]}`,
		`{"format":"nimbus-conformance-pack-v1","name":"x","version":"1","steps":[{"name":"x","method":"GET","path":"/aws/","headers":{"Bad Header":"x"},"expect":{}}]}`,
		`{"format":"nimbus-conformance-pack-v1","name":"x","version":"1","steps":[{"name":"x","method":"DELETE","path":"/api/v1/resources","expect":{}}]}`,
		`{"format":"nimbus-conformance-pack-v1","name":"x","version":"1","steps":[{"name":"x","method":"DELETE","path":"/%61pi/v1/resources","expect":{}}]}`,
		`{"format":"nimbus-conformance-pack-v1","name":"x","version":"1","steps":[],"command":"rm"}`,
	} {
		if _, _, err := Parse([]byte(raw)); err == nil {
			t.Fatalf("accepted unsafe pack: %s", raw)
		}
	}
}

func TestRunRejectsCredentialOrOversizedValuesAfterExpansion(t *testing.T) {
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called = true
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	pack := Pack{Format: Format, Name: "x", Version: "1", Steps: []Step{{
		Name: "x", Method: "GET", Path: "/aws/", Headers: map[string]string{"Authorization": "${AUTH}"}, Expect: Expectation{},
	}}}
	report, err := (Runner{Endpoint: server.URL, Variables: map[string]string{"AUTH": "Bearer nim_stolen"}}).Run(pack, "abc")
	if err != nil || report.Failed != 1 || called {
		t.Fatalf("expanded credential report=%+v err=%v called=%t", report, err, called)
	}
	if _, err := expand(strings.Repeat("${BIG}", 4), map[string]string{"BIG": strings.Repeat("x", 300<<10)}); err == nil {
		t.Fatal("oversized expanded value was accepted")
	}
}

func TestReportRedactsSecretVariables(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{}`)) }))
	defer server.Close()
	pack := Pack{Format: Format, Name: "x", Version: "1", Steps: []Step{{Name: "x", Method: "GET", Path: "/aws/", Expect: Expectation{}}}}
	report, err := (Runner{Endpoint: server.URL, Variables: map[string]string{"API_TOKEN": "private", "NAME": "safe"}}).Run(pack, "abc")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(report)
	if strings.Contains(string(raw), "private") || strings.Contains(string(raw), "safe") || report.Variables["NAME"] != "[REDACTED]" {
		t.Fatalf("report leaked secret: %s", raw)
	}
}

func TestRunDoesNotForwardNimbusTokenAcrossRedirect(t *testing.T) {
	var sinkToken string
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sinkToken = r.Header.Get("X-Nimbus-Token")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer sink.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, sink.URL+"/stolen", http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()

	pack := Pack{Format: Format, Name: "redirect", Version: "1", Steps: []Step{{
		Name: "must-not-follow", Method: http.MethodGet, Path: "/redirect", Expect: Expectation{},
	}}}
	report, err := (Runner{Endpoint: redirect.URL, Token: "nim_secret", Client: redirect.Client()}).Run(pack, "abc")
	if err != nil || report.Failed != 1 || report.Passed != 0 {
		t.Fatalf("redirect report=%+v err=%v", report, err)
	}
	if sinkToken != "" {
		t.Fatalf("redirect sink received X-Nimbus-Token %q", sinkToken)
	}
}
