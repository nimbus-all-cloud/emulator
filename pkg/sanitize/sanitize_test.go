package sanitize

import (
	"net/http"
	"strings"
	"testing"
)

func TestPayloadBodyRedactsStructuredSecrets(t *testing.T) {
	for name, test := range map[string]struct {
		contentType, body string
	}{
		"json": {"application/json", `{"name":"ok","client_secret":"never","nested":{"accessKeyId":"also-never"}}`},
		"form": {"application/x-www-form-urlencoded", "Action=List&Token=never"},
		"xml":  {"application/xml", `<Root token="never"><Name>ok</Name><SecretAccessKey>also-never</SecretAccessKey></Root>`},
		"text": {"text/plain", "authorization=never Bearer abc.def.ghi"},
	} {
		t.Run(name, func(t *testing.T) {
			payload := PayloadBody([]byte(test.body), test.contentType)
			if payload.Omitted || !strings.Contains(payload.Text, "REDACTED") {
				t.Fatalf("payload not sanitized: %+v", payload)
			}
			if strings.Contains(payload.Text, "never") || strings.Contains(payload.Text, "abc.def.ghi") {
				t.Fatalf("payload leaked secret: %s", payload.Text)
			}
		})
	}
}

func TestBinaryOmittedAndLargeTextBounded(t *testing.T) {
	binary := PayloadBody([]byte{0, 1, 2, 3}, "application/octet-stream")
	if !binary.Omitted || binary.Text != "" || binary.SHA256 == "" || binary.Size != 4 {
		t.Fatalf("binary payload = %+v", binary)
	}
	large := PayloadBody([]byte(strings.Repeat("x", MaxPayloadBytes+10)), "text/plain")
	if !large.Truncated || len(large.Text) != MaxPayloadBytes {
		t.Fatalf("large payload = %+v", large)
	}
	prefix := PayloadPrefix([]byte(`{"secret":"partial`), 1000, strings.Repeat("a", 64), "application/json")
	if !prefix.Truncated || !prefix.Omitted || prefix.Text != "" {
		t.Fatalf("structured prefix = %+v", prefix)
	}
}

func TestHeadersAndQueryNeverKeepCredentials(t *testing.T) {
	headers := http.Header{
		"Authorization": []string{"Bearer never"}, "Cookie": []string{"session=never"},
		"Content-Type": []string{"application/json"}, "X-Amz-Target": []string{"DynamoDB.ListTables"},
		"Location": []string{"https://example.test/items?token=never&safe=yes"},
	}
	safe := Headers(headers)
	if safe["Authorization"] != nil || safe["Cookie"] != nil || safe["Content-Type"][0] != "application/json" {
		t.Fatalf("safe headers = %#v", safe)
	}
	if strings.Contains(safe["Location"][0], "never") || !strings.Contains(safe["Location"][0], "safe=yes") {
		t.Fatalf("safe location = %q", safe["Location"][0])
	}
	query := Query("Action=List&X-Amz-Credential=never&token=never")
	if strings.Contains(query, "never") || !strings.Contains(query, "Action=List") {
		t.Fatalf("safe query = %q", query)
	}
}
