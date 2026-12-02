// Package sanitize removes credential and secret material from fidelity
// captures before it can cross a process boundary or reach durable storage.
package sanitize

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

const MaxPayloadBytes = 64 << 10

// Payload is the bounded persisted representation of one HTTP body.
type Payload struct {
	Text        string `json:"text,omitempty"`
	SHA256      string `json:"sha256"`
	Size        int64  `json:"size"`
	ContentType string `json:"content_type,omitempty"`
	Truncated   bool   `json:"truncated,omitempty"`
	Omitted     bool   `json:"omitted,omitempty"`
}

var (
	bearerPattern     = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[a-z0-9._~+/=-]+`)
	assignmentPattern = regexp.MustCompile(`(?i)(password|passwd|secret|token|authorization|credential|private[_-]?key|access[_-]?key|session)(\s*[:=]\s*)([^\s,;&]+)`)
)

// SensitiveKey uses normalized fragments rather than a fixed casing so it
// catches provider spellings such as SecretAccessKey and client_secret.
func SensitiveKey(key string) bool {
	key = strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(key), "-", ""), "_", ""))
	for _, fragment := range []string{
		"password", "passwd", "secret", "token", "authorization", "credential",
		"privatekey", "accesskey", "session", "signature", "clientassertion",
	} {
		if strings.Contains(key, fragment) {
			return true
		}
	}
	return false
}

// Value recursively copies a JSON-compatible value while replacing sensitive
// fields. The input is never mutated.
func Value(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, child := range typed {
			if SensitiveKey(key) {
				out[key] = "[REDACTED]"
			} else {
				out[key] = Value(child)
			}
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for index, child := range typed {
			out[index] = Value(child)
		}
		return out
	default:
		return typed
	}
}

// PayloadBody returns a hash/size for every body, bounded sanitized text for
// structured/text content, and hash-only metadata for binary/unknown content.
func PayloadBody(body []byte, contentType string) Payload {
	digest := sha256.Sum256(body)
	result := Payload{
		SHA256: hex.EncodeToString(digest[:]), Size: int64(len(body)),
		ContentType: canonicalContentType(contentType),
	}
	if len(body) == 0 {
		return result
	}
	lowerType := strings.ToLower(contentType)
	trimmed := bytes.TrimSpace(body)
	var safe []byte
	switch {
	case strings.Contains(lowerType, "json") || len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '['):
		var value any
		decoder := json.NewDecoder(bytes.NewReader(body))
		decoder.UseNumber()
		if err := decoder.Decode(&value); err == nil {
			safe, _ = json.Marshal(Value(value))
		} else {
			safe = []byte(redactText(string(body)))
		}
	case strings.Contains(lowerType, "x-www-form-urlencoded"):
		if values, err := url.ParseQuery(string(body)); err == nil {
			for key := range values {
				if SensitiveKey(key) {
					values[key] = []string{"[REDACTED]"}
				}
			}
			safe = []byte(values.Encode())
		} else {
			safe = []byte(redactText(string(body)))
		}
	case strings.Contains(lowerType, "xml") || len(trimmed) > 0 && trimmed[0] == '<':
		if sanitized, err := redactXML(body); err == nil {
			safe = sanitized
		} else {
			safe = []byte(redactText(string(body)))
		}
	case strings.HasPrefix(lowerType, "text/") || lowerType == "" && isMostlyText(body):
		safe = []byte(redactText(string(body)))
	default:
		result.Omitted = true
		return result
	}
	if len(safe) > MaxPayloadBytes {
		result.Text = string(safe[:MaxPayloadBytes])
		result.Truncated = true
	} else {
		result.Text = string(safe)
	}
	return result
}

// PayloadPrefix sanitizes a bounded prefix while retaining the hash/size of
// the complete stream. A truncated structured payload is omitted because a
// partial JSON/XML/form document cannot be redacted with certainty.
func PayloadPrefix(prefix []byte, total int64, digest, contentType string) Payload {
	if total <= int64(len(prefix)) {
		return PayloadBody(prefix, contentType)
	}
	lowerType := strings.ToLower(contentType)
	structured := strings.Contains(lowerType, "json") ||
		strings.Contains(lowerType, "xml") ||
		strings.Contains(lowerType, "x-www-form-urlencoded")
	result := Payload{SHA256: digest, Size: total, ContentType: canonicalContentType(contentType), Truncated: true}
	if structured {
		result.Omitted = true
		return result
	}
	safe := PayloadBody(prefix, contentType)
	result.Text, result.Omitted = safe.Text, safe.Omitted
	return result
}

func canonicalContentType(value string) string {
	if index := strings.IndexByte(value, ';'); index >= 0 {
		value = value[:index]
	}
	return strings.ToLower(strings.TrimSpace(value))
}

func isMostlyText(body []byte) bool {
	if len(body) == 0 {
		return true
	}
	invalid := 0
	for _, value := range body {
		if value == 0 || value < 0x09 || value > 0x0d && value < 0x20 {
			invalid++
		}
	}
	return invalid*100/len(body) < 2
}

func redactText(value string) string {
	value = bearerPattern.ReplaceAllString(value, "$1 [REDACTED]")
	return assignmentPattern.ReplaceAllString(value, "$1$2[REDACTED]")
}

func redactXML(body []byte) ([]byte, error) {
	decoder := xml.NewDecoder(bytes.NewReader(body))
	var output bytes.Buffer
	encoder := xml.NewEncoder(&output)
	redactedDepth := 0
	wroteMarker := false
	for {
		token, err := decoder.Token()
		if err != nil {
			if err == io.EOF {
				break
			}
			return nil, err
		}
		switch typed := token.(type) {
		case xml.StartElement:
			if redactedDepth > 0 {
				redactedDepth++
			} else if SensitiveKey(typed.Name.Local) {
				redactedDepth = 1
				wroteMarker = false
			}
			for index := range typed.Attr {
				if SensitiveKey(typed.Attr[index].Name.Local) {
					typed.Attr[index].Value = "[REDACTED]"
				}
			}
			token = typed
		case xml.CharData:
			if redactedDepth > 0 {
				if wroteMarker {
					continue
				}
				token = xml.CharData([]byte("[REDACTED]"))
				wroteMarker = true
			}
		case xml.EndElement:
			if redactedDepth > 0 {
				redactedDepth--
				if redactedDepth == 0 {
					wroteMarker = false
				}
			}
		}
		if err := encoder.EncodeToken(token); err != nil {
			return nil, err
		}
	}
	if err := encoder.Flush(); err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}

// Query strips signing/credential values while preserving routing-relevant
// non-sensitive parameters in a stable encoded order.
func Query(raw string) string {
	values, err := url.ParseQuery(raw)
	if err != nil {
		return ""
	}
	for key := range values {
		if SensitiveKey(key) || strings.HasPrefix(strings.ToLower(key), "x-amz-") && strings.Contains(strings.ToLower(key), "credential") {
			values[key] = []string{"[REDACTED]"}
		}
	}
	return values.Encode()
}

var safeHeaders = map[string]bool{
	"Accept": true, "Content-Type": true, "If-Match": true, "If-None-Match": true,
	"Range": true, "Soapaction": true, "X-Amz-Target": true, "X-Amz-Content-Sha256": true,
	"X-Goog-Api-Client": true, "X-Goog-User-Project": true, "X-Ms-Version": true,
	"X-Nimbus-Partition": true, "X-Nimbus-Region": true, "Location": true, "Etag": true,
}

// Headers retains only protocol/fidelity-relevant fields. Values of any
// sensitive-looking key are never retained even if the allow-list grows.
func Headers(headers http.Header) map[string][]string {
	out := map[string][]string{}
	keys := make([]string, 0, len(headers))
	for key := range headers {
		keys = append(keys, http.CanonicalHeaderKey(key))
	}
	sort.Strings(keys)
	for _, key := range keys {
		if !safeHeaders[key] || SensitiveKey(key) {
			continue
		}
		values := append([]string(nil), headers.Values(key)...)
		if key == "Location" {
			for index, value := range values {
				values[index] = SanitizeURL(value)
			}
		}
		out[key] = values
	}
	return out
}

// SanitizeURL preserves scheme/host/path and non-sensitive query parameters.
func SanitizeURL(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	parsed.User = nil
	parsed.RawQuery = Query(parsed.RawQuery)
	parsed.Fragment = ""
	return parsed.String()
}

// ValidatePayload rejects imported envelopes that claim impossible metadata.
func ValidatePayload(payload Payload) error {
	if payload.Size < 0 || payload.Size > 1<<40 {
		return fmt.Errorf("payload size is invalid")
	}
	if len(payload.Text) > MaxPayloadBytes {
		return fmt.Errorf("payload text exceeds %d bytes", MaxPayloadBytes)
	}
	if payload.SHA256 != "" {
		if len(payload.SHA256) != sha256.Size*2 {
			return fmt.Errorf("payload sha256 is invalid")
		}
		if _, err := hex.DecodeString(payload.SHA256); err != nil {
			return fmt.Errorf("payload sha256 is invalid")
		}
	}
	return nil
}
