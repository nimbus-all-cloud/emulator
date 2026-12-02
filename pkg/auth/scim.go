package auth

import (
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const (
	scimUserSchema  = "urn:ietf:params:scim:schemas:core:2.0:User"
	scimGroupSchema = "urn:ietf:params:scim:schemas:core:2.0:Group"
	scimListSchema  = "urn:ietf:params:scim:api:messages:2.0:ListResponse"
	scimErrorSchema = "urn:ietf:params:scim:api:messages:2.0:Error"
	scimPatchSchema = "urn:ietf:params:scim:api:messages:2.0:PatchOp"
)

type scimMeta struct {
	ResourceType string `json:"resourceType"`
	Created      string `json:"created,omitempty"`
	LastModified string `json:"lastModified,omitempty"`
	Location     string `json:"location"`
}

type scimUser struct {
	Schemas     []string `json:"schemas"`
	ID          string   `json:"id"`
	ExternalID  string   `json:"externalId,omitempty"`
	UserName    string   `json:"userName"`
	DisplayName string   `json:"displayName,omitempty"`
	Active      bool     `json:"active"`
	Meta        scimMeta `json:"meta"`
}

type scimMember struct {
	Value   string `json:"value"`
	Ref     string `json:"$ref,omitempty"`
	Display string `json:"display,omitempty"`
}

type scimGroup struct {
	Schemas    []string     `json:"schemas"`
	ID         string       `json:"id"`
	ExternalID string       `json:"externalId,omitempty"`
	Display    string       `json:"displayName"`
	Members    []scimMember `json:"members"`
	Meta       scimMeta     `json:"meta"`
}

type scimUserInput struct {
	Schemas     []string `json:"schemas"`
	ExternalID  string   `json:"externalId"`
	UserName    string   `json:"userName"`
	DisplayName string   `json:"displayName"`
	Active      *bool    `json:"active"`
}

type scimGroupInput struct {
	Schemas    []string     `json:"schemas"`
	ExternalID string       `json:"externalId"`
	Display    string       `json:"displayName"`
	Members    []scimMember `json:"members"`
}

type scimPatchRequest struct {
	Schemas    []string        `json:"schemas"`
	Operations []scimOperation `json:"Operations"`
}

type scimOperation struct {
	Op    string          `json:"op"`
	Path  string          `json:"path"`
	Value json.RawMessage `json:"value"`
}

func scimToken() string { return strings.TrimSpace(os.Getenv("NIMBUS_SCIM_TOKEN")) }

func (h *handlers) scimReady(w http.ResponseWriter, r *http.Request) bool {
	if !h.s.Enabled() || scimToken() == "" {
		scimError(w, http.StatusNotFound, "SCIM provisioning is not configured", "")
		return false
	}
	provided := ""
	if header := r.Header.Get("Authorization"); strings.HasPrefix(header, "Bearer ") {
		provided = strings.TrimSpace(strings.TrimPrefix(header, "Bearer "))
	}
	wantHash, gotHash := sha256.Sum256([]byte(scimToken())), sha256.Sum256([]byte(provided))
	if provided != "" && subtle.ConstantTimeCompare(wantHash[:], gotHash[:]) == 1 {
		return true
	}
	if principal := h.s.identify(r); principal != nil && principal.Role == RoleAdmin {
		return true
	}
	w.Header().Set("WWW-Authenticate", `Bearer realm="Nimbus SCIM"`)
	scimError(w, http.StatusUnauthorized, "valid SCIM bearer token required", "")
	return false
}

func decodeSCIM(w http.ResponseWriter, r *http.Request, target any) bool {
	decoder := json.NewDecoder(io.LimitReader(r.Body, 2<<20))
	if err := decoder.Decode(target); err != nil {
		scimError(w, http.StatusBadRequest, "invalid SCIM JSON: "+err.Error(), "invalidSyntax")
		return false
	}
	return true
}

func writeSCIM(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/scim+json")
	w.WriteHeader(status)
	if value != nil {
		_ = json.NewEncoder(w).Encode(value)
	}
}

func scimError(w http.ResponseWriter, status int, detail, scimType string) {
	body := map[string]any{
		"schemas": []string{scimErrorSchema}, "status": strconv.Itoa(status), "detail": detail,
	}
	if scimType != "" {
		body["scimType"] = scimType
	}
	writeSCIM(w, status, body)
}

func scimOrigin(r *http.Request) string {
	proto := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0])
	if proto == "" {
		proto = "http"
		if r.TLS != nil {
			proto = "https"
		}
	}
	host := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Host"), ",")[0])
	if host == "" {
		host = r.Host
	}
	return proto + "://" + host
}

func (h *handlers) scimUserResource(r *http.Request, user *User) (scimUser, error) {
	externalID := ""
	identities, err := h.s.ExternalIdentities(user.ID)
	if err != nil {
		return scimUser{}, err
	}
	for _, identity := range identities {
		if identity.Provider == "scim" {
			externalID = identity.Subject
			break
		}
	}
	location := scimOrigin(r) + "/api/v1/scim/v2/Users/" + url.PathEscape(user.ID)
	return scimUser{
		Schemas: []string{scimUserSchema}, ID: user.ID, ExternalID: externalID,
		UserName: user.Username, DisplayName: user.DisplayName, Active: user.Active,
		Meta: scimMeta{ResourceType: "User", Created: user.CreatedAt,
			LastModified: user.UpdatedAt, Location: location},
	}, nil
}

func scimPagination(r *http.Request, total int) (start, count int) {
	start, count = 1, 100
	if value, err := strconv.Atoi(r.URL.Query().Get("startIndex")); err == nil && value > 0 {
		start = value
	}
	if value, err := strconv.Atoi(r.URL.Query().Get("count")); err == nil && value >= 0 {
		count = value
	}
	if count > 200 {
		count = 200
	}
	if start > total+1 {
		start = total + 1
	}
	return start, count
}

func paginate[T any](values []T, start, count int) []T {
	first := start - 1
	if first < 0 || first >= len(values) || count == 0 {
		return []T{}
	}
	last := first + count
	if last > len(values) {
		last = len(values)
	}
	return values[first:last]
}

var scimEqualFilter = regexp.MustCompile(`(?i)^\s*([a-zA-Z][a-zA-Z0-9.]*)\s+eq\s+"([^"]*)"\s*$`)

func parseSCIMFilter(raw string) (attribute, value string, ok bool) {
	if strings.TrimSpace(raw) == "" {
		return "", "", true
	}
	match := scimEqualFilter.FindStringSubmatch(raw)
	if len(match) != 3 {
		return "", "", false
	}
	return strings.ToLower(match[1]), match[2], true
}

func (h *handlers) scimListUsers(w http.ResponseWriter, r *http.Request) {
	if !h.scimReady(w, r) {
		return
	}
	attribute, value, ok := parseSCIMFilter(r.URL.Query().Get("filter"))
	if !ok || (attribute != "" && attribute != "username" && attribute != "externalid" && attribute != "id") {
		scimError(w, http.StatusBadRequest, "supported user filters are userName, externalId, and id with eq", "invalidFilter")
		return
	}
	users, err := h.s.ListUsers()
	if err != nil {
		scimError(w, http.StatusInternalServerError, "list users failed", "")
		return
	}
	resources := []scimUser{}
	for _, user := range users {
		resource, err := h.scimUserResource(r, user)
		if err != nil {
			scimError(w, http.StatusInternalServerError, "render user failed", "")
			return
		}
		matches := attribute == "" || (attribute == "username" && resource.UserName == value) ||
			(attribute == "externalid" && resource.ExternalID == value) || (attribute == "id" && resource.ID == value)
		if matches {
			resources = append(resources, resource)
		}
	}
	start, count := scimPagination(r, len(resources))
	page := paginate(resources, start, count)
	writeSCIM(w, http.StatusOK, map[string]any{
		"schemas": []string{scimListSchema}, "totalResults": len(resources),
		"startIndex": start, "itemsPerPage": len(page), "Resources": page,
	})
}

func (h *handlers) scimCreateUser(w http.ResponseWriter, r *http.Request) {
	if !h.scimReady(w, r) {
		return
	}
	var input scimUserInput
	if !decodeSCIM(w, r, &input) {
		return
	}
	input.UserName = strings.TrimSpace(input.UserName)
	if input.UserName == "" {
		scimError(w, http.StatusBadRequest, "userName is required", "invalidValue")
		return
	}
	if existing, err := h.s.userByUsername(input.UserName); err != nil {
		scimError(w, http.StatusInternalServerError, "user lookup failed", "")
		return
	} else if existing != nil {
		scimError(w, http.StatusConflict, "userName already exists", "uniqueness")
		return
	}
	if input.ExternalID != "" {
		if existing, err := h.s.UserByExternalIdentity("scim", input.ExternalID); err != nil {
			scimError(w, http.StatusInternalServerError, "externalId lookup failed", "")
			return
		} else if existing != nil {
			scimError(w, http.StatusConflict, "externalId already exists", "uniqueness")
			return
		}
	}
	user, err := h.s.CreateUser(input.UserName, input.DisplayName, RoleViewer, "", "")
	if err != nil {
		scimError(w, http.StatusConflict, "create user failed: "+err.Error(), "uniqueness")
		return
	}
	subject := strings.TrimSpace(input.ExternalID)
	if subject == "" {
		subject = user.ID
	}
	if err := h.s.LinkExternalIdentity(user.ID, "scim", subject); err != nil {
		_ = h.s.DeleteUser(user.ID)
		scimError(w, http.StatusConflict, err.Error(), "uniqueness")
		return
	}
	if input.Active != nil && !*input.Active {
		user, err = h.s.SetUserActive(user.ID, false)
		if err != nil {
			scimError(w, http.StatusInternalServerError, "deactivate user failed", "")
			return
		}
	}
	resource, err := h.scimUserResource(r, user)
	if err != nil {
		scimError(w, http.StatusInternalServerError, "render user failed", "")
		return
	}
	w.Header().Set("Location", resource.Meta.Location)
	writeSCIM(w, http.StatusCreated, resource)
}

func (h *handlers) scimGetUser(w http.ResponseWriter, r *http.Request) {
	if !h.scimReady(w, r) {
		return
	}
	user, err := h.s.UserByID(r.PathValue("id"))
	if err != nil {
		scimError(w, http.StatusInternalServerError, "get user failed", "")
		return
	}
	if user == nil {
		scimError(w, http.StatusNotFound, "user not found", "")
		return
	}
	resource, err := h.scimUserResource(r, user)
	if err != nil {
		scimError(w, http.StatusInternalServerError, "render user failed", "")
		return
	}
	writeSCIM(w, http.StatusOK, resource)
}

func (h *handlers) applySCIMUserInput(id string, input scimUserInput) (*User, error) {
	user, err := h.s.UserByID(id)
	if err != nil || user == nil {
		return user, err
	}
	if strings.TrimSpace(input.UserName) != "" && strings.TrimSpace(input.UserName) != user.Username {
		user, err = h.s.RenameUser(id, input.UserName)
		if err != nil {
			return nil, err
		}
	}
	if input.DisplayName != "" && input.DisplayName != user.DisplayName {
		user, err = h.s.UpdateUser(id, input.DisplayName, "", "")
		if err != nil {
			return nil, err
		}
	}
	if input.ExternalID != "" {
		if err := h.s.LinkExternalIdentity(id, "scim", input.ExternalID); err != nil {
			return nil, err
		}
	}
	if input.Active != nil && *input.Active != user.Active {
		user, err = h.s.SetUserActive(id, *input.Active)
	}
	return user, err
}

func (h *handlers) scimReplaceUser(w http.ResponseWriter, r *http.Request) {
	if !h.scimReady(w, r) {
		return
	}
	var input scimUserInput
	if !decodeSCIM(w, r, &input) {
		return
	}
	user, err := h.applySCIMUserInput(r.PathValue("id"), input)
	if err != nil {
		scimMutationError(w, err, "replace user")
		return
	}
	if user == nil {
		scimError(w, http.StatusNotFound, "user not found", "")
		return
	}
	resource, err := h.scimUserResource(r, user)
	if err != nil {
		scimError(w, http.StatusInternalServerError, "render user failed", "")
		return
	}
	writeSCIM(w, http.StatusOK, resource)
}

func rawString(value json.RawMessage) (string, error) {
	var text string
	if err := json.Unmarshal(value, &text); err == nil {
		return text, nil
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(value, &object); err != nil {
		return "", err
	}
	for _, key := range []string{"userName", "displayName", "externalId"} {
		if raw, ok := object[key]; ok {
			if err := json.Unmarshal(raw, &text); err != nil {
				return "", err
			}
			return text, nil
		}
	}
	return "", fmt.Errorf("string value required")
}

func (h *handlers) scimPatchUser(w http.ResponseWriter, r *http.Request) {
	if !h.scimReady(w, r) {
		return
	}
	var patch scimPatchRequest
	if !decodeSCIM(w, r, &patch) {
		return
	}
	user, err := h.s.UserByID(r.PathValue("id"))
	if err != nil || user == nil {
		if user == nil {
			scimError(w, http.StatusNotFound, "user not found", "")
		} else {
			scimError(w, http.StatusInternalServerError, "get user failed", "")
		}
		return
	}
	for _, operation := range patch.Operations {
		op := strings.ToLower(strings.TrimSpace(operation.Op))
		path := strings.ToLower(strings.TrimSpace(operation.Path))
		if op != "add" && op != "replace" && op != "remove" {
			scimError(w, http.StatusBadRequest, "unsupported PatchOp operation", "invalidValue")
			return
		}
		input := scimUserInput{}
		switch path {
		case "active":
			value := false
			if op != "remove" && json.Unmarshal(operation.Value, &value) != nil {
				scimError(w, http.StatusBadRequest, "active must be boolean", "invalidValue")
				return
			}
			input.Active = &value
		case "username", "displayname", "externalid":
			value, valueErr := rawString(operation.Value)
			if valueErr != nil || op == "remove" {
				scimError(w, http.StatusBadRequest, path+" requires a string value", "invalidValue")
				return
			}
			if path == "username" {
				input.UserName = value
			} else if path == "displayname" {
				input.DisplayName = value
			} else {
				input.ExternalID = value
			}
		default:
			scimError(w, http.StatusBadRequest, "supported user patch paths are active, userName, displayName and externalId", "invalidPath")
			return
		}
		user, err = h.applySCIMUserInput(user.ID, input)
		if err != nil {
			scimMutationError(w, err, "patch user")
			return
		}
	}
	resource, err := h.scimUserResource(r, user)
	if err != nil {
		scimError(w, http.StatusInternalServerError, "render user failed", "")
		return
	}
	writeSCIM(w, http.StatusOK, resource)
}

func (h *handlers) scimDeleteUser(w http.ResponseWriter, r *http.Request) {
	if !h.scimReady(w, r) {
		return
	}
	user, err := h.s.SetUserActive(r.PathValue("id"), false)
	if err != nil {
		scimMutationError(w, err, "deactivate user")
		return
	}
	if user == nil {
		scimError(w, http.StatusNotFound, "user not found", "")
		return
	}
	writeSCIM(w, http.StatusNoContent, nil)
}

func scimMutationError(w http.ResponseWriter, err error, action string) {
	message := strings.ToLower(err.Error())
	switch {
	case errors.Is(err, sql.ErrNoRows):
		scimError(w, http.StatusNotFound, action+": resource not found", "")
	case strings.Contains(message, "unique"), strings.Contains(message, "duplicate"), strings.Contains(message, "already linked"):
		scimError(w, http.StatusConflict, action+": "+err.Error(), "uniqueness")
	case strings.Contains(message, "required"), strings.Contains(message, "member"), strings.Contains(message, "last admin"):
		scimError(w, http.StatusBadRequest, action+": "+err.Error(), "invalidValue")
	default:
		scimError(w, http.StatusInternalServerError, action+" failed", "")
	}
}

func (h *handlers) scimGroupResource(r *http.Request, group *DirectoryGroup) scimGroup {
	members := make([]scimMember, 0, len(group.Members))
	for _, member := range group.Members {
		members = append(members, scimMember{
			Value: member.ID, Display: member.Username,
			Ref: scimOrigin(r) + "/api/v1/scim/v2/Users/" + url.PathEscape(member.ID),
		})
	}
	location := scimOrigin(r) + "/api/v1/scim/v2/Groups/" + url.PathEscape(group.ID)
	return scimGroup{
		Schemas: []string{scimGroupSchema}, ID: group.ID, ExternalID: group.ExternalID,
		Display: group.DisplayName, Members: members,
		Meta: scimMeta{ResourceType: "Group", Created: group.CreatedAt,
			LastModified: group.UpdatedAt, Location: location},
	}
}

func (h *handlers) scimListGroups(w http.ResponseWriter, r *http.Request) {
	if !h.scimReady(w, r) {
		return
	}
	attribute, value, ok := parseSCIMFilter(r.URL.Query().Get("filter"))
	if !ok || (attribute != "" && attribute != "displayname" && attribute != "externalid" && attribute != "id") {
		scimError(w, http.StatusBadRequest, "supported group filters are displayName, externalId, and id with eq", "invalidFilter")
		return
	}
	groups, err := h.s.ListDirectoryGroups("scim")
	if err != nil {
		scimError(w, http.StatusInternalServerError, "list groups failed", "")
		return
	}
	resources := []scimGroup{}
	for _, group := range groups {
		resource := h.scimGroupResource(r, group)
		matches := attribute == "" || (attribute == "displayname" && resource.Display == value) ||
			(attribute == "externalid" && resource.ExternalID == value) || (attribute == "id" && resource.ID == value)
		if matches {
			resources = append(resources, resource)
		}
	}
	start, count := scimPagination(r, len(resources))
	page := paginate(resources, start, count)
	writeSCIM(w, http.StatusOK, map[string]any{
		"schemas": []string{scimListSchema}, "totalResults": len(resources),
		"startIndex": start, "itemsPerPage": len(page), "Resources": page,
	})
}

func memberValues(members []scimMember) []string {
	values := make([]string, 0, len(members))
	for _, member := range members {
		if value := strings.TrimSpace(member.Value); value != "" {
			values = append(values, value)
		}
	}
	return values
}

func (h *handlers) scimCreateGroup(w http.ResponseWriter, r *http.Request) {
	if !h.scimReady(w, r) {
		return
	}
	var input scimGroupInput
	if !decodeSCIM(w, r, &input) {
		return
	}
	group, err := h.s.CreateDirectoryGroup(input.Display, input.ExternalID, "scim", memberValues(input.Members))
	if err != nil {
		scimMutationError(w, err, "create group")
		return
	}
	resource := h.scimGroupResource(r, group)
	w.Header().Set("Location", resource.Meta.Location)
	writeSCIM(w, http.StatusCreated, resource)
}

func (h *handlers) scimGetGroup(w http.ResponseWriter, r *http.Request) {
	if !h.scimReady(w, r) {
		return
	}
	group, err := h.s.DirectoryGroupByID(r.PathValue("id"))
	if err != nil {
		scimError(w, http.StatusInternalServerError, "get group failed", "")
		return
	}
	if group == nil || group.Source != "scim" {
		scimError(w, http.StatusNotFound, "group not found", "")
		return
	}
	writeSCIM(w, http.StatusOK, h.scimGroupResource(r, group))
}

func (h *handlers) scimReplaceGroup(w http.ResponseWriter, r *http.Request) {
	if !h.scimReady(w, r) {
		return
	}
	var input scimGroupInput
	if !decodeSCIM(w, r, &input) {
		return
	}
	group, err := h.s.UpdateDirectoryGroup(r.PathValue("id"), input.Display, input.ExternalID, memberValues(input.Members))
	if err != nil {
		scimMutationError(w, err, "replace group")
		return
	}
	if group == nil || group.Source != "scim" {
		scimError(w, http.StatusNotFound, "group not found", "")
		return
	}
	writeSCIM(w, http.StatusOK, h.scimGroupResource(r, group))
}

var scimMemberPath = regexp.MustCompile(`(?i)^members\s*\[\s*value\s+eq\s+"([^"]+)"\s*\]$`)

func decodeSCIMMembers(raw json.RawMessage) ([]scimMember, error) {
	var members []scimMember
	if err := json.Unmarshal(raw, &members); err == nil {
		return members, nil
	}
	var object struct {
		Members []scimMember `json:"members"`
	}
	if err := json.Unmarshal(raw, &object); err != nil {
		return nil, err
	}
	return object.Members, nil
}

func (h *handlers) scimPatchGroup(w http.ResponseWriter, r *http.Request) {
	if !h.scimReady(w, r) {
		return
	}
	var patch scimPatchRequest
	if !decodeSCIM(w, r, &patch) {
		return
	}
	group, err := h.s.DirectoryGroupByID(r.PathValue("id"))
	if err != nil || group == nil || group.Source != "scim" {
		if group == nil {
			scimError(w, http.StatusNotFound, "group not found", "")
		} else {
			scimError(w, http.StatusInternalServerError, "get group failed", "")
		}
		return
	}
	displayName, externalID := group.DisplayName, group.ExternalID
	memberSet := map[string]struct{}{}
	for _, member := range group.Members {
		memberSet[member.ID] = struct{}{}
	}
	for _, operation := range patch.Operations {
		op, path := strings.ToLower(strings.TrimSpace(operation.Op)), strings.TrimSpace(operation.Path)
		switch {
		case strings.EqualFold(path, "displayName") && (op == "add" || op == "replace"):
			displayName, err = rawString(operation.Value)
		case strings.EqualFold(path, "externalId") && (op == "add" || op == "replace"):
			externalID, err = rawString(operation.Value)
		case strings.EqualFold(path, "members") && (op == "add" || op == "replace"):
			var members []scimMember
			members, err = decodeSCIMMembers(operation.Value)
			if err == nil && op == "replace" {
				memberSet = map[string]struct{}{}
			}
			for _, member := range members {
				if member.Value != "" {
					memberSet[member.Value] = struct{}{}
				}
			}
		case op == "remove" && strings.EqualFold(path, "members"):
			memberSet = map[string]struct{}{}
		case op == "remove" && scimMemberPath.MatchString(path):
			delete(memberSet, scimMemberPath.FindStringSubmatch(path)[1])
		default:
			scimError(w, http.StatusBadRequest, "unsupported group patch operation or path", "invalidPath")
			return
		}
		if err != nil {
			scimError(w, http.StatusBadRequest, "invalid group patch value", "invalidValue")
			return
		}
	}
	members := make([]string, 0, len(memberSet))
	for id := range memberSet {
		members = append(members, id)
	}
	sort.Strings(members)
	group, err = h.s.UpdateDirectoryGroup(group.ID, displayName, externalID, members)
	if err != nil {
		scimMutationError(w, err, "patch group")
		return
	}
	writeSCIM(w, http.StatusOK, h.scimGroupResource(r, group))
}

func (h *handlers) scimDeleteGroup(w http.ResponseWriter, r *http.Request) {
	if !h.scimReady(w, r) {
		return
	}
	group, err := h.s.DirectoryGroupByID(r.PathValue("id"))
	if err != nil {
		scimError(w, http.StatusInternalServerError, "get group failed", "")
		return
	}
	if group == nil || group.Source != "scim" {
		scimError(w, http.StatusNotFound, "group not found", "")
		return
	}
	if err := h.s.DeleteDirectoryGroup(group.ID); err != nil {
		scimMutationError(w, err, "delete group")
		return
	}
	writeSCIM(w, http.StatusNoContent, nil)
}

func (h *handlers) scimServiceProviderConfig(w http.ResponseWriter, r *http.Request) {
	if !h.scimReady(w, r) {
		return
	}
	writeSCIM(w, http.StatusOK, map[string]any{
		"schemas": []string{"urn:ietf:params:scim:schemas:core:2.0:ServiceProviderConfig"},
		"patch":   map[string]bool{"supported": true}, "bulk": map[string]any{"supported": false, "maxOperations": 0, "maxPayloadSize": 0},
		"filter": map[string]any{"supported": true, "maxResults": 200}, "changePassword": map[string]bool{"supported": false},
		"sort": map[string]bool{"supported": false}, "etag": map[string]bool{"supported": false},
		"authenticationSchemes": []map[string]any{{"type": "oauthbearertoken", "name": "Bearer token", "description": "NIMBUS_SCIM_TOKEN", "primary": true}},
	})
}

func (h *handlers) scimResourceTypes(w http.ResponseWriter, r *http.Request) {
	if !h.scimReady(w, r) {
		return
	}
	resources := []map[string]any{
		{"schemas": []string{"urn:ietf:params:scim:schemas:core:2.0:ResourceType"}, "id": "User", "name": "User", "endpoint": "/Users", "schema": scimUserSchema},
		{"schemas": []string{"urn:ietf:params:scim:schemas:core:2.0:ResourceType"}, "id": "Group", "name": "Group", "endpoint": "/Groups", "schema": scimGroupSchema},
	}
	writeSCIM(w, http.StatusOK, map[string]any{
		"schemas": []string{scimListSchema}, "totalResults": len(resources),
		"startIndex": 1, "itemsPerPage": len(resources), "Resources": resources,
	})
}

func scimSchemaDocuments() []map[string]any {
	return []map[string]any{
		{"schemas": []string{"urn:ietf:params:scim:schemas:core:2.0:Schema"}, "id": scimUserSchema, "name": "User", "description": "Nimbus SCIM user", "attributes": []map[string]any{
			{"name": "userName", "type": "string", "multiValued": false, "required": true, "uniqueness": "server"},
			{"name": "displayName", "type": "string", "multiValued": false}, {"name": "active", "type": "boolean", "multiValued": false},
		}},
		{"schemas": []string{"urn:ietf:params:scim:schemas:core:2.0:Schema"}, "id": scimGroupSchema, "name": "Group", "description": "Nimbus SCIM group", "attributes": []map[string]any{
			{"name": "displayName", "type": "string", "multiValued": false, "required": true, "uniqueness": "server"},
			{"name": "members", "type": "complex", "multiValued": true},
		}},
	}
}

func (h *handlers) scimSchemas(w http.ResponseWriter, r *http.Request) {
	if !h.scimReady(w, r) {
		return
	}
	resources := scimSchemaDocuments()
	writeSCIM(w, http.StatusOK, map[string]any{
		"schemas": []string{scimListSchema}, "totalResults": len(resources),
		"startIndex": 1, "itemsPerPage": len(resources), "Resources": resources,
	})
}

func (h *handlers) scimSchema(w http.ResponseWriter, r *http.Request) {
	if !h.scimReady(w, r) {
		return
	}
	id, _ := url.PathUnescape(r.PathValue("id"))
	for _, schema := range scimSchemaDocuments() {
		if schema["id"] == id {
			writeSCIM(w, http.StatusOK, schema)
			return
		}
	}
	scimError(w, http.StatusNotFound, "schema not found", "")
}
