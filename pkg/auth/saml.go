package auth

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"encoding/xml"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/crewjam/saml"
	"github.com/crewjam/saml/samlsp"
	dsig "github.com/russellhaering/goxmldsig"
)

const samlRequestCookie = "nim_saml_request"

// SAMLConfig describes the enterprise SAML service-provider integration.
// IdP metadata is required from either URL or file. BaseURL may be omitted for
// direct/local use and is then inferred from Forwarded headers and the request.
type SAMLConfig struct {
	IDPMetadataURL  string
	IDPMetadataFile string
	BaseURL         string
	EntityID        string
	SPKeyFile       string
	SPCertFile      string
	UsernameAttrs   []string
	DisplayAttrs    []string
	GroupAttrs      []string
	DefaultRole     string
	AllowIDPInit    bool
}

func splitEnvList(name string, defaults []string) []string {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return defaults
	}
	out := []string{}
	for _, value := range strings.Split(raw, ",") {
		if value = strings.TrimSpace(value); value != "" {
			out = append(out, value)
		}
	}
	return out
}

func envTrue(name string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(name))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// SAMLConfigFromEnv reports configured only when exactly one IdP metadata
// source is present and optional SP key/certificate paths form a pair.
func SAMLConfigFromEnv() (SAMLConfig, bool) {
	cfg := SAMLConfig{
		IDPMetadataURL:  strings.TrimSpace(os.Getenv("NIMBUS_SAML_IDP_METADATA_URL")),
		IDPMetadataFile: strings.TrimSpace(os.Getenv("NIMBUS_SAML_IDP_METADATA_FILE")),
		BaseURL:         strings.TrimRight(strings.TrimSpace(os.Getenv("NIMBUS_SAML_BASE_URL")), "/"),
		EntityID:        strings.TrimSpace(os.Getenv("NIMBUS_SAML_ENTITY_ID")),
		SPKeyFile:       strings.TrimSpace(os.Getenv("NIMBUS_SAML_SP_KEY_FILE")),
		SPCertFile:      strings.TrimSpace(os.Getenv("NIMBUS_SAML_SP_CERT_FILE")),
		UsernameAttrs: splitEnvList("NIMBUS_SAML_USERNAME_ATTRIBUTES", []string{
			"email", "mail", "userName", "uid",
			"http://schemas.xmlsoap.org/ws/2005/05/identity/claims/emailaddress",
		}),
		DisplayAttrs: splitEnvList("NIMBUS_SAML_DISPLAY_NAME_ATTRIBUTES", []string{
			"displayName", "name", "cn",
			"http://schemas.xmlsoap.org/ws/2005/05/identity/claims/name",
		}),
		GroupAttrs: splitEnvList("NIMBUS_SAML_GROUP_ATTRIBUTES", []string{
			"groups", "memberOf",
			"http://schemas.microsoft.com/ws/2008/06/identity/claims/groups",
		}),
		DefaultRole:  strings.ToLower(strings.TrimSpace(os.Getenv("NIMBUS_SAML_DEFAULT_ROLE"))),
		AllowIDPInit: envTrue("NIMBUS_SAML_ALLOW_IDP_INITIATED"),
	}
	if cfg.DefaultRole == "" {
		cfg.DefaultRole = RoleViewer
	}
	metadataConfigured := (cfg.IDPMetadataURL == "") != (cfg.IDPMetadataFile == "")
	keyPairConfigured := (cfg.SPKeyFile == "") == (cfg.SPCertFile == "")
	return cfg, metadataConfigured && keyPairConfigured && validRole(cfg.DefaultRole)
}

type samlState struct {
	mu sync.Mutex

	key         crypto.Signer
	certificate *x509.Certificate
	idpMetadata *saml.EntityDescriptor
	idpSource   string
	idpAt       time.Time
}

type storedSAMLKeyPair struct {
	KeyPEM  string `json:"key_pem"`
	CertPEM string `json:"cert_pem"`
}

func parseSAMLKeyPair(keyPEM, certPEM []byte) (crypto.Signer, *x509.Certificate, error) {
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, nil, fmt.Errorf("parse SAML SP keypair: %w", err)
	}
	signer, ok := pair.PrivateKey.(crypto.Signer)
	if !ok {
		return nil, nil, fmt.Errorf("SAML SP private key is not a crypto.Signer")
	}
	if len(pair.Certificate) == 0 {
		return nil, nil, fmt.Errorf("SAML SP certificate chain is empty")
	}
	certificate, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return nil, nil, fmt.Errorf("parse SAML SP certificate: %w", err)
	}
	return signer, certificate, nil
}

func generateSAMLKeyPair() (storedSAMLKeyPair, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return storedSAMLKeyPair{}, err
	}
	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return storedSAMLKeyPair{}, err
	}
	current := now()
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "Nimbus SAML Service Provider"},
		NotBefore:    current.Add(-5 * time.Minute),
		NotAfter:     current.AddDate(10, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return storedSAMLKeyPair{}, err
	}
	return storedSAMLKeyPair{
		KeyPEM:  string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})),
		CertPEM: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
	}, nil
}

func (s *Service) samlKeyPair(cfg SAMLConfig) (crypto.Signer, *x509.Certificate, error) {
	s.saml.mu.Lock()
	defer s.saml.mu.Unlock()
	if s.saml.key != nil && s.saml.certificate != nil {
		return s.saml.key, s.saml.certificate, nil
	}
	if cfg.SPKeyFile != "" {
		keyPEM, err := os.ReadFile(cfg.SPKeyFile)
		if err != nil {
			return nil, nil, fmt.Errorf("read SAML SP key: %w", err)
		}
		certPEM, err := os.ReadFile(cfg.SPCertFile)
		if err != nil {
			return nil, nil, fmt.Errorf("read SAML SP certificate: %w", err)
		}
		s.saml.key, s.saml.certificate, err = parseSAMLKeyPair(keyPEM, certPEM)
		return s.saml.key, s.saml.certificate, err
	}

	var pair storedSAMLKeyPair
	var encoded string
	s.mu.Lock()
	encoded, _ = s.settingMetaLocked("saml_sp_keypair")
	s.mu.Unlock()
	if encoded == "" {
		generated, err := generateSAMLKeyPair()
		if err != nil {
			return nil, nil, fmt.Errorf("generate SAML SP keypair: %w", err)
		}
		raw, _ := json.Marshal(generated)
		candidate := string(raw)
		if _, err := s.st.DB().Exec(s.st.Rebind(
			`INSERT INTO auth_meta(key,value) VALUES (?,?) ON CONFLICT(key) DO NOTHING`),
			"saml_sp_keypair", candidate); err != nil {
			return nil, nil, fmt.Errorf("persist SAML SP keypair: %w", err)
		}
		if err := s.st.DB().QueryRow(s.st.Rebind(
			`SELECT value FROM auth_meta WHERE key=?`), "saml_sp_keypair").Scan(&encoded); err != nil {
			return nil, nil, fmt.Errorf("load persisted SAML SP keypair: %w", err)
		}
	}
	if err := json.Unmarshal([]byte(encoded), &pair); err != nil {
		return nil, nil, fmt.Errorf("decode persisted SAML SP keypair: %w", err)
	}
	var err error
	s.saml.key, s.saml.certificate, err = parseSAMLKeyPair([]byte(pair.KeyPEM), []byte(pair.CertPEM))
	return s.saml.key, s.saml.certificate, err
}

func (s *Service) samlIDPMetadata(ctx context.Context, cfg SAMLConfig) (*saml.EntityDescriptor, error) {
	source := cfg.IDPMetadataURL
	if source == "" {
		source = cfg.IDPMetadataFile
	}
	s.saml.mu.Lock()
	if s.saml.idpMetadata != nil && s.saml.idpSource == source && time.Since(s.saml.idpAt) < 5*time.Minute {
		metadata := s.saml.idpMetadata
		s.saml.mu.Unlock()
		return metadata, nil
	}
	s.saml.mu.Unlock()

	var metadata *saml.EntityDescriptor
	var err error
	if cfg.IDPMetadataURL != "" {
		metadataURL, parseErr := url.Parse(cfg.IDPMetadataURL)
		if parseErr != nil || metadataURL.Scheme == "" || metadataURL.Host == "" {
			return nil, fmt.Errorf("invalid SAML IdP metadata URL")
		}
		metadata, err = samlsp.FetchMetadata(ctx, s.httpClient, *metadataURL)
	} else {
		raw, readErr := os.ReadFile(cfg.IDPMetadataFile)
		if readErr != nil {
			return nil, fmt.Errorf("read SAML IdP metadata: %w", readErr)
		}
		metadata, err = samlsp.ParseMetadata(raw)
	}
	if err != nil {
		return nil, fmt.Errorf("load SAML IdP metadata: %w", err)
	}
	s.saml.mu.Lock()
	s.saml.idpMetadata, s.saml.idpSource, s.saml.idpAt = metadata, source, time.Now()
	s.saml.mu.Unlock()
	return metadata, nil
}

func samlBaseURL(cfg SAMLConfig, r *http.Request) string {
	if cfg.BaseURL != "" {
		return cfg.BaseURL
	}
	return scimOrigin(r) + "/api/v1/auth/saml"
}

func (s *Service) samlServiceProvider(ctx context.Context, r *http.Request, cfg SAMLConfig) (*saml.ServiceProvider, error) {
	base, err := url.Parse(samlBaseURL(cfg, r))
	if err != nil || base.Scheme == "" || base.Host == "" {
		return nil, fmt.Errorf("invalid SAML base URL")
	}
	metadataURL, _ := url.Parse(strings.TrimRight(base.String(), "/") + "/metadata")
	acsURL, _ := url.Parse(strings.TrimRight(base.String(), "/") + "/acs")
	key, certificate, err := s.samlKeyPair(cfg)
	if err != nil {
		return nil, err
	}
	idpMetadata, err := s.samlIDPMetadata(ctx, cfg)
	if err != nil {
		return nil, err
	}
	entityID := cfg.EntityID
	if entityID == "" {
		entityID = metadataURL.String()
	}
	return &saml.ServiceProvider{
		EntityID: entityID, Key: key, Certificate: certificate,
		MetadataURL: *metadataURL, AcsURL: *acsURL,
		IDPMetadata: idpMetadata, HTTPClient: s.httpClient,
		AuthnNameIDFormat:  saml.PersistentNameIDFormat,
		SignatureMethod:    dsig.RSASHA256SignatureMethod,
		AllowIDPInitiated:  cfg.AllowIDPInit,
		DefaultRedirectURI: "/dashboard",
	}, nil
}

func (s *Service) signedSAMLRequestID(id string) string {
	return id + "." + s.sign(id)
}

func (s *Service) verifySAMLRequestID(value string) (string, bool) {
	index := strings.LastIndexByte(value, '.')
	if index <= 0 || index == len(value)-1 {
		return "", false
	}
	id, signature := value[:index], value[index+1:]
	return id, subtleStringEqual(signature, s.sign(id))
}

func subtleStringEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func setSAMLRequestCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	proto := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0])
	secure := r.TLS != nil || strings.EqualFold(proto, "https")
	sameSite := http.SameSiteLaxMode
	if secure {
		// SAML HTTP-POST responses arrive cross-site. Modern browsers require
		// SameSite=None + Secure for the request-correlation cookie to accompany
		// that POST. Local plain-HTTP development retains Lax compatibility.
		sameSite = http.SameSiteNoneMode
	}
	http.SetCookie(w, &http.Cookie{
		Name: samlRequestCookie, Value: value, Path: "/api/v1/auth/saml",
		HttpOnly: true, Secure: secure, SameSite: sameSite,
		MaxAge: maxAge,
	})
}

func (h *handlers) samlLogin(w http.ResponseWriter, r *http.Request) {
	if h.enabled404(w) {
		return
	}
	cfg, ok := SAMLConfigFromEnv()
	if !ok {
		writeError(w, http.StatusNotFound, "SAML is not configured")
		return
	}
	sp, err := h.s.samlServiceProvider(r.Context(), r, cfg)
	if err != nil {
		h.s.log.Warn("auth: SAML service provider", "err", err)
		writeError(w, http.StatusBadGateway, "SAML configuration is unavailable")
		return
	}
	idpURL := sp.GetSSOBindingLocation(saml.HTTPRedirectBinding)
	if idpURL == "" {
		writeError(w, http.StatusBadGateway, "IdP metadata does not advertise HTTP-Redirect SSO")
		return
	}
	request, err := sp.MakeAuthenticationRequest(idpURL, saml.HTTPRedirectBinding, saml.HTTPPostBinding)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "create SAML request failed")
		return
	}
	relayState := randHex(12)
	redirect, err := request.Redirect(relayState, sp)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "sign SAML request failed")
		return
	}
	setSAMLRequestCookie(w, r, h.s.signedSAMLRequestID(request.ID), int((10 * time.Minute).Seconds()))
	http.Redirect(w, r, redirect.String(), http.StatusFound)
}

func assertionAttributeValues(assertion *saml.Assertion, names []string) []string {
	wanted := map[string]struct{}{}
	for _, name := range names {
		wanted[strings.ToLower(strings.TrimSpace(name))] = struct{}{}
	}
	out := []string{}
	seen := map[string]struct{}{}
	for _, statement := range assertion.AttributeStatements {
		for _, attribute := range statement.Attributes {
			candidates := []string{attribute.Name, attribute.FriendlyName}
			match := false
			for _, candidate := range candidates {
				lower := strings.ToLower(strings.TrimSpace(candidate))
				if _, ok := wanted[lower]; ok {
					match = true
				}
				for wantedName := range wanted {
					if strings.HasSuffix(lower, "/"+wantedName) || strings.HasSuffix(lower, ":"+wantedName) {
						match = true
					}
				}
			}
			if !match {
				continue
			}
			for _, value := range attribute.Values {
				text := strings.TrimSpace(value.Value)
				if text == "" {
					continue
				}
				if _, exists := seen[text]; exists {
					continue
				}
				seen[text] = struct{}{}
				out = append(out, text)
			}
		}
	}
	return out
}

func firstSAMLAttribute(assertion *saml.Assertion, names []string) string {
	values := assertionAttributeValues(assertion, names)
	if len(values) == 0 {
		return ""
	}
	return values[0]
}

func (s *Service) markSAMLAssertion(id string) error {
	if strings.TrimSpace(id) == "" {
		return fmt.Errorf("SAML assertion has no ID")
	}
	current := now()
	_, _ = s.st.DB().Exec(s.st.Rebind(`DELETE FROM auth_saml_assertions WHERE expires_at < ?`),
		current.Format(time.RFC3339Nano))
	_, err := s.st.DB().Exec(s.st.Rebind(`INSERT INTO auth_saml_assertions(id,expires_at,created_at)
		VALUES (?,?,?)`), id, current.Add(sessionTTL).Format(time.RFC3339Nano), current.Format(time.RFC3339Nano))
	if err != nil {
		return fmt.Errorf("SAML assertion replay or persistence failure: %w", err)
	}
	return nil
}

func (h *handlers) samlACS(w http.ResponseWriter, r *http.Request) {
	if h.enabled404(w) {
		return
	}
	cfg, ok := SAMLConfigFromEnv()
	if !ok {
		writeError(w, http.StatusNotFound, "SAML is not configured")
		return
	}
	sp, err := h.s.samlServiceProvider(r.Context(), r, cfg)
	if err != nil {
		h.s.log.Warn("auth: SAML service provider", "err", err)
		writeError(w, http.StatusBadGateway, "SAML configuration is unavailable")
		return
	}
	possibleIDs := []string{}
	if cookie, cookieErr := r.Cookie(samlRequestCookie); cookieErr == nil {
		if requestID, valid := h.s.verifySAMLRequestID(cookie.Value); valid {
			possibleIDs = append(possibleIDs, requestID)
		}
	}
	if len(possibleIDs) == 0 && !cfg.AllowIDPInit {
		writeError(w, http.StatusBadRequest, "missing or invalid SAML request correlation")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<20)
	if err := r.ParseForm(); err != nil {
		writeError(w, http.StatusBadRequest, "invalid SAML HTTP-POST form")
		return
	}
	assertion, err := sp.ParseResponse(r, possibleIDs)
	if err != nil {
		var invalid *saml.InvalidResponseError
		if errors.As(err, &invalid) {
			// PrivateErr contains validation diagnostics but not the assertion
			// body. Never log InvalidResponseError.Response.
			h.s.log.Warn("auth: SAML response rejected", "reason", invalid.PrivateErr)
		} else {
			h.s.log.Warn("auth: SAML response rejected", "err", err)
		}
		writeError(w, http.StatusUnauthorized, "SAML response verification failed")
		return
	}
	if err := h.s.markSAMLAssertion(assertion.ID); err != nil {
		h.s.log.Warn("auth: SAML assertion replay", "assertion_id", assertion.ID, "err", err)
		writeError(w, http.StatusConflict, "SAML assertion was already consumed")
		return
	}
	if assertion.Subject == nil || assertion.Subject.NameID == nil || strings.TrimSpace(assertion.Subject.NameID.Value) == "" {
		writeError(w, http.StatusUnauthorized, "SAML assertion has no NameID")
		return
	}
	subject := strings.TrimSpace(assertion.Subject.NameID.Value)
	user, err := h.s.UserByExternalIdentity("saml", subject)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "SAML user lookup failed")
		return
	}
	if user == nil {
		username := firstSAMLAttribute(assertion, cfg.UsernameAttrs)
		if username == "" {
			username = subject
			if index := strings.IndexByte(username, '@'); index > 0 {
				username = username[:index]
			}
		}
		username = h.s.uniqueUsername(username)
		displayName := firstSAMLAttribute(assertion, cfg.DisplayAttrs)
		if displayName == "" {
			displayName = username
		}
		user, err = h.s.CreateUser(username, displayName, cfg.DefaultRole, "", "")
		if err != nil {
			writeError(w, http.StatusInternalServerError, "SAML user creation failed")
			return
		}
		if err := h.s.LinkExternalIdentity(user.ID, "saml", subject); err != nil {
			_ = h.s.DeleteUser(user.ID)
			writeError(w, http.StatusConflict, "SAML subject mapping failed")
			return
		}
	}
	if !user.Active {
		writeError(w, http.StatusForbidden, "user is deactivated")
		return
	}
	groups := assertionAttributeValues(assertion, cfg.GroupAttrs)
	if err := h.s.ReplaceExternalGroups(user.ID, "saml", groups); err != nil {
		h.s.log.Warn("auth: reconcile SAML groups", "username", user.Username, "err", err)
		writeError(w, http.StatusInternalServerError, "SAML group mapping failed")
		return
	}
	session := h.s.mintSession(user.Username)
	setSessionCookie(w, session, sessionTTL)
	setSAMLRequestCookie(w, r, "", -1)
	http.Redirect(w, r, "/dashboard", http.StatusFound)
}

func (h *handlers) samlMetadata(w http.ResponseWriter, r *http.Request) {
	if h.enabled404(w) {
		return
	}
	cfg, ok := SAMLConfigFromEnv()
	if !ok {
		writeError(w, http.StatusNotFound, "SAML is not configured")
		return
	}
	sp, err := h.s.samlServiceProvider(r.Context(), r, cfg)
	if err != nil {
		h.s.log.Warn("auth: SAML metadata", "err", err)
		writeError(w, http.StatusBadGateway, "SAML configuration is unavailable")
		return
	}
	raw, err := xml.MarshalIndent(sp.Metadata(), "", "  ")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "render SAML metadata failed")
		return
	}
	w.Header().Set("Content-Type", "application/samlmetadata+xml")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(append([]byte(xml.Header), raw...))
}
