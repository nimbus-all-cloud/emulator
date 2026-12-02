package aws

// EventBridge (AWS Events) emulates rule, target, event-bus, and PutEvents
// control-plane/data-plane calls over the native AWSEvents JSON protocol.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

type eventBridgeService struct {
	svc
	startOnce sync.Once
	stopOnce  sync.Once
	stop      chan struct{}
	wg        sync.WaitGroup
}

func newEventBridge(d gateway.Deps) gateway.Service {
	return &eventBridgeService{svc: svc{deps: d}, stop: make(chan struct{})}
}
func (s *eventBridgeService) Provider() string { return "aws" }
func (s *eventBridgeService) Name() string     { return "events" }
func (s *eventBridgeService) Migrations() []db.Migration {
	return []db.Migration{{Name: "aws/events/001_init", SQL: `
CREATE TABLE IF NOT EXISTS aws_eventbridge_rules (
  workspace TEXT NOT NULL DEFAULT 'default', name TEXT NOT NULL,
  region TEXT NOT NULL DEFAULT '', attributes TEXT NOT NULL DEFAULT '{}',
  created_at TEXT, updated_at TEXT, PRIMARY KEY (workspace,name)
);
CREATE TABLE IF NOT EXISTS aws_eventbridge_targets (
  workspace TEXT NOT NULL DEFAULT 'default', rule_name TEXT NOT NULL,
  id TEXT NOT NULL, attributes TEXT NOT NULL DEFAULT '{}',
  created_at TEXT NOT NULL, updated_at TEXT NOT NULL,
  PRIMARY KEY (workspace,rule_name,id)
);
CREATE TABLE IF NOT EXISTS aws_eventbridge_events (
  workspace TEXT NOT NULL DEFAULT 'default', id TEXT NOT NULL,
  event_bus TEXT NOT NULL DEFAULT 'default', attributes TEXT NOT NULL DEFAULT '{}',
  created_at TEXT NOT NULL, PRIMARY KEY (workspace,id)
);
`}}
}
func (s *eventBridgeService) RegisterHTTP(mux *http.ServeMux) { mux.HandleFunc("POST /", s.serve) }

func (s *eventBridgeService) Start() error {
	s.startOnce.Do(func() {
		s.wg.Add(1)
		go s.scheduleLoop()
	})
	return nil
}

func (s *eventBridgeService) Close() {
	s.stopOnce.Do(func() { close(s.stop) })
	s.wg.Wait()
}

func (s *eventBridgeService) serve(w http.ResponseWriter, r *http.Request) {
	body := map[string]any{}
	if err := readJSONBody(r, &body); err != nil {
		jsonError(w, http.StatusBadRequest, "ValidationException", "invalid JSON body")
		return
	}
	switch targetOp(r) {
	case "PutRule":
		s.putRule(r.Context(), w, body)
	case "DescribeRule":
		s.describeRule(r.Context(), w, body)
	case "ListRules":
		s.listRules(r.Context(), w, body)
	case "DeleteRule":
		s.deleteRule(r.Context(), w, body)
	case "EnableRule", "DisableRule":
		s.setRuleState(r.Context(), w, body, targetOp(r) == "EnableRule")
	case "PutTargets":
		s.putTargets(r.Context(), w, body)
	case "ListTargetsByRule":
		s.listTargets(r.Context(), w, body)
	case "RemoveTargets":
		s.removeTargets(r.Context(), w, body)
	case "PutEvents":
		s.putEvents(r.Context(), w, body)
	case "CreateEventBus":
		s.createEventBus(r.Context(), w, body)
	case "DescribeEventBus":
		s.describeEventBus(r.Context(), w, body)
	case "ListEventBuses":
		s.listEventBuses(r.Context(), w)
	case "DeleteEventBus":
		s.deleteEventBus(r.Context(), w, body)
	case "TagResource", "UntagResource", "ListTagsForResource":
		s.tags(r.Context(), w, body, targetOp(r))
	default:
		jsonError(w, http.StatusBadRequest, "ValidationException", "unsupported EventBridge operation: "+targetOp(r))
	}
}

func eventBusName(body map[string]any) string {
	name := str(body["EventBusName"])
	if name == "" {
		return "default"
	}
	return awsNameFromARN(name)
}

func (s *eventBridgeService) ruleKey(body map[string]any) string {
	name := str(body["Name"])
	if name == "" {
		name = str(body["Rule"])
	}
	bus := eventBusName(body)
	if bus == "default" {
		return name
	}
	return bus + "/" + name
}

func (s *eventBridgeService) rule(ctx context.Context, body map[string]any) (*primaryRow, map[string]any) {
	row, _ := s.getPrimary(ctx, "aws_eventbridge_rules", s.ruleKey(body))
	if row == nil {
		return nil, nil
	}
	attrs := map[string]any{}
	unmarshalJSON(row.Attributes, &attrs)
	name := str(body["Name"])
	if name == "" {
		name = str(body["Rule"])
	}
	bus := eventBusName(body)
	if str(attrs["Name"]) == "" {
		attrs["Name"] = name
	}
	if str(attrs["EventBusName"]) == "" {
		attrs["EventBusName"] = bus
	}
	if str(attrs["Arn"]) == "" {
		path := name
		if bus != "default" {
			path = bus + "/" + name
		}
		attrs["Arn"] = arn("events", stringOr(row.Region, s.region()), "rule/"+path)
	}
	return row, attrs
}

func (s *eventBridgeService) putRule(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	name := str(body["Name"])
	if name == "" {
		jsonError(w, http.StatusBadRequest, "ValidationException", "Name is required")
		return
	}
	bus := eventBusName(body)
	key := s.ruleKey(body)
	_, existing := s.rule(ctx, body)
	createdAt := s.nowTS(ctx)
	if existing != nil {
		createdAt = stringOr(existing["CreatedAt"], createdAt)
	}
	rulePath := name
	if bus != "default" {
		rulePath = bus + "/" + name
	}
	ruleARN := arn("events", s.region(), "rule/"+rulePath)
	scheduleExpression := str(body["ScheduleExpression"])
	nextScheduledAt := ""
	triggerCount := 0
	if existing != nil {
		triggerCount = intOf(existing["TriggerCount"])
		if str(existing["ScheduleExpression"]) == scheduleExpression {
			nextScheduledAt = str(existing["NextScheduledAt"])
		}
	}
	if scheduleExpression != "" && nextScheduledAt == "" {
		next, err := nextEventSchedule(scheduleExpression, s.store().Now(ctx))
		if err != nil {
			jsonError(w, http.StatusBadRequest, "ValidationException", err.Error())
			return
		}
		nextScheduledAt = next.Format(time.RFC3339Nano)
	}
	rule := map[string]any{
		"Name": name, "Arn": ruleARN, "EventBusName": bus,
		"EventPattern": str(body["EventPattern"]), "ScheduleExpression": scheduleExpression,
		"State": stringOr(body["State"], "ENABLED"), "Description": str(body["Description"]),
		"RoleArn": str(body["RoleArn"]), "Tags": valueOr(body["Tags"], []any{}), "CreatedAt": createdAt,
		"NextScheduledAt": nextScheduledAt, "TriggerCount": triggerCount,
	}
	attrs, _ := marshalJSON(rule)
	if err := s.putPrimary(ctx, "aws_eventbridge_rules", key, s.region(), attrs, nil, nil); err != nil {
		jsonError(w, http.StatusInternalServerError, "InternalException", err.Error())
		return
	}
	s.register(ctx, "events", "rule", key, s.region(), rule)
	writeJSON(w, http.StatusOK, map[string]any{"RuleArn": ruleARN})
}

func (s *eventBridgeService) describeRule(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	_, rule := s.rule(ctx, body)
	if rule == nil {
		jsonError(w, http.StatusBadRequest, "ResourceNotFoundException", "rule not found")
		return
	}
	writeJSON(w, http.StatusOK, rule)
}

func (s *eventBridgeService) listRules(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	rows, err := s.listPrimary(ctx, "aws_eventbridge_rules")
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "InternalException", err.Error())
		return
	}
	bus := eventBusName(body)
	prefix := str(body["NamePrefix"])
	rules := []any{}
	for _, row := range rows {
		attrs := map[string]any{}
		unmarshalJSON(row.Attributes, &attrs)
		if stringOr(attrs["EventBusName"], "default") != bus || (prefix != "" && !strings.HasPrefix(str(attrs["Name"]), prefix)) {
			continue
		}
		rules = append(rules, attrs)
	}
	writeJSON(w, http.StatusOK, map[string]any{"Rules": rules})
}

func (s *eventBridgeService) deleteRule(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	key := s.ruleKey(body)
	if row, _ := s.getPrimary(ctx, "aws_eventbridge_rules", key); row == nil {
		jsonError(w, http.StatusBadRequest, "ResourceNotFoundException", "rule not found")
		return
	}
	_, _ = s.store().DB().Exec(s.store().Rebind(`DELETE FROM aws_eventbridge_targets WHERE workspace=? AND rule_name=?`), workspacectx.From(ctx), key)
	_ = s.deletePrimary(ctx, "aws_eventbridge_rules", key)
	s.deregister(ctx, "events", "rule", key)
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *eventBridgeService) setRuleState(ctx context.Context, w http.ResponseWriter, body map[string]any, enabled bool) {
	key := s.ruleKey(body)
	row, rule := s.rule(ctx, body)
	if row == nil {
		jsonError(w, http.StatusBadRequest, "ResourceNotFoundException", "rule not found")
		return
	}
	if enabled {
		rule["State"] = "ENABLED"
	} else {
		rule["State"] = "DISABLED"
	}
	attrs, _ := marshalJSON(rule)
	_ = s.putPrimary(ctx, "aws_eventbridge_rules", key, s.region(), attrs, nil, nil)
	s.register(ctx, "events", "rule", key, s.region(), rule)
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *eventBridgeService) putTargets(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	key := s.ruleKey(body)
	if row, _ := s.getPrimary(ctx, "aws_eventbridge_rules", key); row == nil {
		jsonError(w, http.StatusBadRequest, "ResourceNotFoundException", "rule not found")
		return
	}
	failed := []any{}
	for _, rawTarget := range asList(body["Targets"]) {
		target, _ := rawTarget.(map[string]any)
		id := str(target["Id"])
		if id == "" || str(target["Arn"]) == "" {
			failed = append(failed, map[string]any{"TargetId": id, "ErrorCode": "ValidationException", "ErrorMessage": "Id and Arn are required"})
			continue
		}
		attrs, _ := marshalJSON(target)
		now := s.nowTS(ctx)
		_, err := s.store().DB().Exec(s.store().Rebind(`INSERT INTO aws_eventbridge_targets(workspace,rule_name,id,attributes,created_at,updated_at)
			VALUES(?,?,?,?,?,?) ON CONFLICT(workspace,rule_name,id) DO UPDATE SET attributes=excluded.attributes,updated_at=excluded.updated_at`),
			workspacectx.From(ctx), key, id, attrs, now, now)
		if err != nil {
			failed = append(failed, map[string]any{"TargetId": id, "ErrorCode": "InternalException", "ErrorMessage": err.Error()})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"FailedEntryCount": len(failed), "FailedEntries": failed})
}

func (s *eventBridgeService) listTargets(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	key := s.ruleKey(body)
	rows, err := s.store().DB().Query(s.store().Rebind(`SELECT attributes FROM aws_eventbridge_targets WHERE workspace=? AND rule_name=? ORDER BY id`), workspacectx.From(ctx), key)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "InternalException", err.Error())
		return
	}
	defer rows.Close()
	targets := []any{}
	for rows.Next() {
		var attrs string
		_ = rows.Scan(&attrs)
		var target map[string]any
		unmarshalJSON(attrs, &target)
		targets = append(targets, target)
	}
	writeJSON(w, http.StatusOK, map[string]any{"Targets": targets})
}

func (s *eventBridgeService) removeTargets(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	key := s.ruleKey(body)
	failed := []any{}
	for _, id := range stringList(body["Ids"]) {
		if _, err := s.store().DB().Exec(s.store().Rebind(`DELETE FROM aws_eventbridge_targets WHERE workspace=? AND rule_name=? AND id=?`), workspacectx.From(ctx), key, id); err != nil {
			failed = append(failed, map[string]any{"TargetId": id, "ErrorCode": "InternalException"})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"FailedEntryCount": len(failed), "FailedEntries": failed})
}

func (s *eventBridgeService) putEvents(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	entries := []any{}
	failed := 0
	for _, rawEntry := range asList(body["Entries"]) {
		entry, _ := rawEntry.(map[string]any)
		if str(entry["Source"]) == "" || str(entry["DetailType"]) == "" || str(entry["Detail"]) == "" {
			entries = append(entries, map[string]any{"ErrorCode": "MalformedDetail", "ErrorMessage": "Source, DetailType and Detail are required"})
			failed++
			continue
		}
		id := uuid4()
		attrs, _ := marshalJSON(entry)
		_, err := s.store().DB().Exec(s.store().Rebind(`INSERT INTO aws_eventbridge_events(workspace,id,event_bus,attributes,created_at) VALUES(?,?,?,?,?)`),
			workspacectx.From(ctx), id, stringOr(entry["EventBusName"], "default"), attrs, s.nowTS(ctx))
		if err != nil {
			entries = append(entries, map[string]any{"ErrorCode": "InternalFailure", "ErrorMessage": err.Error()})
			failed++
		} else {
			entries = append(entries, map[string]any{"EventId": id})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"FailedEntryCount": failed, "Entries": entries})
}

func (s *eventBridgeService) createEventBus(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	name := str(body["Name"])
	if name == "" || name == "default" {
		jsonError(w, http.StatusBadRequest, "ValidationException", "custom event bus Name is required")
		return
	}
	if row, _, _ := s.controlPlaneResource(ctx, "events", "event_bus", name); row != nil {
		jsonError(w, http.StatusBadRequest, "ResourceAlreadyExistsException", "event bus already exists")
		return
	}
	attrs := map[string]any{"Name": name, "Arn": arn("events", s.region(), "event-bus/"+name), "Tags": valueOr(body["Tags"], []any{})}
	s.register(ctx, "events", "event_bus", name, s.region(), attrs)
	writeJSON(w, http.StatusOK, map[string]any{"EventBusArn": attrs["Arn"]})
}

func (s *eventBridgeService) describeEventBus(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	name := stringOr(body["Name"], "default")
	if name == "default" {
		writeJSON(w, http.StatusOK, map[string]any{"Name": "default", "Arn": arn("events", s.region(), "event-bus/default")})
		return
	}
	_, attrs, _ := s.controlPlaneResource(ctx, "events", "event_bus", awsNameFromARN(name))
	if attrs == nil {
		jsonError(w, http.StatusBadRequest, "ResourceNotFoundException", "event bus not found")
		return
	}
	writeJSON(w, http.StatusOK, attrs)
}

func (s *eventBridgeService) listEventBuses(ctx context.Context, w http.ResponseWriter) {
	items := []any{map[string]any{"Name": "default", "Arn": arn("events", s.region(), "event-bus/default")}}
	rows, _ := s.controlPlaneRows(ctx, "events", "event_bus")
	for _, row := range rows {
		items = append(items, controlPlaneAttrs(row))
	}
	writeJSON(w, http.StatusOK, map[string]any{"EventBuses": items})
}

func (s *eventBridgeService) deleteEventBus(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	name := awsNameFromARN(str(body["Name"]))
	if name == "default" {
		jsonError(w, http.StatusBadRequest, "OperationDisabledException", "default event bus cannot be deleted")
		return
	}
	if row, _, _ := s.controlPlaneResource(ctx, "events", "event_bus", name); row == nil {
		jsonError(w, http.StatusBadRequest, "ResourceNotFoundException", "event bus not found")
		return
	}
	_ = s.deleteControlPlaneResource(ctx, "events", "event_bus", name)
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *eventBridgeService) tags(ctx context.Context, w http.ResponseWriter, body map[string]any, operation string) {
	resourceARN := str(body["ResourceARN"])
	rows, _ := s.controlPlaneRows(ctx, "events", "")
	for _, row := range rows {
		attrs := controlPlaneAttrs(row)
		if fmt.Sprint(attrs["Arn"]) != resourceARN {
			continue
		}
		tags := asList(attrs["Tags"])
		if operation == "TagResource" {
			tags = append(tags, asList(body["Tags"])...)
		} else if operation == "UntagResource" {
			remove := map[string]bool{}
			for _, key := range stringList(body["TagKeys"]) {
				remove[key] = true
			}
			filtered := []any{}
			for _, tag := range tags {
				if !remove[mapString(tag, "Key")] {
					filtered = append(filtered, tag)
				}
			}
			tags = filtered
		}
		attrs["Tags"] = tags
		if row.Type == "rule" {
			encoded, _ := marshalJSON(attrs)
			_ = s.putPrimary(ctx, "aws_eventbridge_rules", row.Name, row.Region, encoded, nil, nil)
		}
		s.register(ctx, "events", row.Type, row.Name, row.Region, attrs)
		if operation == "ListTagsForResource" {
			writeJSON(w, http.StatusOK, map[string]any{"Tags": tags})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{})
		return
	}
	jsonError(w, http.StatusBadRequest, "ResourceNotFoundException", "resource not found")
}

// ---- deterministic scheduled rules ---------------------------------------

var rateSchedulePattern = regexp.MustCompile(`^rate\(([1-9][0-9]*) (minute|minutes|hour|hours|day|days)\)$`)

// nextEventSchedule implements the deterministic subset used by local tests:
// all EventBridge rate expressions plus six-field cron expressions whose
// minute/hour fields are either '*' or a concrete number. Day/month/year
// fields must be wildcards. Unsupported expressions fail at PutRule instead
// of silently never firing.
func nextEventSchedule(expression string, after time.Time) (time.Time, error) {
	expression = strings.TrimSpace(expression)
	if match := rateSchedulePattern.FindStringSubmatch(expression); match != nil {
		amount, _ := strconv.Atoi(match[1])
		unit := time.Minute
		switch strings.TrimSuffix(match[2], "s") {
		case "hour":
			unit = time.Hour
		case "day":
			unit = 24 * time.Hour
		}
		return after.UTC().Add(time.Duration(amount) * unit), nil
	}
	if strings.HasPrefix(expression, "cron(") && strings.HasSuffix(expression, ")") {
		fields := strings.Fields(strings.TrimSuffix(strings.TrimPrefix(expression, "cron("), ")"))
		if len(fields) != 6 || fields[2] != "*" || fields[3] != "*" || fields[4] != "?" || fields[5] != "*" {
			return time.Time{}, fmt.Errorf("unsupported ScheduleExpression: cron supports minute hour * * ? *")
		}
		minute, minuteAny, err := scheduleField(fields[0], 0, 59)
		if err != nil {
			return time.Time{}, err
		}
		hour, hourAny, err := scheduleField(fields[1], 0, 23)
		if err != nil {
			return time.Time{}, err
		}
		candidate := after.UTC().Truncate(time.Minute).Add(time.Minute)
		for attempts := 0; attempts < 366*24*60; attempts++ {
			if (minuteAny || candidate.Minute() == minute) && (hourAny || candidate.Hour() == hour) {
				return candidate, nil
			}
			candidate = candidate.Add(time.Minute)
		}
	}
	return time.Time{}, fmt.Errorf("unsupported ScheduleExpression: use rate(N minutes|hours|days) or cron(minute hour * * ? *)")
}

func scheduleField(value string, minimum, maximum int) (int, bool, error) {
	if value == "*" {
		return 0, true, nil
	}
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed < minimum || parsed > maximum {
		return 0, false, fmt.Errorf("invalid cron field %q", value)
	}
	return parsed, false, nil
}

func (s *eventBridgeService) scheduleLoop() {
	defer s.wg.Done()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-ticker.C:
			s.runDueSchedules()
		}
	}
}

type scheduledRuleRow struct {
	workspace, name, region, attributes string
}

func (s *eventBridgeService) runDueSchedules() {
	rows, err := s.store().DB().Query(`SELECT workspace,name,region,attributes FROM aws_eventbridge_rules ORDER BY workspace,name`)
	if err != nil {
		return
	}
	candidates := []scheduledRuleRow{}
	for rows.Next() {
		var candidate scheduledRuleRow
		if rows.Scan(&candidate.workspace, &candidate.name, &candidate.region, &candidate.attributes) == nil {
			candidates = append(candidates, candidate)
		}
	}
	rows.Close()
	for _, candidate := range candidates {
		s.claimDueSchedule(candidate)
	}
}

func (s *eventBridgeService) claimDueSchedule(candidate scheduledRuleRow) {
	attributes := map[string]any{}
	if json.Unmarshal([]byte(candidate.attributes), &attributes) != nil || str(attributes["State"]) != "ENABLED" {
		return
	}
	expression, nextRaw := str(attributes["ScheduleExpression"]), str(attributes["NextScheduledAt"])
	if expression == "" || nextRaw == "" {
		return
	}
	next, err := time.Parse(time.RFC3339Nano, nextRaw)
	if err != nil {
		return
	}
	ctx := workspacectx.With(context.Background(), candidate.workspace)
	now := s.store().Now(ctx).UTC()
	if now.Before(next) {
		return
	}
	due := []time.Time{}
	for !next.After(now) && len(due) < 100 {
		due = append(due, next)
		next, err = nextEventSchedule(expression, next)
		if err != nil {
			return
		}
	}
	if !next.After(now) {
		next, _ = nextEventSchedule(expression, now)
	}
	attributes["LastScheduledAt"] = due[len(due)-1].Format(time.RFC3339Nano)
	attributes["NextScheduledAt"] = next.Format(time.RFC3339Nano)
	attributes["TriggerCount"] = intOf(attributes["TriggerCount"]) + len(due)
	updated, err := json.Marshal(attributes)
	if err != nil {
		return
	}
	tx, err := s.store().DB().Begin()
	if err != nil {
		return
	}
	result, err := tx.Exec(s.store().Rebind(`UPDATE aws_eventbridge_rules SET attributes=?,updated_at=?
		WHERE workspace=? AND name=? AND attributes=?`), string(updated), s.nowTS(ctx), candidate.workspace, candidate.name, candidate.attributes)
	if err != nil {
		tx.Rollback()
		return
	}
	affected, _ := result.RowsAffected()
	if affected != 1 {
		tx.Rollback()
		return
	}
	for _, scheduledAt := range due {
		detail, _ := json.Marshal(map[string]any{"rule": attributes["Name"], "scheduled_at": scheduledAt.Format(time.RFC3339Nano)})
		event := map[string]any{
			"Source": "nimbus.scheduler", "DetailType": "Scheduled Event", "Detail": string(detail),
			"Resources": []any{attributes["Arn"]}, "Time": scheduledAt.Format(time.RFC3339Nano),
		}
		eventJSON, _ := json.Marshal(event)
		if _, err := tx.Exec(s.store().Rebind(`INSERT INTO aws_eventbridge_events(workspace,id,event_bus,attributes,created_at)
			VALUES(?,?,?,?,?)`), candidate.workspace, uuid4(), stringOr(attributes["EventBusName"], "default"), string(eventJSON), scheduledAt.Format(time.RFC3339Nano)); err != nil {
			tx.Rollback()
			return
		}
	}
	if tx.Commit() != nil {
		return
	}
	s.register(ctx, "events", "rule", candidate.name, candidate.region, attributes)
}
