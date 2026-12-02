package aws

// IAM emulation: AWS query protocol per SPEC §5. Users and roles (with
// inline/attached policies recorded), AWS XML shapes.

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
)

const iamXMLNS = "https://iam.amazonaws.com/doc/2010-05-08/"

type iamService struct{ svc }

func newIAM(d gateway.Deps) gateway.Service { return &iamService{svc{deps: d}} }

func (s *iamService) Provider() string { return "aws" }
func (s *iamService) Name() string     { return "iam" }

func (s *iamService) Migrations() []db.Migration {
	return []db.Migration{
		{
			Name: "aws/iam/001_init",
			SQL: `
CREATE TABLE IF NOT EXISTS aws_iam_users (
	workspace TEXT NOT NULL DEFAULT 'default',
	name TEXT NOT NULL,
	region TEXT NOT NULL DEFAULT '',
	attributes TEXT NOT NULL DEFAULT '{}',
	created_at TEXT,
	updated_at TEXT,
	PRIMARY KEY (workspace, name)
);
CREATE TABLE IF NOT EXISTS aws_iam_roles (
	workspace TEXT NOT NULL DEFAULT 'default',
	name TEXT NOT NULL,
	region TEXT NOT NULL DEFAULT '',
	attributes TEXT NOT NULL DEFAULT '{}',
	created_at TEXT,
	updated_at TEXT,
	PRIMARY KEY (workspace, name)
);`,
		},
		{
			Name: "aws/iam/002_groups",
			SQL: `
CREATE TABLE IF NOT EXISTS aws_iam_groups (
	workspace TEXT NOT NULL DEFAULT 'default',
	name TEXT NOT NULL,
	region TEXT NOT NULL DEFAULT '',
	attributes TEXT NOT NULL DEFAULT '{}',
	created_at TEXT,
	updated_at TEXT,
	PRIMARY KEY (workspace, name)
);`,
		},
	}
}

func (s *iamService) RegisterHTTP(mux *http.ServeMux) {
	mux.HandleFunc("/", s.serve)
}

func (s *iamService) serve(w http.ResponseWriter, r *http.Request) {
	form, err := parseForm(r)
	if err != nil {
		queryError(w, http.StatusBadRequest, "InvalidRequest", err.Error())
		return
	}
	switch form.Get("Action") {
	case "CreateUser":
		s.createUser(w, form)
	case "GetUser":
		s.getUser(w, form)
	case "ListUsers":
		s.listUsers(w, form)
	case "DeleteUser":
		s.deleteUser(w, form)
	case "TagUser":
		s.tagUser(w, form)
	case "UntagUser":
		s.untagUser(w, form)
	case "ListUserTags":
		s.listUserTags(w, form)
	case "CreateAccessKey":
		s.createAccessKey(w, form)
	case "DeleteAccessKey":
		s.deleteAccessKey(w, form)
	case "ListAccessKeys":
		s.listAccessKeys(w, form)
	case "CreateLoginProfile":
		s.createLoginProfile(w, form)
	case "GetLoginProfile":
		s.getLoginProfile(w, form)
	case "UpdateLoginProfile":
		s.updateLoginProfile(w, form)
	case "DeleteLoginProfile":
		s.deleteLoginProfile(w, form)
	case "PutUserPolicy":
		s.putUserPolicy(w, form)
	case "GetUserPolicy":
		s.getUserPolicy(w, form)
	case "DeleteUserPolicy":
		s.deleteUserPolicy(w, form)
	case "ListUserPolicies":
		s.listUserPolicies(w, form)
	case "AttachUserPolicy":
		s.attachUserPolicy(w, form)
	case "DetachUserPolicy":
		s.detachUserPolicy(w, form)
	case "ListAttachedUserPolicies":
		s.listAttachedUserPolicies(w, form)
	case "CreateGroup":
		s.createGroup(w, form)
	case "GetGroup":
		s.getGroup(w, form)
	case "ListGroups":
		s.listGroups(w, form)
	case "DeleteGroup":
		s.deleteGroup(w, form)
	case "AddUserToGroup":
		s.addUserToGroup(w, form)
	case "RemoveUserFromGroup":
		s.removeUserFromGroup(w, form)
	case "ListGroupsForUser":
		s.listGroupsForUser(w, form)
	case "AttachGroupPolicy":
		s.attachGroupPolicy(w, form)
	case "DetachGroupPolicy":
		s.detachGroupPolicy(w, form)
	case "ListAttachedGroupPolicies":
		s.listAttachedGroupPolicies(w, form)
	case "PutGroupPolicy":
		s.putGroupPolicy(w, form)
	case "GetGroupPolicy":
		s.getGroupPolicy(w, form)
	case "DeleteGroupPolicy":
		s.deleteGroupPolicy(w, form)
	case "ListGroupPolicies":
		s.listGroupPolicies(w, form)
	case "CreateRole":
		s.createRole(w, form)
	case "GetRole":
		s.getRole(w, form)
	case "ListRoles":
		s.listRoles(w, form)
	case "DeleteRole":
		s.deleteRole(w, form)
	case "PutRolePolicy":
		s.putRolePolicy(w, form)
	case "AttachRolePolicy":
		s.attachRolePolicy(w, form)
	case "DetachRolePolicy":
		s.detachRolePolicy(w, form)
	case "ListAttachedRolePolicies":
		s.listAttachedRolePolicies(w, form)
	case "TagRole":
		s.tagRole(w, form)
	case "UntagRole":
		s.untagRole(w, form)
	case "ListRoleTags":
		s.listRoleTags(w, form)
	default:
		queryError(w, http.StatusBadRequest, "InvalidAction", "unknown or unsupported action: "+form.Get("Action"))
	}
}

func (s *iamService) userAttrs(form url.Values, name string) map[string]any {
	row, _ := s.getPrimary(formContext(form), "aws_iam_users", name)
	if row == nil {
		return nil
	}
	a := map[string]any{}
	unmarshalJSON(row.Attributes, &a)
	if _, ok := a["UserName"]; !ok {
		a["UserName"] = name
		a["Arn"] = arn("iam", "", "user/"+name)
		a["UserId"] = "AIDA" + randHex(8)
		a["Path"] = "/"
		a["CreateDate"] = row.CreatedAt
	}
	return a
}

func (s *iamService) createUser(w http.ResponseWriter, form url.Values) {
	name := form.Get("UserName")
	if name == "" {
		queryError(w, http.StatusBadRequest, "MissingParameter", "UserName is required")
		return
	}
	if s.userAttrs(form, name) != nil {
		queryError(w, http.StatusConflict, "EntityAlreadyExists", "User already exists: "+name)
		return
	}
	path := form.Get("Path")
	if path == "" {
		path = "/"
	}
	attrs := map[string]any{
		"UserName":   name,
		"Arn":        arn("iam", "", "user"+path+name),
		"UserId":     "AIDA" + strings.ToUpper(randHex(8)),
		"Path":       path,
		"CreateDate": s.nowTS(formContext(form)),
	}
	aj, _ := marshalJSON(attrs)
	if err := s.putPrimary(formContext(form), "aws_iam_users", name, "", aj, nil, nil); err != nil {
		queryError(w, http.StatusInternalServerError, "ServiceFailure", err.Error())
		return
	}
	s.register(formContext(form), "iam", "user", name, "", attrs)
	queryResponse(w, "CreateUser", iamXMLNS, "<CreateUserResult>"+userXML(attrs)+"</CreateUserResult>")
}

func userXML(a map[string]any) string {
	return fmt.Sprintf(`<User><Path>%s</Path><UserName>%s</UserName><UserId>%s</UserId><Arn>%s</Arn><CreateDate>%s</CreateDate></User>`,
		xmlEsc(fmt.Sprint(a["Path"])), xmlEsc(fmt.Sprint(a["UserName"])), xmlEsc(fmt.Sprint(a["UserId"])),
		xmlEsc(fmt.Sprint(a["Arn"])), xmlEsc(fmt.Sprint(a["CreateDate"])))
}

func (s *iamService) getUser(w http.ResponseWriter, form url.Values) {
	name := form.Get("UserName")
	a := s.userAttrs(form, name)
	if a == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The user with name "+name+" cannot be found.")
		return
	}
	queryResponse(w, "GetUser", iamXMLNS, "<GetUserResult>"+userXML(a)+"</GetUserResult>")
}

func (s *iamService) listUsers(w http.ResponseWriter, form url.Values) {
	rows, err := s.listPrimary(formContext(form), "aws_iam_users")
	if err != nil {
		queryError(w, http.StatusInternalServerError, "ServiceFailure", err.Error())
		return
	}
	var b strings.Builder
	b.WriteString(`<ListUsersResult><Users>`)
	for _, row := range rows {
		if a := s.userAttrs(form, row.Name); a != nil {
			b.WriteString(userXML(a))
		}
	}
	b.WriteString(`</Users><IsTruncated>false</IsTruncated></ListUsersResult>`)
	queryResponse(w, "ListUsers", iamXMLNS, b.String())
}

func (s *iamService) deleteUser(w http.ResponseWriter, form url.Values) {
	name := form.Get("UserName")
	if s.userAttrs(form, name) == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The user with name "+name+" cannot be found.")
		return
	}
	s.deletePrimary(formContext(form), "aws_iam_users", name)
	s.deregister(formContext(form), "iam", "user", name)
	queryResponse(w, "DeleteUser", iamXMLNS, "")
}

func (s *iamService) roleAttrs(form url.Values, name string) map[string]any {
	row, _ := s.getPrimary(formContext(form), "aws_iam_roles", name)
	if row == nil {
		return nil
	}
	a := map[string]any{}
	unmarshalJSON(row.Attributes, &a)
	if _, ok := a["RoleName"]; !ok {
		a["RoleName"] = name
		a["Arn"] = arn("iam", "", "role/"+name)
		a["RoleId"] = "AROA" + strings.ToUpper(randHex(8))
		a["Path"] = "/"
		a["CreateDate"] = row.CreatedAt
	}
	return a
}

func (s *iamService) createRole(w http.ResponseWriter, form url.Values) {
	name := form.Get("RoleName")
	if name == "" {
		queryError(w, http.StatusBadRequest, "MissingParameter", "RoleName is required")
		return
	}
	if s.roleAttrs(form, name) != nil {
		queryError(w, http.StatusConflict, "EntityAlreadyExists", "Role already exists: "+name)
		return
	}
	path := form.Get("Path")
	if path == "" {
		path = "/"
	}
	attrs := map[string]any{
		"RoleName":                  name,
		"Arn":                       arn("iam", "", "role"+path+name),
		"RoleId":                    "AROA" + strings.ToUpper(randHex(8)),
		"Path":                      path,
		"CreateDate":                s.nowTS(formContext(form)),
		"AssumeRolePolicyDocument":  form.Get("AssumeRolePolicyDocument"),
		"Description":               form.Get("Description"),
		"MaxSessionDuration":        3600,
		"AttachedManagedPolicyArns": []string{},
		"InlinePolicies":            map[string]string{},
	}
	aj, _ := marshalJSON(attrs)
	if err := s.putPrimary(formContext(form), "aws_iam_roles", name, "", aj, nil, nil); err != nil {
		queryError(w, http.StatusInternalServerError, "ServiceFailure", err.Error())
		return
	}
	s.register(formContext(form), "iam", "role", name, "", attrs)
	queryResponse(w, "CreateRole", iamXMLNS, "<CreateRoleResult>"+roleXML(attrs)+"</CreateRoleResult>")
}

func roleXML(a map[string]any) string {
	return fmt.Sprintf(`<Role><Path>%s</Path><RoleName>%s</RoleName><RoleId>%s</RoleId><Arn>%s</Arn><CreateDate>%s</CreateDate><AssumeRolePolicyDocument>%s</AssumeRolePolicyDocument><Description>%s</Description><MaxSessionDuration>%v</MaxSessionDuration></Role>`,
		xmlEsc(fmt.Sprint(a["Path"])), xmlEsc(fmt.Sprint(a["RoleName"])), xmlEsc(fmt.Sprint(a["RoleId"])),
		xmlEsc(fmt.Sprint(a["Arn"])), xmlEsc(fmt.Sprint(a["CreateDate"])),
		xmlEsc(fmt.Sprint(a["AssumeRolePolicyDocument"])), xmlEsc(fmt.Sprint(a["Description"])),
		a["MaxSessionDuration"])
}

func (s *iamService) getRole(w http.ResponseWriter, form url.Values) {
	name := form.Get("RoleName")
	a := s.roleAttrs(form, name)
	if a == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The role with name "+name+" cannot be found.")
		return
	}
	queryResponse(w, "GetRole", iamXMLNS, "<GetRoleResult>"+roleXML(a)+"</GetRoleResult>")
}

func (s *iamService) listRoles(w http.ResponseWriter, form url.Values) {
	rows, err := s.listPrimary(formContext(form), "aws_iam_roles")
	if err != nil {
		queryError(w, http.StatusInternalServerError, "ServiceFailure", err.Error())
		return
	}
	var b strings.Builder
	b.WriteString(`<ListRolesResult><Roles>`)
	for _, row := range rows {
		if a := s.roleAttrs(form, row.Name); a != nil {
			b.WriteString(roleXML(a))
		}
	}
	b.WriteString(`</Roles><IsTruncated>false</IsTruncated></ListRolesResult>`)
	queryResponse(w, "ListRoles", iamXMLNS, b.String())
}

func (s *iamService) deleteRole(w http.ResponseWriter, form url.Values) {
	name := form.Get("RoleName")
	if s.roleAttrs(form, name) == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The role with name "+name+" cannot be found.")
		return
	}
	s.deletePrimary(formContext(form), "aws_iam_roles", name)
	s.deregister(formContext(form), "iam", "role", name)
	queryResponse(w, "DeleteRole", iamXMLNS, "")
}

func (s *iamService) putRolePolicy(w http.ResponseWriter, form url.Values) {
	name := form.Get("RoleName")
	if s.roleAttrs(form, name) == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The role with name "+name+" cannot be found.")
		return
	}
	policyName, doc := form.Get("PolicyName"), form.Get("PolicyDocument")
	s.updateAttrs(formContext(form), "aws_iam_roles", name, func(a map[string]any) {
		inline, _ := a["InlinePolicies"].(map[string]any)
		if inline == nil {
			inline = map[string]any{}
		}
		inline[policyName] = doc
		a["InlinePolicies"] = inline
	})
	queryResponse(w, "PutRolePolicy", iamXMLNS, "")
}

func (s *iamService) attachRolePolicy(w http.ResponseWriter, form url.Values) {
	name := form.Get("RoleName")
	if s.roleAttrs(form, name) == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The role with name "+name+" cannot be found.")
		return
	}
	policyARN := form.Get("PolicyArn")
	s.updateAttrs(formContext(form), "aws_iam_roles", name, func(a map[string]any) {
		attached, _ := a["AttachedManagedPolicyArns"].([]any)
		attached = append(attached, policyARN)
		a["AttachedManagedPolicyArns"] = attached
	})
	queryResponse(w, "AttachRolePolicy", iamXMLNS, "")
}

func (s *iamService) detachRolePolicy(w http.ResponseWriter, form url.Values) {
	name := form.Get("RoleName")
	if s.roleAttrs(form, name) == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The role with name "+name+" cannot be found.")
		return
	}
	policyARN := form.Get("PolicyArn")
	s.updateAttrs(formContext(form), "aws_iam_roles", name, func(a map[string]any) {
		attached, _ := a["AttachedManagedPolicyArns"].([]any)
		var next []any
		for _, v := range attached {
			if fmt.Sprint(v) != policyARN {
				next = append(next, v)
			}
		}
		a["AttachedManagedPolicyArns"] = next
	})
	queryResponse(w, "DetachRolePolicy", iamXMLNS, "")
}

func (s *iamService) listAttachedRolePolicies(w http.ResponseWriter, form url.Values) {
	name := form.Get("RoleName")
	attrs := s.roleAttrs(form, name)
	if attrs == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The role with name "+name+" cannot be found.")
		return
	}
	attached, _ := attrs["AttachedManagedPolicyArns"].([]any)
	var b strings.Builder
	b.WriteString("<ListAttachedRolePoliciesResult><AttachedPolicies>")
	for _, p := range attached {
		arnStr := fmt.Sprint(p)
		pname := arnStr
		if idx := strings.LastIndex(arnStr, "/"); idx >= 0 {
			pname = arnStr[idx+1:]
		}
		fmt.Fprintf(&b, "<member><PolicyName>%s</PolicyName><PolicyArn>%s</PolicyArn></member>",
			xmlEsc(pname), xmlEsc(arnStr))
	}
	b.WriteString("</AttachedPolicies><IsTruncated>false</IsTruncated></ListAttachedRolePoliciesResult>")
	queryResponse(w, "ListAttachedRolePolicies", iamXMLNS, b.String())
}

func (s *iamService) tagRole(w http.ResponseWriter, form url.Values) {
	name := form.Get("RoleName")
	if s.roleAttrs(form, name) == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The role with name "+name+" cannot be found.")
		return
	}
	tags := parseIAMTags(form)
	s.updateAttrs(formContext(form), "aws_iam_roles", name, func(a map[string]any) {
		t, _ := a["Tags"].(map[string]any)
		if t == nil {
			t = map[string]any{}
		}
		for k, v := range tags {
			t[k] = v
		}
		a["Tags"] = t
	})
	queryResponse(w, "TagRole", iamXMLNS, "")
}

func (s *iamService) untagRole(w http.ResponseWriter, form url.Values) {
	name := form.Get("RoleName")
	if s.roleAttrs(form, name) == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The role with name "+name+" cannot be found.")
		return
	}
	keys := parseIAMTagKeys(form)
	s.updateAttrs(formContext(form), "aws_iam_roles", name, func(a map[string]any) {
		t, _ := a["Tags"].(map[string]any)
		if t != nil {
			for _, k := range keys {
				delete(t, k)
			}
			a["Tags"] = t
		}
	})
	queryResponse(w, "UntagRole", iamXMLNS, "")
}

func (s *iamService) listRoleTags(w http.ResponseWriter, form url.Values) {
	name := form.Get("RoleName")
	attrs := s.roleAttrs(form, name)
	if attrs == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The role with name "+name+" cannot be found.")
		return
	}
	tags, _ := attrs["Tags"].(map[string]any)
	var b strings.Builder
	b.WriteString("<ListRoleTagsResult><Tags>")
	for k, v := range tags {
		fmt.Fprintf(&b, "<member><Key>%s</Key><Value>%s</Value></member>", xmlEsc(k), xmlEsc(fmt.Sprint(v)))
	}
	b.WriteString("</Tags><IsTruncated>false</IsTruncated></ListRoleTagsResult>")
	queryResponse(w, "ListRoleTags", iamXMLNS, b.String())
}

// --- IAM User policies, tags, access keys, login profile ---

func (s *iamService) tagUser(w http.ResponseWriter, form url.Values) {
	name := form.Get("UserName")
	if s.userAttrs(form, name) == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The user with name "+name+" cannot be found.")
		return
	}
	tags := parseIAMTags(form)
	s.updateAttrs(formContext(form), "aws_iam_users", name, func(a map[string]any) {
		t, _ := a["Tags"].(map[string]any)
		if t == nil {
			t = map[string]any{}
		}
		for k, v := range tags {
			t[k] = v
		}
		a["Tags"] = t
	})
	queryResponse(w, "TagUser", iamXMLNS, "")
}

func (s *iamService) untagUser(w http.ResponseWriter, form url.Values) {
	name := form.Get("UserName")
	if s.userAttrs(form, name) == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The user with name "+name+" cannot be found.")
		return
	}
	keys := parseIAMTagKeys(form)
	s.updateAttrs(formContext(form), "aws_iam_users", name, func(a map[string]any) {
		t, _ := a["Tags"].(map[string]any)
		if t != nil {
			for _, k := range keys {
				delete(t, k)
			}
			a["Tags"] = t
		}
	})
	queryResponse(w, "UntagUser", iamXMLNS, "")
}

func (s *iamService) listUserTags(w http.ResponseWriter, form url.Values) {
	name := form.Get("UserName")
	attrs := s.userAttrs(form, name)
	if attrs == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The user with name "+name+" cannot be found.")
		return
	}
	tags, _ := attrs["Tags"].(map[string]any)
	var b strings.Builder
	b.WriteString("<ListUserTagsResult><Tags>")
	for k, v := range tags {
		fmt.Fprintf(&b, "<member><Key>%s</Key><Value>%s</Value></member>", xmlEsc(k), xmlEsc(fmt.Sprint(v)))
	}
	b.WriteString("</Tags><IsTruncated>false</IsTruncated></ListUserTagsResult>")
	queryResponse(w, "ListUserTags", iamXMLNS, b.String())
}

func (s *iamService) createAccessKey(w http.ResponseWriter, form url.Values) {
	name := form.Get("UserName")
	attrs := s.userAttrs(form, name)
	if attrs == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The user with name "+name+" cannot be found.")
		return
	}
	akID := "AKIA" + strings.ToUpper(randHex(8))
	secret := randHex(20)
	s.updateAttrs(formContext(form), "aws_iam_users", name, func(a map[string]any) {
		keys, _ := a["AccessKeys"].(map[string]any)
		if keys == nil {
			keys = map[string]any{}
		}
		keys[akID] = map[string]any{
			"AccessKeyId":     akID,
			"SecretAccessKey": secret,
			"Status":          "Active",
			"CreateDate":      s.nowTS(formContext(form)),
		}
		a["AccessKeys"] = keys
	})
	queryResponse(w, "CreateAccessKey", iamXMLNS, fmt.Sprintf(`<CreateAccessKeyResult><AccessKey><UserName>%s</UserName><AccessKeyId>%s</AccessKeyId><Status>Active</Status><SecretAccessKey>%s</SecretAccessKey><CreateDate>%s</CreateDate></AccessKey></CreateAccessKeyResult>`,
		xmlEsc(name), xmlEsc(akID), xmlEsc(secret), xmlEsc(s.nowTS(formContext(form)))))
}

func (s *iamService) deleteAccessKey(w http.ResponseWriter, form url.Values) {
	name := form.Get("UserName")
	akID := form.Get("AccessKeyId")
	s.updateAttrs(formContext(form), "aws_iam_users", name, func(a map[string]any) {
		keys, _ := a["AccessKeys"].(map[string]any)
		if keys != nil {
			delete(keys, akID)
			a["AccessKeys"] = keys
		}
	})
	queryResponse(w, "DeleteAccessKey", iamXMLNS, "")
}

func (s *iamService) listAccessKeys(w http.ResponseWriter, form url.Values) {
	name := form.Get("UserName")
	attrs := s.userAttrs(form, name)
	if attrs == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The user with name "+name+" cannot be found.")
		return
	}
	keys, _ := attrs["AccessKeys"].(map[string]any)
	var b strings.Builder
	fmt.Fprintf(&b, "<ListAccessKeysResult><UserName>%s</UserName><AccessKeyMetadata>", xmlEsc(name))
	for akID, v := range keys {
		item, _ := v.(map[string]any)
		status := "Active"
		if item != nil && fmt.Sprint(item["Status"]) != "" {
			status = fmt.Sprint(item["Status"])
		}
		createDate := s.nowTS(formContext(form))
		if item != nil && fmt.Sprint(item["CreateDate"]) != "" {
			createDate = fmt.Sprint(item["CreateDate"])
		}
		fmt.Fprintf(&b, "<member><UserName>%s</UserName><AccessKeyId>%s</AccessKeyId><Status>%s</Status><CreateDate>%s</CreateDate></member>",
			xmlEsc(name), xmlEsc(akID), xmlEsc(status), xmlEsc(createDate))
	}
	b.WriteString("</AccessKeyMetadata><IsTruncated>false</IsTruncated></ListAccessKeysResult>")
	queryResponse(w, "ListAccessKeys", iamXMLNS, b.String())
}

func (s *iamService) createLoginProfile(w http.ResponseWriter, form url.Values) {
	name := form.Get("UserName")
	attrs := s.userAttrs(form, name)
	if attrs == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The user with name "+name+" cannot be found.")
		return
	}
	if lp, _ := attrs["LoginProfile"].(map[string]any); lp != nil {
		queryError(w, http.StatusConflict, "EntityAlreadyExists", "Login profile for user "+name+" already exists.")
		return
	}
	pwr := form.Get("PasswordResetRequired") == "true"
	lp := map[string]any{
		"UserName":              name,
		"CreateDate":            s.nowTS(formContext(form)),
		"PasswordResetRequired": pwr,
	}
	s.updateAttrs(formContext(form), "aws_iam_users", name, func(a map[string]any) {
		a["LoginProfile"] = lp
	})
	queryResponse(w, "CreateLoginProfile", iamXMLNS, fmt.Sprintf(`<CreateLoginProfileResult><LoginProfile><UserName>%s</UserName><CreateDate>%s</CreateDate><PasswordResetRequired>%v</PasswordResetRequired></LoginProfile></CreateLoginProfileResult>`,
		xmlEsc(name), xmlEsc(fmt.Sprint(lp["CreateDate"])), pwr))
}

func (s *iamService) getLoginProfile(w http.ResponseWriter, form url.Values) {
	name := form.Get("UserName")
	attrs := s.userAttrs(form, name)
	if attrs == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The user with name "+name+" cannot be found.")
		return
	}
	lp, _ := attrs["LoginProfile"].(map[string]any)
	if lp == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "Login profile for user "+name+" cannot be found.")
		return
	}
	pwr, _ := lp["PasswordResetRequired"].(bool)
	queryResponse(w, "GetLoginProfile", iamXMLNS, fmt.Sprintf(`<GetLoginProfileResult><LoginProfile><UserName>%s</UserName><CreateDate>%s</CreateDate><PasswordResetRequired>%v</PasswordResetRequired></LoginProfile></GetLoginProfileResult>`,
		xmlEsc(name), xmlEsc(fmt.Sprint(lp["CreateDate"])), pwr))
}

func (s *iamService) updateLoginProfile(w http.ResponseWriter, form url.Values) {
	name := form.Get("UserName")
	attrs := s.userAttrs(form, name)
	if attrs == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The user with name "+name+" cannot be found.")
		return
	}
	lp, _ := attrs["LoginProfile"].(map[string]any)
	if lp == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "Login profile for user "+name+" cannot be found.")
		return
	}
	if pwrStr := form.Get("PasswordResetRequired"); pwrStr != "" {
		lp["PasswordResetRequired"] = pwrStr == "true"
	}
	s.updateAttrs(formContext(form), "aws_iam_users", name, func(a map[string]any) {
		a["LoginProfile"] = lp
	})
	queryResponse(w, "UpdateLoginProfile", iamXMLNS, "")
}

func (s *iamService) deleteLoginProfile(w http.ResponseWriter, form url.Values) {
	name := form.Get("UserName")
	attrs := s.userAttrs(form, name)
	if attrs == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The user with name "+name+" cannot be found.")
		return
	}
	s.updateAttrs(formContext(form), "aws_iam_users", name, func(a map[string]any) {
		delete(a, "LoginProfile")
	})
	queryResponse(w, "DeleteLoginProfile", iamXMLNS, "")
}

func (s *iamService) putUserPolicy(w http.ResponseWriter, form url.Values) {
	name := form.Get("UserName")
	if s.userAttrs(form, name) == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The user with name "+name+" cannot be found.")
		return
	}
	policyName, doc := form.Get("PolicyName"), form.Get("PolicyDocument")
	s.updateAttrs(formContext(form), "aws_iam_users", name, func(a map[string]any) {
		inline, _ := a["InlinePolicies"].(map[string]any)
		if inline == nil {
			inline = map[string]any{}
		}
		inline[policyName] = doc
		a["InlinePolicies"] = inline
	})
	queryResponse(w, "PutUserPolicy", iamXMLNS, "")
}

func (s *iamService) getUserPolicy(w http.ResponseWriter, form url.Values) {
	name := form.Get("UserName")
	policyName := form.Get("PolicyName")
	attrs := s.userAttrs(form, name)
	if attrs == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The user with name "+name+" cannot be found.")
		return
	}
	inline, _ := attrs["InlinePolicies"].(map[string]any)
	doc := fmt.Sprint(inline[policyName])
	if inline == nil || doc == "" || doc == "<nil>" {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The user policy with name "+policyName+" cannot be found.")
		return
	}
	queryResponse(w, "GetUserPolicy", iamXMLNS, fmt.Sprintf(`<GetUserPolicyResult><UserName>%s</UserName><PolicyName>%s</PolicyName><PolicyDocument>%s</PolicyDocument></GetUserPolicyResult>`,
		xmlEsc(name), xmlEsc(policyName), xmlEsc(doc)))
}

func (s *iamService) deleteUserPolicy(w http.ResponseWriter, form url.Values) {
	name := form.Get("UserName")
	policyName := form.Get("PolicyName")
	if s.userAttrs(form, name) == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The user with name "+name+" cannot be found.")
		return
	}
	s.updateAttrs(formContext(form), "aws_iam_users", name, func(a map[string]any) {
		inline, _ := a["InlinePolicies"].(map[string]any)
		if inline != nil {
			delete(inline, policyName)
			a["InlinePolicies"] = inline
		}
	})
	queryResponse(w, "DeleteUserPolicy", iamXMLNS, "")
}

func (s *iamService) listUserPolicies(w http.ResponseWriter, form url.Values) {
	name := form.Get("UserName")
	attrs := s.userAttrs(form, name)
	if attrs == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The user with name "+name+" cannot be found.")
		return
	}
	inline, _ := attrs["InlinePolicies"].(map[string]any)
	var b strings.Builder
	b.WriteString("<ListUserPoliciesResult><PolicyNames>")
	for pname := range inline {
		fmt.Fprintf(&b, "<member>%s</member>", xmlEsc(pname))
	}
	b.WriteString("</PolicyNames><IsTruncated>false</IsTruncated></ListUserPoliciesResult>")
	queryResponse(w, "ListUserPolicies", iamXMLNS, b.String())
}

func (s *iamService) attachUserPolicy(w http.ResponseWriter, form url.Values) {
	name := form.Get("UserName")
	if s.userAttrs(form, name) == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The user with name "+name+" cannot be found.")
		return
	}
	policyARN := form.Get("PolicyArn")
	s.updateAttrs(formContext(form), "aws_iam_users", name, func(a map[string]any) {
		attached, _ := a["AttachedManagedPolicyArns"].([]any)
		attached = append(attached, policyARN)
		a["AttachedManagedPolicyArns"] = attached
	})
	queryResponse(w, "AttachUserPolicy", iamXMLNS, "")
}

func (s *iamService) detachUserPolicy(w http.ResponseWriter, form url.Values) {
	name := form.Get("UserName")
	if s.userAttrs(form, name) == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The user with name "+name+" cannot be found.")
		return
	}
	policyARN := form.Get("PolicyArn")
	s.updateAttrs(formContext(form), "aws_iam_users", name, func(a map[string]any) {
		attached, _ := a["AttachedManagedPolicyArns"].([]any)
		var next []any
		for _, v := range attached {
			if fmt.Sprint(v) != policyARN {
				next = append(next, v)
			}
		}
		a["AttachedManagedPolicyArns"] = next
	})
	queryResponse(w, "DetachUserPolicy", iamXMLNS, "")
}

func (s *iamService) listAttachedUserPolicies(w http.ResponseWriter, form url.Values) {
	name := form.Get("UserName")
	attrs := s.userAttrs(form, name)
	if attrs == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The user with name "+name+" cannot be found.")
		return
	}
	attached, _ := attrs["AttachedManagedPolicyArns"].([]any)
	var b strings.Builder
	b.WriteString("<ListAttachedUserPoliciesResult><AttachedPolicies>")
	for _, p := range attached {
		arnStr := fmt.Sprint(p)
		pname := arnStr
		if idx := strings.LastIndex(arnStr, "/"); idx >= 0 {
			pname = arnStr[idx+1:]
		}
		fmt.Fprintf(&b, "<member><PolicyName>%s</PolicyName><PolicyArn>%s</PolicyArn></member>",
			xmlEsc(pname), xmlEsc(arnStr))
	}
	b.WriteString("</AttachedPolicies><IsTruncated>false</IsTruncated></ListAttachedUserPoliciesResult>")
	queryResponse(w, "ListAttachedUserPolicies", iamXMLNS, b.String())
}

// --- IAM Groups ---

func (s *iamService) groupAttrs(form url.Values, name string) map[string]any {
	row, _ := s.getPrimary(formContext(form), "aws_iam_groups", name)
	if row == nil {
		return nil
	}
	a := map[string]any{}
	unmarshalJSON(row.Attributes, &a)
	if _, ok := a["GroupName"]; !ok {
		a["GroupName"] = name
		a["Arn"] = arn("iam", "", "group/"+name)
		a["GroupId"] = "AGPA" + randHex(8)
		a["Path"] = "/"
		a["CreateDate"] = row.CreatedAt
	}
	return a
}

func (s *iamService) createGroup(w http.ResponseWriter, form url.Values) {
	name := form.Get("GroupName")
	if name == "" {
		queryError(w, http.StatusBadRequest, "MissingParameter", "GroupName is required")
		return
	}
	if s.groupAttrs(form, name) != nil {
		queryError(w, http.StatusConflict, "EntityAlreadyExists", "Group already exists: "+name)
		return
	}
	path := form.Get("Path")
	if path == "" {
		path = "/"
	}
	attrs := map[string]any{
		"GroupName":                 name,
		"Arn":                       arn("iam", "", "group"+path+name),
		"GroupId":                   "AGPA" + strings.ToUpper(randHex(8)),
		"Path":                      path,
		"CreateDate":                s.nowTS(formContext(form)),
		"Users":                     []string{},
		"AttachedManagedPolicyArns": []string{},
		"InlinePolicies":            map[string]string{},
	}
	aj, _ := marshalJSON(attrs)
	if err := s.putPrimary(formContext(form), "aws_iam_groups", name, "", aj, nil, nil); err != nil {
		queryError(w, http.StatusInternalServerError, "ServiceFailure", err.Error())
		return
	}
	s.register(formContext(form), "iam", "group", name, "", attrs)
	queryResponse(w, "CreateGroup", iamXMLNS, "<CreateGroupResult>"+groupXML(attrs)+"</CreateGroupResult>")
}

func groupXML(a map[string]any) string {
	return fmt.Sprintf(`<Group><Path>%s</Path><GroupName>%s</GroupName><GroupId>%s</GroupId><Arn>%s</Arn><CreateDate>%s</CreateDate></Group>`,
		xmlEsc(fmt.Sprint(a["Path"])), xmlEsc(fmt.Sprint(a["GroupName"])), xmlEsc(fmt.Sprint(a["GroupId"])),
		xmlEsc(fmt.Sprint(a["Arn"])), xmlEsc(fmt.Sprint(a["CreateDate"])))
}

func (s *iamService) getGroup(w http.ResponseWriter, form url.Values) {
	name := form.Get("GroupName")
	a := s.groupAttrs(form, name)
	if a == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The group with name "+name+" cannot be found.")
		return
	}
	users, _ := a["Users"].([]any)
	var b strings.Builder
	b.WriteString("<GetGroupResult>")
	b.WriteString(groupXML(a))
	b.WriteString("<Users>")
	for _, u := range users {
		uname := fmt.Sprint(u)
		if uAttrs := s.userAttrs(form, uname); uAttrs != nil {
			fmt.Fprintf(&b, "<member>%s</member>", userXML(uAttrs))
		}
	}
	b.WriteString("</Users><IsTruncated>false</IsTruncated></GetGroupResult>")
	queryResponse(w, "GetGroup", iamXMLNS, b.String())
}

func (s *iamService) listGroups(w http.ResponseWriter, form url.Values) {
	rows, err := s.listPrimary(formContext(form), "aws_iam_groups")
	if err != nil {
		queryError(w, http.StatusInternalServerError, "ServiceFailure", err.Error())
		return
	}
	var b strings.Builder
	b.WriteString(`<ListGroupsResult><Groups>`)
	for _, row := range rows {
		if a := s.groupAttrs(form, row.Name); a != nil {
			fmt.Fprintf(&b, "<member>%s</member>", groupXML(a))
		}
	}
	b.WriteString(`</Groups><IsTruncated>false</IsTruncated></ListGroupsResult>`)
	queryResponse(w, "ListGroups", iamXMLNS, b.String())
}

func (s *iamService) deleteGroup(w http.ResponseWriter, form url.Values) {
	name := form.Get("GroupName")
	if s.groupAttrs(form, name) == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The group with name "+name+" cannot be found.")
		return
	}
	s.deletePrimary(formContext(form), "aws_iam_groups", name)
	s.deregister(formContext(form), "iam", "group", name)
	queryResponse(w, "DeleteGroup", iamXMLNS, "")
}

func (s *iamService) addUserToGroup(w http.ResponseWriter, form url.Values) {
	groupName := form.Get("GroupName")
	userName := form.Get("UserName")
	if s.groupAttrs(form, groupName) == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The group with name "+groupName+" cannot be found.")
		return
	}
	if s.userAttrs(form, userName) == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The user with name "+userName+" cannot be found.")
		return
	}
	s.updateAttrs(formContext(form), "aws_iam_groups", groupName, func(a map[string]any) {
		users, _ := a["Users"].([]any)
		for _, u := range users {
			if fmt.Sprint(u) == userName {
				return
			}
		}
		a["Users"] = append(users, userName)
	})
	queryResponse(w, "AddUserToGroup", iamXMLNS, "")
}

func (s *iamService) removeUserFromGroup(w http.ResponseWriter, form url.Values) {
	groupName := form.Get("GroupName")
	userName := form.Get("UserName")
	if s.groupAttrs(form, groupName) == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The group with name "+groupName+" cannot be found.")
		return
	}
	s.updateAttrs(formContext(form), "aws_iam_groups", groupName, func(a map[string]any) {
		users, _ := a["Users"].([]any)
		var next []any
		for _, u := range users {
			if fmt.Sprint(u) != userName {
				next = append(next, u)
			}
		}
		a["Users"] = next
	})
	queryResponse(w, "RemoveUserFromGroup", iamXMLNS, "")
}

func (s *iamService) listGroupsForUser(w http.ResponseWriter, form url.Values) {
	userName := form.Get("UserName")
	if s.userAttrs(form, userName) == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The user with name "+userName+" cannot be found.")
		return
	}
	rows, _ := s.listPrimary(formContext(form), "aws_iam_groups")
	var b strings.Builder
	b.WriteString("<ListGroupsForUserResult><Groups>")
	for _, row := range rows {
		a := s.groupAttrs(form, row.Name)
		if a == nil {
			continue
		}
		users, _ := a["Users"].([]any)
		for _, u := range users {
			if fmt.Sprint(u) == userName {
				fmt.Fprintf(&b, "<member>%s</member>", groupXML(a))
				break
			}
		}
	}
	b.WriteString("</Groups><IsTruncated>false</IsTruncated></ListGroupsForUserResult>")
	queryResponse(w, "ListGroupsForUser", iamXMLNS, b.String())
}

func (s *iamService) attachGroupPolicy(w http.ResponseWriter, form url.Values) {
	groupName := form.Get("GroupName")
	if s.groupAttrs(form, groupName) == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The group with name "+groupName+" cannot be found.")
		return
	}
	policyARN := form.Get("PolicyArn")
	s.updateAttrs(formContext(form), "aws_iam_groups", groupName, func(a map[string]any) {
		attached, _ := a["AttachedManagedPolicyArns"].([]any)
		attached = append(attached, policyARN)
		a["AttachedManagedPolicyArns"] = attached
	})
	queryResponse(w, "AttachGroupPolicy", iamXMLNS, "")
}

func (s *iamService) detachGroupPolicy(w http.ResponseWriter, form url.Values) {
	groupName := form.Get("GroupName")
	if s.groupAttrs(form, groupName) == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The group with name "+groupName+" cannot be found.")
		return
	}
	policyARN := form.Get("PolicyArn")
	s.updateAttrs(formContext(form), "aws_iam_groups", groupName, func(a map[string]any) {
		attached, _ := a["AttachedManagedPolicyArns"].([]any)
		var next []any
		for _, v := range attached {
			if fmt.Sprint(v) != policyARN {
				next = append(next, v)
			}
		}
		a["AttachedManagedPolicyArns"] = next
	})
	queryResponse(w, "DetachGroupPolicy", iamXMLNS, "")
}

func (s *iamService) listAttachedGroupPolicies(w http.ResponseWriter, form url.Values) {
	groupName := form.Get("GroupName")
	attrs := s.groupAttrs(form, groupName)
	if attrs == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The group with name "+groupName+" cannot be found.")
		return
	}
	attached, _ := attrs["AttachedManagedPolicyArns"].([]any)
	var b strings.Builder
	b.WriteString("<ListAttachedGroupPoliciesResult><AttachedPolicies>")
	for _, p := range attached {
		arnStr := fmt.Sprint(p)
		pname := arnStr
		if idx := strings.LastIndex(arnStr, "/"); idx >= 0 {
			pname = arnStr[idx+1:]
		}
		fmt.Fprintf(&b, "<member><PolicyName>%s</PolicyName><PolicyArn>%s</PolicyArn></member>",
			xmlEsc(pname), xmlEsc(arnStr))
	}
	b.WriteString("</AttachedPolicies><IsTruncated>false</IsTruncated></ListAttachedGroupPoliciesResult>")
	queryResponse(w, "ListAttachedGroupPolicies", iamXMLNS, b.String())
}

func (s *iamService) putGroupPolicy(w http.ResponseWriter, form url.Values) {
	groupName := form.Get("GroupName")
	if s.groupAttrs(form, groupName) == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The group with name "+groupName+" cannot be found.")
		return
	}
	policyName, doc := form.Get("PolicyName"), form.Get("PolicyDocument")
	s.updateAttrs(formContext(form), "aws_iam_groups", groupName, func(a map[string]any) {
		inline, _ := a["InlinePolicies"].(map[string]any)
		if inline == nil {
			inline = map[string]any{}
		}
		inline[policyName] = doc
		a["InlinePolicies"] = inline
	})
	queryResponse(w, "PutGroupPolicy", iamXMLNS, "")
}

func (s *iamService) getGroupPolicy(w http.ResponseWriter, form url.Values) {
	groupName := form.Get("GroupName")
	policyName := form.Get("PolicyName")
	attrs := s.groupAttrs(form, groupName)
	if attrs == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The group with name "+groupName+" cannot be found.")
		return
	}
	inline, _ := attrs["InlinePolicies"].(map[string]any)
	doc := fmt.Sprint(inline[policyName])
	if inline == nil || doc == "" || doc == "<nil>" {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The group policy with name "+policyName+" cannot be found.")
		return
	}
	queryResponse(w, "GetGroupPolicy", iamXMLNS, fmt.Sprintf(`<GetGroupPolicyResult><GroupName>%s</GroupName><PolicyName>%s</PolicyName><PolicyDocument>%s</PolicyDocument></GetGroupPolicyResult>`,
		xmlEsc(groupName), xmlEsc(policyName), xmlEsc(doc)))
}

func (s *iamService) deleteGroupPolicy(w http.ResponseWriter, form url.Values) {
	groupName := form.Get("GroupName")
	policyName := form.Get("PolicyName")
	if s.groupAttrs(form, groupName) == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The group with name "+groupName+" cannot be found.")
		return
	}
	s.updateAttrs(formContext(form), "aws_iam_groups", groupName, func(a map[string]any) {
		inline, _ := a["InlinePolicies"].(map[string]any)
		if inline != nil {
			delete(inline, policyName)
			a["InlinePolicies"] = inline
		}
	})
	queryResponse(w, "DeleteGroupPolicy", iamXMLNS, "")
}

func (s *iamService) listGroupPolicies(w http.ResponseWriter, form url.Values) {
	groupName := form.Get("GroupName")
	attrs := s.groupAttrs(form, groupName)
	if attrs == nil {
		queryError(w, http.StatusNotFound, "NoSuchEntity", "The group with name "+groupName+" cannot be found.")
		return
	}
	inline, _ := attrs["InlinePolicies"].(map[string]any)
	var b strings.Builder
	b.WriteString("<ListGroupPoliciesResult><PolicyNames>")
	for pname := range inline {
		fmt.Fprintf(&b, "<member>%s</member>", xmlEsc(pname))
	}
	b.WriteString("</PolicyNames><IsTruncated>false</IsTruncated></ListGroupPoliciesResult>")
	queryResponse(w, "ListGroupPolicies", iamXMLNS, b.String())
}

func parseIAMTags(form url.Values) map[string]string {
	tags := map[string]string{}
	for i := 1; ; i++ {
		k := form.Get(fmt.Sprintf("Tags.member.%d.Key", i))
		if k == "" {
			break
		}
		v := form.Get(fmt.Sprintf("Tags.member.%d.Value", i))
		tags[k] = v
	}
	return tags
}

func parseIAMTagKeys(form url.Values) []string {
	var keys []string
	for i := 1; ; i++ {
		k := form.Get(fmt.Sprintf("TagKeys.member.%d", i))
		if k == "" {
			break
		}
		keys = append(keys, k)
	}
	return keys
}
