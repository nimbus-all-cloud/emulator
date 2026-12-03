package main

import (
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestHeaderInjectingProxyPreservesAuthorization(t *testing.T) {
	target, err := url.Parse("http://emulator.local")
	if err != nil {
		t.Fatal(err)
	}
	proxy := newHeaderInjectingProxy(target, map[string]string{
		"X-Nimbus-Token":     "token",
		"X-Nimbus-Workspace": "workspace",
	})
	req := httptest.NewRequest("GET", "http://proxy.local/aws/bucket", nil)
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential=test")

	proxy.Director(req)

	if got := req.Header.Get("Authorization"); got != "AWS4-HMAC-SHA256 Credential=test" {
		t.Fatalf("Authorization = %q", got)
	}
	if got := req.Header.Get("X-Nimbus-Token"); got != "token" {
		t.Fatalf("X-Nimbus-Token = %q", got)
	}
	if got := req.Header.Get("X-Nimbus-Workspace"); got != "workspace" {
		t.Fatalf("X-Nimbus-Workspace = %q", got)
	}
	if req.URL.Host != "emulator.local" {
		t.Fatalf("target host = %q", req.URL.Host)
	}
}
