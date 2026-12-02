package aws

// STS emulation: AWS query protocol per SPEC §5. AssumeRole issues temporary
// credentials XML; GetCallerIdentity/GetSessionToken complete the surface.
// Stateless (no tables).

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
)

const stsXMLNS = "https://sts.amazonaws.com/doc/2011-06-15/"

type stsService struct{ svc }

func newSTS(d gateway.Deps) gateway.Service { return &stsService{svc{deps: d}} }

func (s *stsService) Provider() string { return "aws" }
func (s *stsService) Name() string     { return "sts" }

func (s *stsService) Migrations() []db.Migration { return nil }

func (s *stsService) RegisterHTTP(mux *http.ServeMux) {
	mux.HandleFunc("/", s.serve)
}

func (s *stsService) serve(w http.ResponseWriter, r *http.Request) {
	form, err := parseForm(r)
	if err != nil {
		queryError(w, http.StatusBadRequest, "InvalidRequest", err.Error())
		return
	}
	switch form.Get("Action") {
	case "AssumeRole":
		s.assumeRole(w, form)
	case "GetCallerIdentity":
		s.getCallerIdentity(w, r)
	case "GetSessionToken":
		s.getSessionToken(w, form)
	default:
		queryError(w, http.StatusBadRequest, "InvalidAction", "unknown or unsupported action: "+form.Get("Action"))
	}
}

func (s *stsService) assumeRole(w http.ResponseWriter, form url.Values) {
	roleARN := form.Get("RoleArn")
	if roleARN == "" {
		queryError(w, http.StatusBadRequest, "MissingParameter", "RoleArn is required")
		return
	}
	session := form.Get("RoleSessionName")
	if session == "" {
		session = "nimbus-session"
	}
	duration := int64(3600)
	if d := form.Get("DurationSeconds"); d != "" {
		fmt.Sscanf(d, "%d", &duration)
	}
	expiry := s.store().Now(formContext(form)).Add(time.Duration(duration) * time.Second)
	creds := fmt.Sprintf(`<Credentials><AccessKeyId>ASIA%s</AccessKeyId><SecretAccessKey>%s</SecretAccessKey><SessionToken>%s</SessionToken><Expiration>%s</Expiration></Credentials>`,
		randHex(8), randHex(20), randHex(64), expiry.Format(time.RFC3339))
	assumed := fmt.Sprintf(`<AssumedRoleUser><Arn>%s</Arn><AssumedRoleId>%s:%s</AssumedRoleId></AssumedRoleUser>`,
		xmlEsc(roleARN+"/"+session), "AROA"+randHex(8), xmlEsc(session))
	queryResponse(w, "AssumeRole", stsXMLNS,
		fmt.Sprintf(`<AssumeRoleResult>%s%s</AssumeRoleResult>`, assumed, creds))
}

func (s *stsService) getCallerIdentity(w http.ResponseWriter, r *http.Request) {
	principal := "nimbus"
	// Best-effort principal extraction from the SigV4 credential scope.
	if auth := r.Header.Get("Authorization"); auth != "" {
		if i := strings.Index(auth, "Credential="); i >= 0 {
			rest := auth[i+len("Credential="):]
			if j := strings.IndexByte(rest, '/'); j >= 0 {
				principal = rest[:j]
			}
		}
	}
	queryResponse(w, "GetCallerIdentity", stsXMLNS, fmt.Sprintf(
		`<GetCallerIdentityResult><Arn>arn:aws:iam::%s:user/%s</Arn><UserId>%s</UserId><Account>%s</Account></GetCallerIdentityResult>`,
		accountID, xmlEsc(principal), "AIDA"+randHex(8), accountID))
}

func (s *stsService) getSessionToken(w http.ResponseWriter, form url.Values) {
	expiry := s.store().Now(formContext(form)).Add(12 * time.Hour)
	queryResponse(w, "GetSessionToken", stsXMLNS, fmt.Sprintf(
		`<GetSessionTokenResult><Credentials><AccessKeyId>ASIA%s</AccessKeyId><SecretAccessKey>%s</SecretAccessKey><SessionToken>%s</SessionToken><Expiration>%s</Expiration></Credentials></GetSessionTokenResult>`,
		randHex(8), randHex(20), randHex(64), expiry.Format(time.RFC3339)))
}
