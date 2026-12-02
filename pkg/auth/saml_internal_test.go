package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSAMLRequestCookieSupportsCrossSiteHTTPSPost(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "http://nimbus.test/api/v1/auth/saml/login", nil)
	request.Header.Set("X-Forwarded-Proto", "https")
	recorder := httptest.NewRecorder()
	setSAMLRequestCookie(recorder, request, "signed-request", 600)
	cookies := recorder.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("cookies=%d, want 1", len(cookies))
	}
	if !cookies[0].Secure || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteNoneMode {
		t.Fatalf("HTTPS SAML cookie=%+v, want Secure HttpOnly SameSite=None", cookies[0])
	}

	plain := httptest.NewRecorder()
	setSAMLRequestCookie(plain, httptest.NewRequest(http.MethodGet, "http://localhost/api/v1/auth/saml/login", nil), "local", 600)
	local := plain.Result().Cookies()[0]
	if local.Secure || local.SameSite != http.SameSiteLaxMode {
		t.Fatalf("plain HTTP SAML cookie=%+v, want non-Secure SameSite=Lax", local)
	}
}
