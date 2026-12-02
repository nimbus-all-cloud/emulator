package auth

import (
	"database/sql"
	"fmt"
	"sort"
	"strings"
)

// DirectoryGroup is a SCIM or externally managed group and its durable Nimbus
// user membership. Authorization is derived from display-name claims through
// auth_group_mappings; group IDs themselves remain stable across renames.
type DirectoryGroup struct {
	ID          string          `json:"id"`
	DisplayName string          `json:"display_name"`
	ExternalID  string          `json:"external_id,omitempty"`
	Source      string          `json:"source"`
	Members     []DirectoryUser `json:"members"`
	CreatedAt   string          `json:"created_at"`
	UpdatedAt   string          `json:"updated_at"`
}

type DirectoryUser struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name,omitempty"`
}

func (s *Service) CreateDirectoryGroup(displayName, externalID, source string, memberIDs []string) (*DirectoryGroup, error) {
	displayName = strings.TrimSpace(displayName)
	if displayName == "" {
		return nil, fmt.Errorf("displayName is required")
	}
	source = normalizeProvider(source)
	if source == "" {
		source = "scim"
	}
	group := &DirectoryGroup{
		ID: newID(), DisplayName: displayName, ExternalID: strings.TrimSpace(externalID),
		Source: source, CreatedAt: ts(), UpdatedAt: ts(),
	}
	tx, err := s.st.DB().Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(s.st.Rebind(`INSERT INTO auth_groups
		(id,display_name,external_id,source,created_at,updated_at) VALUES (?,?,?,?,?,?)`),
		group.ID, group.DisplayName, group.ExternalID, group.Source, group.CreatedAt, group.UpdatedAt); err != nil {
		return nil, err
	}
	if err := s.replaceDirectoryGroupMembersTx(tx, group.ID, memberIDs); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if err := s.syncDirectoryUsers(memberIDs, source); err != nil {
		return nil, err
	}
	return s.DirectoryGroupByID(group.ID)
}

func (s *Service) ListDirectoryGroups(source string) ([]*DirectoryGroup, error) {
	query := `SELECT id,display_name,external_id,source,created_at,updated_at FROM auth_groups`
	args := []any{}
	if source != "" {
		query += ` WHERE source=?`
		args = append(args, normalizeProvider(source))
	}
	query += ` ORDER BY display_name,id`
	rows, err := s.st.DB().Query(s.st.Rebind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := []*DirectoryGroup{}
	for rows.Next() {
		var group DirectoryGroup
		if err := rows.Scan(&group.ID, &group.DisplayName, &group.ExternalID, &group.Source,
			&group.CreatedAt, &group.UpdatedAt); err != nil {
			return nil, err
		}
		members, err := s.directoryGroupMembers(group.ID)
		if err != nil {
			return nil, err
		}
		group.Members = members
		groups = append(groups, &group)
	}
	return groups, rows.Err()
}

func (s *Service) DirectoryGroupByID(id string) (*DirectoryGroup, error) {
	var group DirectoryGroup
	err := s.st.DB().QueryRow(s.st.Rebind(`SELECT id,display_name,external_id,source,created_at,updated_at
		FROM auth_groups WHERE id=?`), id).Scan(&group.ID, &group.DisplayName, &group.ExternalID,
		&group.Source, &group.CreatedAt, &group.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	group.Members, err = s.directoryGroupMembers(group.ID)
	return &group, err
}

func (s *Service) DirectoryGroupByDisplayName(source, displayName string) (*DirectoryGroup, error) {
	var id string
	err := s.st.DB().QueryRow(s.st.Rebind(
		`SELECT id FROM auth_groups WHERE source=? AND display_name=?`),
		normalizeProvider(source), strings.TrimSpace(displayName)).Scan(&id)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.DirectoryGroupByID(id)
}

func (s *Service) UpdateDirectoryGroup(id, displayName, externalID string, memberIDs []string) (*DirectoryGroup, error) {
	group, err := s.DirectoryGroupByID(id)
	if err != nil || group == nil {
		return group, err
	}
	displayName = strings.TrimSpace(displayName)
	if displayName == "" {
		return nil, fmt.Errorf("displayName is required")
	}
	affected := memberIDSet(group.Members, memberIDs)
	tx, err := s.st.DB().Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	stamp := ts()
	if _, err := tx.Exec(s.st.Rebind(`UPDATE auth_groups SET display_name=?,external_id=?,updated_at=? WHERE id=?`),
		displayName, strings.TrimSpace(externalID), stamp, id); err != nil {
		return nil, err
	}
	if err := s.replaceDirectoryGroupMembersTx(tx, id, memberIDs); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if err := s.syncDirectoryUsers(affected, group.Source); err != nil {
		return nil, err
	}
	return s.DirectoryGroupByID(id)
}

func (s *Service) DeleteDirectoryGroup(id string) error {
	group, err := s.DirectoryGroupByID(id)
	if err != nil {
		return err
	}
	if group == nil {
		return sql.ErrNoRows
	}
	memberIDs := memberIDSet(group.Members, nil)
	tx, err := s.st.DB().Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(s.st.Rebind(`DELETE FROM auth_group_members WHERE group_id=?`), id); err != nil {
		return err
	}
	if _, err := tx.Exec(s.st.Rebind(`DELETE FROM auth_groups WHERE id=?`), id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return s.syncDirectoryUsers(memberIDs, group.Source)
}

func (s *Service) directoryGroupMembers(groupID string) ([]DirectoryUser, error) {
	rows, err := s.st.DB().Query(s.st.Rebind(`SELECT u.id,u.username,u.display_name
		FROM auth_group_members m JOIN auth_users u ON u.id=m.user_id
		WHERE m.group_id=? ORDER BY u.username`), groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	members := []DirectoryUser{}
	for rows.Next() {
		var member DirectoryUser
		if err := rows.Scan(&member.ID, &member.Username, &member.DisplayName); err != nil {
			return nil, err
		}
		members = append(members, member)
	}
	return members, rows.Err()
}

func (s *Service) replaceDirectoryGroupMembersTx(tx *sql.Tx, groupID string, memberIDs []string) error {
	if _, err := tx.Exec(s.st.Rebind(`DELETE FROM auth_group_members WHERE group_id=?`), groupID); err != nil {
		return err
	}
	seen := map[string]struct{}{}
	for _, userID := range memberIDs {
		userID = strings.TrimSpace(userID)
		if userID == "" {
			continue
		}
		if _, ok := seen[userID]; ok {
			continue
		}
		seen[userID] = struct{}{}
		var exists int
		if err := tx.QueryRow(s.st.Rebind(`SELECT COUNT(*) FROM auth_users WHERE id=?`), userID).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			return fmt.Errorf("member %q not found", userID)
		}
		if _, err := tx.Exec(s.st.Rebind(`INSERT INTO auth_group_members(group_id,user_id,created_at)
			VALUES (?,?,?)`), groupID, userID, ts()); err != nil {
			return err
		}
	}
	return nil
}

func memberIDSet(existing []DirectoryUser, incoming []string) []string {
	set := map[string]struct{}{}
	for _, member := range existing {
		set[member.ID] = struct{}{}
	}
	for _, id := range incoming {
		id = strings.TrimSpace(id)
		if id != "" {
			set[id] = struct{}{}
		}
	}
	ids := make([]string, 0, len(set))
	for id := range set {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func (s *Service) syncDirectoryUsers(userIDs []string, source string) error {
	for _, userID := range userIDs {
		rows, err := s.st.DB().Query(s.st.Rebind(`SELECT g.display_name FROM auth_groups g
			JOIN auth_group_members m ON m.group_id=g.id
			WHERE g.source=? AND m.user_id=? ORDER BY g.display_name`), source, userID)
		if err != nil {
			return err
		}
		groups := []string{}
		for rows.Next() {
			var group string
			if err := rows.Scan(&group); err != nil {
				rows.Close()
				return err
			}
			groups = append(groups, group)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if err := s.ReplaceExternalGroups(userID, source, groups); err != nil {
			return err
		}
	}
	return nil
}
