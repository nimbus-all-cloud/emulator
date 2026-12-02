package aws

// CloudWatch Logs emulation: AWS JSON protocol (X-Amz-Target: logs_20140328.*)
// per SPEC §5. Log groups, streams, events with substring filter.

import (
	"context"
	"net/http"
	"strings"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

type logsService struct{ svc }

func newCloudWatchLogs(d gateway.Deps) gateway.Service { return &logsService{svc{deps: d}} }

func (s *logsService) Provider() string { return "aws" }
func (s *logsService) Name() string     { return "logs" }

func (s *logsService) Migrations() []db.Migration {
	return []db.Migration{{
		Name: "aws/logs/001_init",
		SQL: `
CREATE TABLE IF NOT EXISTS aws_cw_log_groups (
	workspace TEXT NOT NULL DEFAULT 'default',
	name TEXT NOT NULL,
	region TEXT NOT NULL DEFAULT '',
	attributes TEXT NOT NULL DEFAULT '{}',
	created_at TEXT,
	updated_at TEXT,
	PRIMARY KEY (workspace, name)
);
CREATE TABLE IF NOT EXISTS aws_cw_log_streams (
	workspace TEXT NOT NULL DEFAULT 'default',
	log_group TEXT NOT NULL,
	name TEXT NOT NULL,
	attributes TEXT NOT NULL DEFAULT '{}',
	created_at TEXT,
	PRIMARY KEY (workspace, log_group, name)
);
CREATE TABLE IF NOT EXISTS aws_cw_log_events (
	workspace TEXT NOT NULL DEFAULT 'default',
	id ` + s.store().AutoID() + `,
	log_group TEXT NOT NULL,
	stream TEXT NOT NULL,
	ts INTEGER NOT NULL DEFAULT 0,
	message TEXT NOT NULL DEFAULT '',
	created_at TEXT
);`}}
}

func (s *logsService) RegisterHTTP(mux *http.ServeMux) {
	mux.HandleFunc("/", s.serve)
}

func (s *logsService) serve(w http.ResponseWriter, r *http.Request) {
	var req map[string]any
	if err := readJSONBody(r, &req); err != nil {
		jsonError(w, http.StatusBadRequest, "ValidationException", "invalid JSON body")
		return
	}
	switch targetOp(r) {
	case "CreateLogGroup":
		s.createLogGroup(r.Context(), w, req)
	case "DeleteLogGroup":
		s.deleteLogGroup(r.Context(), w, req)
	case "DescribeLogGroups":
		s.describeLogGroups(r.Context(), w, req)
	case "CreateLogStream":
		s.createLogStream(r.Context(), w, req)
	case "DescribeLogStreams":
		s.describeLogStreams(r.Context(), w, req)
	case "PutLogEvents":
		s.putLogEvents(r.Context(), w, req)
	case "GetLogEvents":
		s.getLogEvents(r.Context(), w, req)
	case "FilterLogEvents":
		s.filterLogEvents(r.Context(), w, req)
	case "DeleteLogStream":
		s.deleteLogStream(r.Context(), w, req)
	default:
		jsonError(w, http.StatusBadRequest, "ValidationException", "unknown operation: "+targetOp(r))
	}
}

func (s *logsService) groupExists(ctx context.Context, name string) bool {
	row, _ := s.getPrimary(ctx, "aws_cw_log_groups", name)
	return row != nil
}

func (s *logsService) createLogGroup(ctx context.Context, w http.ResponseWriter, req map[string]any) {
	name := str(req["logGroupName"])
	if name == "" {
		jsonError(w, http.StatusBadRequest, "ValidationException", "logGroupName is required")
		return
	}
	if s.groupExists(ctx, name) {
		jsonError(w, http.StatusBadRequest, "ResourceAlreadyExistsException", "The specified log group already exists")
		return
	}
	attrs := map[string]any{
		"logGroupName":    name,
		"arn":             arn("logs", s.region(), "log-group:"+name),
		"retentionInDays": intOf(req["retentionInDays"]),
		"creationTime":    s.store().Now(ctx).UnixMilli(),
		"storedBytes":     0,
	}
	aj, _ := marshalJSON(attrs)
	if err := s.putPrimary(ctx, "aws_cw_log_groups", name, s.region(), aj, nil, nil); err != nil {
		jsonError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	s.register(ctx, "logs", "log_group", name, s.region(), attrs)
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *logsService) deleteLogGroup(ctx context.Context, w http.ResponseWriter, req map[string]any) {
	name := str(req["logGroupName"])
	if !s.groupExists(ctx, name) {
		jsonError(w, http.StatusBadRequest, "ResourceNotFoundException", "The specified log group does not exist.")
		return
	}
	s.store().DB().Exec(s.store().Rebind(`DELETE FROM aws_cw_log_events WHERE workspace = ? AND log_group = ?`), workspacectx.From(ctx), name)
	s.store().DB().Exec(s.store().Rebind(`DELETE FROM aws_cw_log_streams WHERE workspace = ? AND log_group = ?`), workspacectx.From(ctx), name)
	s.deletePrimary(ctx, "aws_cw_log_groups", name)
	s.deregister(ctx, "logs", "log_group", name)
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *logsService) describeLogGroups(ctx context.Context, w http.ResponseWriter, req map[string]any) {
	prefix := str(req["logGroupNamePrefix"])
	rows, err := s.listPrimary(ctx, "aws_cw_log_groups")
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	groups := []any{}
	for _, row := range rows {
		if prefix != "" && !strings.HasPrefix(row.Name, prefix) {
			continue
		}
		a := map[string]any{}
		unmarshalJSON(row.Attributes, &a)
		if a["logGroupName"] == nil {
			a["logGroupName"] = row.Name
			a["arn"] = arn("logs", s.region(), "log-group:"+row.Name)
		}
		a["logGroupArn"] = a["arn"]
		groups = append(groups, a)
	}
	writeJSON(w, http.StatusOK, map[string]any{"logGroups": groups})
}

func (s *logsService) createLogStream(ctx context.Context, w http.ResponseWriter, req map[string]any) {
	group, name := str(req["logGroupName"]), str(req["logStreamName"])
	if !s.groupExists(ctx, group) {
		jsonError(w, http.StatusBadRequest, "ResourceNotFoundException", "The specified log group does not exist.")
		return
	}
	var n int
	s.store().DB().QueryRow(s.store().Rebind(
		`SELECT COUNT(*) FROM aws_cw_log_streams WHERE workspace = ? AND log_group = ? AND name = ?`), workspacectx.From(ctx), group, name).Scan(&n)
	if n > 0 {
		jsonError(w, http.StatusBadRequest, "ResourceAlreadyExistsException", "The specified log stream already exists")
		return
	}
	attrs := map[string]any{
		"logStreamName":       name,
		"arn":                 arn("logs", s.region(), "log-group:"+group+":log-stream:"+name),
		"creationTime":        s.store().Now(ctx).UnixMilli(),
		"firstEventTimestamp": nil,
		"lastEventTimestamp":  nil,
	}
	aj, _ := marshalJSON(attrs)
	_, err := s.store().DB().Exec(s.store().Rebind(
		`INSERT INTO aws_cw_log_streams (workspace, log_group, name, attributes, created_at) VALUES (?, ?, ?, ?, ?)`),
		workspacectx.From(ctx), group, name, aj, s.nowTS(ctx))
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *logsService) describeLogStreams(ctx context.Context, w http.ResponseWriter, req map[string]any) {
	group := str(req["logGroupName"])
	if !s.groupExists(ctx, group) {
		jsonError(w, http.StatusBadRequest, "ResourceNotFoundException", "The specified log group does not exist.")
		return
	}
	prefix := str(req["logStreamNamePrefix"])
	rows, err := s.store().DB().Query(s.store().Rebind(
		`SELECT name, attributes FROM aws_cw_log_streams WHERE workspace = ? AND log_group = ? ORDER BY name`), workspacectx.From(ctx), group)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	defer rows.Close()
	streams := []any{}
	for rows.Next() {
		var name, aj string
		rows.Scan(&name, &aj)
		if prefix != "" && !strings.HasPrefix(name, prefix) {
			continue
		}
		a := map[string]any{}
		unmarshalJSON(aj, &a)
		a["logStreamName"] = name
		streams = append(streams, a)
	}
	writeJSON(w, http.StatusOK, map[string]any{"logStreams": streams})
}

func (s *logsService) deleteLogStream(ctx context.Context, w http.ResponseWriter, req map[string]any) {
	group, name := str(req["logGroupName"]), str(req["logStreamName"])
	s.store().DB().Exec(s.store().Rebind(
		`DELETE FROM aws_cw_log_events WHERE workspace = ? AND log_group = ? AND stream = ?`), workspacectx.From(ctx), group, name)
	s.store().DB().Exec(s.store().Rebind(
		`DELETE FROM aws_cw_log_streams WHERE workspace = ? AND log_group = ? AND name = ?`), workspacectx.From(ctx), group, name)
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *logsService) putLogEvents(ctx context.Context, w http.ResponseWriter, req map[string]any) {
	group, stream := str(req["logGroupName"]), str(req["logStreamName"])
	if !s.groupExists(ctx, group) {
		jsonError(w, http.StatusBadRequest, "ResourceNotFoundException", "The specified log group does not exist.")
		return
	}
	var n int
	s.store().DB().QueryRow(s.store().Rebind(
		`SELECT COUNT(*) FROM aws_cw_log_streams WHERE workspace = ? AND log_group = ? AND name = ?`), workspacectx.From(ctx), group, stream).Scan(&n)
	if n == 0 {
		jsonError(w, http.StatusBadRequest, "ResourceNotFoundException", "The specified log stream does not exist.")
		return
	}
	events, _ := req["logEvents"].([]any)
	for _, e := range events {
		em, _ := e.(map[string]any)
		ts := int64(intOf(em["timestamp"]))
		if ts == 0 {
			ts = s.store().Now(ctx).UnixMilli()
		}
		s.store().DB().Exec(s.store().Rebind(
			`INSERT INTO aws_cw_log_events (workspace, log_group, stream, ts, message, created_at) VALUES (?, ?, ?, ?, ?, ?)`),
			workspacectx.From(ctx), group, stream, ts, str(em["message"]), s.nowTS(ctx))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"nextSequenceToken": randHex(16),
	})
}

func (s *logsService) getLogEvents(ctx context.Context, w http.ResponseWriter, req map[string]any) {
	group, stream := str(req["logGroupName"]), str(req["logStreamName"])
	limit := intOf(req["limit"])
	if limit <= 0 {
		limit = 10000
	}
	startFromHead, _ := req["startFromHead"].(bool)
	startTime := int64(intOf(req["startTime"]))
	endTime := int64(intOf(req["endTime"]))
	q := `SELECT ts, message FROM aws_cw_log_events WHERE workspace = ? AND log_group = ? AND stream = ? AND ts >= ?`
	args := []any{workspacectx.From(ctx), group, stream, startTime}
	if endTime > 0 {
		q += ` AND ts <= ?`
		args = append(args, endTime)
	}
	if startFromHead {
		q += ` ORDER BY ts, id`
	} else {
		q += ` ORDER BY ts DESC, id DESC`
	}
	rows, err := s.store().DB().Query(s.store().Rebind(q), args...)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	defer rows.Close()
	type ev struct {
		ts  int64
		msg string
	}
	var evs []ev
	for rows.Next() {
		var e ev
		rows.Scan(&e.ts, &e.msg)
		evs = append(evs, e)
	}
	if !startFromHead {
		// Reverse back to chronological order for the page.
		for i, j := 0, len(evs)-1; i < j; i, j = i+1, j-1 {
			evs[i], evs[j] = evs[j], evs[i]
		}
	}
	if len(evs) > limit {
		evs = evs[:limit]
	}
	events := []any{}
	for _, e := range evs {
		events = append(events, map[string]any{
			"timestamp": e.ts, "message": e.msg, "ingestionTime": s.store().Now(ctx).UnixMilli(),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"events":            events,
		"nextForwardToken":  "f/" + randHex(16),
		"nextBackwardToken": "b/" + randHex(16),
	})
}

func (s *logsService) filterLogEvents(ctx context.Context, w http.ResponseWriter, req map[string]any) {
	group := str(req["logGroupName"])
	if !s.groupExists(ctx, group) {
		jsonError(w, http.StatusBadRequest, "ResourceNotFoundException", "The specified log group does not exist.")
		return
	}
	pattern := strings.Trim(str(req["filterPattern"]), `"`)
	limit := intOf(req["limit"])
	if limit <= 0 {
		limit = 10000
	}
	streams := map[string]bool{}
	for _, v := range asList(req["logStreamNames"]) {
		if s, ok := v.(string); ok {
			streams[s] = true
		}
	}
	q := `SELECT stream, ts, message FROM aws_cw_log_events WHERE workspace = ? AND log_group = ?`
	args := []any{workspacectx.From(ctx), group}
	if pattern != "" {
		q += ` AND message LIKE ?`
		args = append(args, "%"+strings.NewReplacer("%", "").Replace(pattern)+"%")
	}
	if t := int64(intOf(req["startTime"])); t > 0 {
		q += ` AND ts >= ?`
		args = append(args, t)
	}
	if t := int64(intOf(req["endTime"])); t > 0 {
		q += ` AND ts <= ?`
		args = append(args, t)
	}
	q += ` ORDER BY ts, id`
	rows, err := s.store().DB().Query(s.store().Rebind(q), args...)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	defer rows.Close()
	events := []any{}
	searched := map[string]bool{}
	for rows.Next() {
		var stream, msg string
		var ts int64
		rows.Scan(&stream, &ts, &msg)
		searched[stream] = true
		if len(streams) > 0 && !streams[stream] {
			continue
		}
		if len(events) >= limit {
			continue
		}
		events = append(events, map[string]any{
			"logStreamName": stream, "timestamp": ts, "message": msg,
			"ingestionTime": s.store().Now(ctx).UnixMilli(), "eventId": randHex(12),
		})
	}
	searchedStreams := []any{}
	for st := range searched {
		searchedStreams = append(searchedStreams, map[string]any{
			"logStreamName": st, "searchedCompletely": true,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"events": events, "searchedLogStreams": searchedStreams,
	})
}
