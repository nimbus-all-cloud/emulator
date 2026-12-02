package auth

import (
	"database/sql"
	"fmt"
	"sort"
	"strings"

	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

// ExternalIdentity links one durable Nimbus user to a directory subject.
// Provider is normally oidc, saml, or scim; one user may have one identity
// from each provider.
type ExternalIdentity struct {
	Provider  string `json:"provider"`
	Subject   string `json:"subject"`
	UserID    string `json:"user_id"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

func normalizeProvider(provider string) string {
	return strings.ToLower(strings.TrimSpace(provider))
}

// LinkExternalIdentity binds provider/subject to userID without allowing an
// existing subject to be silently reassigned to another account.
func (s *Service) LinkExternalIdentity(userID, provider, subject string) error {
	provider = normalizeProvider(provider)
	subject = strings.TrimSpace(subject)
	if userID == "" || provider == "" || subject == "" {
		return fmt.Errorf("user_id, provider and subject are required")
	}
	existing, err := s.UserByExternalIdentity(provider, subject)
	if err != nil {
		return err
	}
	if existing != nil && existing.ID != userID {
		return fmt.Errorf("%s subject is already linked to another user", provider)
	}
	tx, err := s.st.DB().Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(s.st.Rebind(
		`DELETE FROM auth_external_identities WHERE provider = ? AND user_id = ? AND subject != ?`),
		provider, userID, subject); err != nil {
		return err
	}
	stamp := ts()
	if _, err := tx.Exec(s.st.Rebind(`INSERT INTO auth_external_identities
		(provider,subject,user_id,created_at,updated_at) VALUES (?,?,?,?,?)
		ON CONFLICT(provider,subject) DO UPDATE SET user_id=excluded.user_id,updated_at=excluded.updated_at`),
		provider, subject, userID, stamp, stamp); err != nil {
		return err
	}
	return tx.Commit()
}

// UserByExternalIdentity resolves a directory subject to its active or
// inactive Nimbus account.
func (s *Service) UserByExternalIdentity(provider, subject string) (*User, error) {
	u, err := scanUser(s.st.DB().QueryRow(s.st.Rebind(`SELECT `+prefixedUserCols("u")+`
		FROM auth_external_identities e JOIN auth_users u ON u.id=e.user_id
		WHERE e.provider=? AND e.subject=?`), normalizeProvider(provider), strings.TrimSpace(subject)))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return u, err
}

func prefixedUserCols(alias string) string {
	parts := strings.Split(userCols, ", ")
	for i := range parts {
		parts[i] = alias + "." + parts[i]
	}
	return strings.Join(parts, ", ")
}

// ExternalIdentities returns the non-secret directory links for one user.
func (s *Service) ExternalIdentities(userID string) ([]ExternalIdentity, error) {
	rows, err := s.st.DB().Query(s.st.Rebind(`SELECT provider,subject,user_id,created_at,updated_at
		FROM auth_external_identities WHERE user_id=? ORDER BY provider`), userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ExternalIdentity{}
	for rows.Next() {
		var identity ExternalIdentity
		if err := rows.Scan(&identity.Provider, &identity.Subject, &identity.UserID,
			&identity.CreatedAt, &identity.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, identity)
	}
	return out, rows.Err()
}

// ReplaceExternalGroups atomically reconciles the latest group claims for a
// user/provider. Access is evaluated from these rows dynamically, so removed
// IdP groups stop granting roles on the next request.
func (s *Service) ReplaceExternalGroups(userID, provider string, groups []string) error {
	provider = normalizeProvider(provider)
	if userID == "" || provider == "" {
		return fmt.Errorf("user_id and provider are required")
	}
	seen := map[string]struct{}{}
	clean := make([]string, 0, len(groups))
	for _, group := range groups {
		group = strings.TrimSpace(group)
		if group == "" {
			continue
		}
		if _, ok := seen[group]; ok {
			continue
		}
		seen[group] = struct{}{}
		clean = append(clean, group)
	}
	sort.Strings(clean)
	tx, err := s.st.DB().Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(s.st.Rebind(
		`DELETE FROM auth_external_groups WHERE user_id=? AND provider=?`), userID, provider); err != nil {
		return err
	}
	for _, group := range clean {
		if _, err := tx.Exec(s.st.Rebind(`INSERT INTO auth_external_groups
			(user_id,provider,group_value,updated_at) VALUES (?,?,?,?)`), userID, provider, group, ts()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ExternalGroups lists the current directory group claims for one provider.
func (s *Service) ExternalGroups(userID, provider string) ([]string, error) {
	rows, err := s.st.DB().Query(s.st.Rebind(`SELECT group_value FROM auth_external_groups
		WHERE user_id=? AND provider=? ORDER BY group_value`), userID, normalizeProvider(provider))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := []string{}
	for rows.Next() {
		var group string
		if err := rows.Scan(&group); err != nil {
			return nil, err
		}
		groups = append(groups, group)
	}
	return groups, rows.Err()
}

// GroupMapping translates an exact external group value into a deployment
// role and/or workspace membership role. Provider may be "*".
type GroupMapping struct {
	ID            string `json:"id"`
	Provider      string `json:"provider"`
	GroupValue    string `json:"group_value"`
	Role          string `json:"role,omitempty"`
	Workspace     string `json:"workspace,omitempty"`
	WorkspaceRole string `json:"workspace_role,omitempty"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at"`
}

func (s *Service) validateGroupMapping(mapping *GroupMapping) error {
	mapping.Provider = normalizeProvider(mapping.Provider)
	if mapping.Provider == "" {
		mapping.Provider = "*"
	}
	if mapping.Provider != "*" && mapping.Provider != "oidc" && mapping.Provider != "saml" && mapping.Provider != "scim" {
		return fmt.Errorf("provider must be *, oidc, saml or scim")
	}
	mapping.GroupValue = strings.TrimSpace(mapping.GroupValue)
	if mapping.GroupValue == "" {
		return fmt.Errorf("group_value is required")
	}
	if mapping.Role != "" && !validRole(mapping.Role) {
		return fmt.Errorf("role must be admin, developer or viewer")
	}
	mapping.Workspace = strings.TrimSpace(mapping.Workspace)
	if mapping.Workspace != "" {
		if err := workspacectx.Validate(mapping.Workspace); err != nil {
			return err
		}
		exists, err := s.workspaces.Exists(mapping.Workspace)
		if err != nil {
			return fmt.Errorf("workspace lookup: %w", err)
		}
		if !exists {
			return fmt.Errorf("workspace %q not found", mapping.Workspace)
		}
		if mapping.WorkspaceRole == "" {
			mapping.WorkspaceRole = RoleViewer
		}
		if !validRole(mapping.WorkspaceRole) {
			return fmt.Errorf("workspace_role must be admin, developer or viewer")
		}
	} else if mapping.WorkspaceRole != "" {
		return fmt.Errorf("workspace is required when workspace_role is set")
	}
	if mapping.Role == "" && mapping.Workspace == "" {
		return fmt.Errorf("role or workspace is required")
	}
	return nil
}

func (s *Service) CreateGroupMapping(mapping GroupMapping) (*GroupMapping, error) {
	if err := s.validateGroupMapping(&mapping); err != nil {
		return nil, err
	}
	mapping.ID = newID()
	mapping.CreatedAt, mapping.UpdatedAt = ts(), ts()
	_, err := s.st.DB().Exec(s.st.Rebind(`INSERT INTO auth_group_mappings
		(id,provider,group_value,role,workspace,workspace_role,created_at,updated_at)
		VALUES (?,?,?,?,?,?,?,?)`), mapping.ID, mapping.Provider, mapping.GroupValue,
		mapping.Role, mapping.Workspace, mapping.WorkspaceRole, mapping.CreatedAt, mapping.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &mapping, nil
}

func (s *Service) ListGroupMappings() ([]GroupMapping, error) {
	rows, err := s.st.DB().Query(`SELECT id,provider,group_value,role,workspace,workspace_role,created_at,updated_at
		FROM auth_group_mappings ORDER BY provider,group_value,workspace`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []GroupMapping{}
	for rows.Next() {
		var mapping GroupMapping
		if err := rows.Scan(&mapping.ID, &mapping.Provider, &mapping.GroupValue, &mapping.Role,
			&mapping.Workspace, &mapping.WorkspaceRole, &mapping.CreatedAt, &mapping.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, mapping)
	}
	return out, rows.Err()
}

func (s *Service) UpdateGroupMapping(id string, mapping GroupMapping) (*GroupMapping, error) {
	if err := s.validateGroupMapping(&mapping); err != nil {
		return nil, err
	}
	var createdAt string
	if err := s.st.DB().QueryRow(s.st.Rebind(
		`SELECT created_at FROM auth_group_mappings WHERE id=?`), id).Scan(&createdAt); err != nil {
		return nil, err
	}
	mapping.ID, mapping.CreatedAt, mapping.UpdatedAt = id, createdAt, ts()
	_, err := s.st.DB().Exec(s.st.Rebind(`UPDATE auth_group_mappings SET
		provider=?,group_value=?,role=?,workspace=?,workspace_role=?,updated_at=? WHERE id=?`),
		mapping.Provider, mapping.GroupValue, mapping.Role, mapping.Workspace,
		mapping.WorkspaceRole, mapping.UpdatedAt, id)
	if err != nil {
		return nil, err
	}
	return &mapping, nil
}

func (s *Service) DeleteGroupMapping(id string) error {
	result, err := s.st.DB().Exec(s.st.Rebind(`DELETE FROM auth_group_mappings WHERE id=?`), id)
	if err != nil {
		return err
	}
	if count, _ := result.RowsAffected(); count == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Service) effectiveRole(user *User) (string, error) {
	role := user.Role
	rows, err := s.st.DB().Query(s.st.Rebind(`SELECT m.role FROM auth_external_groups g
		JOIN auth_group_mappings m ON m.group_value=g.group_value
			AND (m.provider=g.provider OR m.provider='*')
		WHERE g.user_id=? AND m.role!=''`), user.ID)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	for rows.Next() {
		var candidate string
		if err := rows.Scan(&candidate); err != nil {
			return "", err
		}
		if roleRank(candidate) > roleRank(role) {
			role = candidate
		}
	}
	return role, rows.Err()
}

func (s *Service) externalWorkspaceRole(userID, workspace string) (string, error) {
	rows, err := s.st.DB().Query(s.st.Rebind(`SELECT m.workspace_role FROM auth_external_groups g
		JOIN auth_group_mappings m ON m.group_value=g.group_value
			AND (m.provider=g.provider OR m.provider='*')
		WHERE g.user_id=? AND m.workspace=? AND m.workspace_role!=''`), userID, workspace)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	role := ""
	for rows.Next() {
		var candidate string
		if err := rows.Scan(&candidate); err != nil {
			return "", err
		}
		if roleRank(candidate) > roleRank(role) {
			role = candidate
		}
	}
	return role, rows.Err()
}

// SetUserActive changes directory lifecycle state. Deactivation immediately
// invalidates sessions (verified against the user row), revokes owned tokens,
// and removes direct/group memberships while retaining the account for SCIM
// reconciliation and audit history.
func (s *Service) SetUserActive(id string, active bool) (*User, error) {
	u, err := s.UserByID(id)
	if err != nil || u == nil {
		return u, err
	}
	if !active && u.Role == RoleAdmin {
		admins, err := s.countByRole(RoleAdmin)
		if err != nil {
			return nil, err
		}
		if admins <= 1 {
			return nil, fmt.Errorf("cannot deactivate the last admin user")
		}
	}
	tx, err := s.st.DB().Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	value := 0
	if active {
		value = 1
	}
	stamp := ts()
	if _, err := tx.Exec(s.st.Rebind(`UPDATE auth_users SET active=?,updated_at=? WHERE id=?`), value, stamp, id); err != nil {
		return nil, err
	}
	if !active {
		for _, statement := range []string{
			`DELETE FROM auth_tokens WHERE owner=?`,
			`DELETE FROM workspace_members WHERE username=?`,
			`DELETE FROM auth_group_members WHERE user_id=?`,
			`DELETE FROM auth_external_groups WHERE user_id=?`,
		} {
			arg := id
			if strings.Contains(statement, "owner") || strings.Contains(statement, "username") {
				arg = u.Username
			}
			if _, err := tx.Exec(s.st.Rebind(statement), arg); err != nil {
				return nil, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	u.Active, u.UpdatedAt = active, stamp
	return u, nil
}

// RenameUser changes a SCIM-managed username while preserving the durable ID.
func (s *Service) RenameUser(id, username string) (*User, error) {
	username = strings.TrimSpace(username)
	if username == "" {
		return nil, fmt.Errorf("username is required")
	}
	u, err := s.UserByID(id)
	if err != nil || u == nil || u.Username == username {
		return u, err
	}
	tx, err := s.st.DB().Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	stamp := ts()
	if _, err := tx.Exec(s.st.Rebind(`UPDATE auth_users SET username=?,updated_at=? WHERE id=?`), username, stamp, id); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(s.st.Rebind(`UPDATE auth_tokens SET owner=? WHERE owner=?`), username, u.Username); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(s.st.Rebind(`UPDATE workspace_members SET username=? WHERE username=?`), username, u.Username); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(s.st.Rebind(`UPDATE workspaces SET owner=?,updated_at=? WHERE owner=?`), username, stamp, u.Username); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	u.Username, u.UpdatedAt = username, stamp
	return u, nil
}
