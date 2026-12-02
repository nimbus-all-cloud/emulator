package auth_test

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/crewjam/saml"
	"github.com/crewjam/saml/samlsp"
	dsig "github.com/russellhaering/goxmldsig"
	xhtml "golang.org/x/net/html"
)

type testSAMLSPProvider struct{}

func (testSAMLSPProvider) GetServiceProvider(_ *http.Request, entityID string) (*saml.EntityDescriptor, error) {
	response, err := http.Get(entityID)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("SP metadata status %d", response.StatusCode)
	}
	raw, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, err
	}
	return samlsp.ParseMetadata(raw)
}

type testSAMLSessionProvider struct{}

func (testSAMLSessionProvider) GetSession(_ http.ResponseWriter, _ *http.Request, _ *saml.IdpAuthnRequest) *saml.Session {
	current := time.Now().UTC()
	return &saml.Session{
		ID: "saml-test-session", CreateTime: current, ExpireTime: current.Add(time.Hour),
		Index: "saml-test-index", NameID: "alice-saml-subject",
		NameIDFormat: string(saml.PersistentNameIDFormat),
		UserName:     "alice.saml", UserEmail: "alice.saml@example.test",
		UserCommonName: "Alice SAML", Groups: []string{"saml-platform-admins"},
	}
}

func newSAMLTestIDP(t *testing.T) *httptest.Server {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		t.Fatal(err)
	}
	current := time.Now().UTC()
	template := &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: "Nimbus Test IdP"},
		NotBefore: current.Add(-time.Minute), NotAfter: current.Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certificate, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}

	var idp *saml.IdentityProvider
	mux := http.NewServeMux()
	mux.HandleFunc("GET /metadata", func(w http.ResponseWriter, r *http.Request) { idp.ServeMetadata(w, r) })
	mux.HandleFunc("GET /sso", func(w http.ResponseWriter, r *http.Request) { idp.ServeSSO(w, r) })
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	metadataURL, _ := url.Parse(server.URL + "/metadata")
	ssoURL, _ := url.Parse(server.URL + "/sso")
	idp = &saml.IdentityProvider{
		Key: key, Signer: key, Certificate: certificate,
		MetadataURL: *metadataURL, SSOURL: *ssoURL, LoginURL: *ssoURL,
		ServiceProviderProvider: testSAMLSPProvider{},
		SessionProvider:         testSAMLSessionProvider{},
		AssertionMaker:          saml.DefaultAssertionMaker{},
		SignatureMethod:         dsig.RSASHA256SignatureMethod,
	}
	return server
}

func samlPostForm(t *testing.T, body []byte) (string, url.Values) {
	t.Helper()
	document, err := xhtml.Parse(bytes.NewReader(body))
	if err != nil {
		t.Fatalf("parse IdP response form: %v", err)
	}
	action := ""
	values := url.Values{}
	var walk func(*xhtml.Node)
	walk = func(node *xhtml.Node) {
		if node.Type == xhtml.ElementNode && node.Data == "form" {
			for _, attribute := range node.Attr {
				if attribute.Key == "action" {
					action = attribute.Val
				}
			}
		}
		if node.Type == xhtml.ElementNode && node.Data == "input" {
			name, value := "", ""
			for _, attribute := range node.Attr {
				switch attribute.Key {
				case "name":
					name = attribute.Val
				case "value":
					value = attribute.Val
				}
			}
			if name != "" {
				values.Set(name, value)
			}
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(document)
	if action == "" || values.Get("SAMLResponse") == "" {
		t.Fatalf("IdP response form is incomplete: action=%q fields=%v", action, values)
	}
	return action, values
}

func TestSAMLFlowSignedAssertionGroupsAndReplay(t *testing.T) {
	idp := newSAMLTestIDP(t)
	t.Setenv("NIMBUS_AUTH", "1")
	t.Setenv("NIMBUS_ADMIN_PASSWORD", adminPassword)
	t.Setenv("NIMBUS_SAML_IDP_METADATA_URL", idp.URL+"/metadata")
	t.Setenv("NIMBUS_SAML_USERNAME_ATTRIBUTES", "uid")
	t.Setenv("NIMBUS_SAML_DISPLAY_NAME_ATTRIBUTES", "cn")
	t.Setenv("NIMBUS_SAML_GROUP_ATTRIBUTES", "eduPersonAffiliation")
	base := bootApp(t)
	t.Setenv("NIMBUS_SAML_BASE_URL", base+"/api/v1/auth/saml")
	t.Setenv("NIMBUS_SAML_ENTITY_ID", base+"/api/v1/auth/saml/metadata")

	admin := newClient(t)
	login(t, admin, base, "admin", adminPassword)
	if status, body := do(t, admin, http.MethodPost, base+"/api/v1/identity/group-mappings", map[string]any{
		"provider": "saml", "group_value": "saml-platform-admins", "role": "admin",
	}, nil); status != http.StatusCreated {
		t.Fatalf("create SAML group mapping: %d %v", status, body)
	}

	client := newClient(t)
	status, config := do(t, client, http.MethodGet, base+"/api/v1/auth/config", nil, nil)
	if status != http.StatusOK || config["saml_configured"] != true {
		t.Fatalf("SAML config = %d %v", status, config)
	}
	response, err := client.Get(base + "/api/v1/auth/saml/login")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusFound || !strings.HasPrefix(response.Header.Get("Location"), idp.URL+"/sso?") {
		t.Fatalf("SAML login = %d location=%q", response.StatusCode, response.Header.Get("Location"))
	}
	acsURL, _ := url.Parse(base + "/api/v1/auth/saml/acs")
	requestCookies := client.Jar.Cookies(acsURL)
	if len(requestCookies) == 0 {
		t.Fatal("SAML request correlation cookie was not set")
	}

	response, err = client.Get(response.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	formHTML, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("IdP SSO = %d: %s", response.StatusCode, formHTML)
	}
	action, form := samlPostForm(t, formHTML)
	decodedResponse, decodeErr := base64.StdEncoding.DecodeString(form.Get("SAMLResponse"))
	if decodeErr != nil || !bytes.Contains(decodedResponse, []byte("<samlp:Response")) {
		t.Fatalf("IdP emitted invalid SAMLResponse: encoded=%d decoded=%d err=%v prefix=%q",
			len(form.Get("SAMLResponse")), len(decodedResponse), decodeErr, decodedResponse[:min(len(decodedResponse), 80)])
	}
	response, err = client.PostForm(action, form)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusFound || response.Header.Get("Location") != "/dashboard" {
		t.Fatalf("SAML ACS = %d location=%q", response.StatusCode, response.Header.Get("Location"))
	}
	status, me := do(t, client, http.MethodGet, base+"/api/v1/auth/me", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("SAML session /me = %d %v", status, me)
	}
	if me["user"].(map[string]any)["username"] != "alice.saml" ||
		me["principal"].(map[string]any)["role"] != "admin" {
		t.Fatalf("SAML identity/group mapping not applied: %v", me)
	}

	replay, err := http.NewRequest(http.MethodPost, action, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	replay.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, cookie := range requestCookies {
		replay.AddCookie(cookie)
	}
	response, err = client.Do(replay)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusConflict {
		t.Fatalf("replayed SAML assertion = %d, want 409", response.StatusCode)
	}
}
