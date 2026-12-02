package aws

// Step Functions emulates the AWSStepFunctions JSON protocol. State-machine
// and execution lifecycles are durable and workspace-local. Executions finish
// synchronously with deterministic output so test suites do not need a worker
// process or polling races.

import (
	"context"
	"net/http"
	"strings"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
)

type stepFunctionsService struct{ svc }

func newStepFunctions(d gateway.Deps) gateway.Service { return &stepFunctionsService{svc{deps: d}} }
func (s *stepFunctionsService) Provider() string      { return "aws" }
func (s *stepFunctionsService) Name() string          { return "stepfunctions" }
func (s *stepFunctionsService) Migrations() []db.Migration {
	return []db.Migration{{Name: "aws/stepfunctions/001_init", SQL: `
CREATE TABLE IF NOT EXISTS aws_sfn_state_machines (
  workspace TEXT NOT NULL DEFAULT 'default', name TEXT NOT NULL,
  region TEXT NOT NULL DEFAULT '', attributes TEXT NOT NULL DEFAULT '{}',
  created_at TEXT, updated_at TEXT, PRIMARY KEY (workspace,name)
);
CREATE TABLE IF NOT EXISTS aws_sfn_executions (
  workspace TEXT NOT NULL DEFAULT 'default', name TEXT NOT NULL,
  region TEXT NOT NULL DEFAULT '', attributes TEXT NOT NULL DEFAULT '{}',
  created_at TEXT, updated_at TEXT, PRIMARY KEY (workspace,name)
);
CREATE INDEX IF NOT EXISTS idx_aws_sfn_executions_machine
  ON aws_sfn_executions(workspace,region);
`}}
}
func (s *stepFunctionsService) RegisterHTTP(mux *http.ServeMux) {
	mux.HandleFunc("POST /", s.serve)
}

func (s *stepFunctionsService) serve(w http.ResponseWriter, r *http.Request) {
	body := map[string]any{}
	if err := readJSONBody(r, &body); err != nil {
		jsonError(w, http.StatusBadRequest, "InvalidDefinition", "invalid JSON body")
		return
	}
	switch targetOp(r) {
	case "CreateStateMachine":
		s.createStateMachine(r.Context(), w, body)
	case "DescribeStateMachine":
		s.describeStateMachine(r.Context(), w, body)
	case "ListStateMachines":
		s.listStateMachines(r.Context(), w)
	case "UpdateStateMachine":
		s.updateStateMachine(r.Context(), w, body)
	case "DeleteStateMachine":
		s.deleteStateMachine(r.Context(), w, body)
	case "StartExecution", "StartSyncExecution":
		s.startExecution(r.Context(), w, body, targetOp(r) == "StartSyncExecution")
	case "DescribeExecution":
		s.describeExecution(r.Context(), w, body)
	case "ListExecutions":
		s.listExecutions(r.Context(), w, body)
	case "StopExecution":
		s.stopExecution(r.Context(), w, body)
	case "GetExecutionHistory":
		s.getExecutionHistory(r.Context(), w, body)
	case "TagResource", "UntagResource", "ListTagsForResource":
		s.tags(r.Context(), w, body, targetOp(r))
	default:
		jsonError(w, http.StatusBadRequest, "InvalidArn", "unsupported Step Functions operation: "+targetOp(r))
	}
}

func (s *stepFunctionsService) stateMachineARN(name string) string {
	return arn("states", s.region(), "stateMachine:"+name)
}

func stateMachineName(identifier string) string {
	if index := strings.LastIndex(identifier, ":stateMachine:"); index >= 0 {
		return identifier[index+len(":stateMachine:"):]
	}
	return identifier
}

func (s *stepFunctionsService) stateMachine(ctx context.Context, identifier string) (*primaryRow, map[string]any) {
	row, _ := s.getPrimary(ctx, "aws_sfn_state_machines", stateMachineName(identifier))
	if row == nil {
		return nil, nil
	}
	attrs := map[string]any{}
	unmarshalJSON(row.Attributes, &attrs)
	if str(attrs["name"]) == "" {
		attrs["name"] = row.Name
	}
	if str(attrs["stateMachineArn"]) == "" {
		attrs["stateMachineArn"] = arn("states", stringOr(row.Region, s.region()), "stateMachine:"+row.Name)
	}
	if str(attrs["status"]) == "" {
		attrs["status"] = "ACTIVE"
	}
	if str(attrs["type"]) == "" {
		attrs["type"] = "STANDARD"
	}
	return row, attrs
}

func (s *stepFunctionsService) createStateMachine(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	name := str(body["name"])
	if name == "" || str(body["definition"]) == "" || str(body["roleArn"]) == "" {
		jsonError(w, http.StatusBadRequest, "InvalidDefinition", "name, definition and roleArn are required")
		return
	}
	if row, _ := s.stateMachine(ctx, name); row != nil {
		jsonError(w, http.StatusBadRequest, "StateMachineAlreadyExists", "state machine already exists")
		return
	}
	now := s.store().Now(ctx)
	metadata := map[string]any{
		"name": name, "stateMachineArn": s.stateMachineARN(name), "definition": str(body["definition"]),
		"roleArn": str(body["roleArn"]), "type": stringOr(body["type"], "STANDARD"),
		"status": "ACTIVE", "creationDate": float64(now.Unix()), "loggingConfiguration": valueOr(body["loggingConfiguration"], map[string]any{"level": "OFF"}),
		"tracingConfiguration": valueOr(body["tracingConfiguration"], map[string]any{"enabled": false}), "tags": valueOr(body["tags"], []any{}),
	}
	encoded, _ := marshalJSON(metadata)
	if err := s.putPrimary(ctx, "aws_sfn_state_machines", name, s.region(), encoded, nil, nil); err != nil {
		jsonError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	s.register(ctx, "stepfunctions", "state_machine", name, s.region(), metadata)
	writeJSON(w, http.StatusOK, map[string]any{"stateMachineArn": metadata["stateMachineArn"], "creationDate": metadata["creationDate"]})
}

func (s *stepFunctionsService) describeStateMachine(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	_, metadata := s.stateMachine(ctx, str(body["stateMachineArn"]))
	if metadata == nil {
		jsonError(w, http.StatusBadRequest, "StateMachineDoesNotExist", "state machine does not exist")
		return
	}
	writeJSON(w, http.StatusOK, metadata)
}

func (s *stepFunctionsService) listStateMachines(ctx context.Context, w http.ResponseWriter) {
	rows, err := s.listPrimary(ctx, "aws_sfn_state_machines")
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	items := []any{}
	for _, row := range rows {
		metadata := map[string]any{}
		unmarshalJSON(row.Attributes, &metadata)
		items = append(items, map[string]any{
			"name": row.Name, "stateMachineArn": s.stateMachineARN(row.Name),
			"type": stringOr(metadata["type"], "STANDARD"), "creationDate": metadata["creationDate"],
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"stateMachines": items})
}

func (s *stepFunctionsService) updateStateMachine(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	row, metadata := s.stateMachine(ctx, str(body["stateMachineArn"]))
	if row == nil {
		jsonError(w, http.StatusBadRequest, "StateMachineDoesNotExist", "state machine does not exist")
		return
	}
	for _, key := range []string{"definition", "roleArn", "loggingConfiguration", "tracingConfiguration"} {
		if value, exists := body[key]; exists {
			metadata[key] = value
		}
	}
	updated := s.store().Now(ctx)
	metadata["updateDate"] = float64(updated.Unix())
	encoded, _ := marshalJSON(metadata)
	if err := s.putPrimary(ctx, "aws_sfn_state_machines", row.Name, row.Region, encoded, nil, nil); err != nil {
		jsonError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	s.register(ctx, "stepfunctions", "state_machine", row.Name, row.Region, metadata)
	writeJSON(w, http.StatusOK, map[string]any{"updateDate": metadata["updateDate"], "revisionId": uuid4()})
}

func (s *stepFunctionsService) deleteStateMachine(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	row, _ := s.stateMachine(ctx, str(body["stateMachineArn"]))
	if row == nil {
		jsonError(w, http.StatusBadRequest, "StateMachineDoesNotExist", "state machine does not exist")
		return
	}
	executions, _ := s.listPrimary(ctx, "aws_sfn_executions")
	for _, execution := range executions {
		if execution.Region == row.Name {
			_ = s.deletePrimary(ctx, "aws_sfn_executions", execution.Name)
			s.deregister(ctx, "stepfunctions", "execution", execution.Name)
		}
	}
	_ = s.deletePrimary(ctx, "aws_sfn_state_machines", row.Name)
	s.deregister(ctx, "stepfunctions", "state_machine", row.Name)
	writeJSON(w, http.StatusOK, map[string]any{})
}

func executionNameFromARN(identifier string) string {
	if index := strings.LastIndex(identifier, ":execution:"); index >= 0 {
		parts := strings.Split(identifier[index+len(":execution:"):], ":")
		if len(parts) > 1 {
			return parts[len(parts)-1]
		}
	}
	return identifier
}

func (s *stepFunctionsService) execution(ctx context.Context, arnValue string) (*primaryRow, map[string]any) {
	row, _ := s.getPrimary(ctx, "aws_sfn_executions", arnValue)
	if row == nil {
		return nil, nil
	}
	attrs := map[string]any{}
	unmarshalJSON(row.Attributes, &attrs)
	return row, attrs
}

func (s *stepFunctionsService) startExecution(ctx context.Context, w http.ResponseWriter, body map[string]any, synchronous bool) {
	machineRow, machine := s.stateMachine(ctx, str(body["stateMachineArn"]))
	if machineRow == nil {
		jsonError(w, http.StatusBadRequest, "StateMachineDoesNotExist", "state machine does not exist")
		return
	}
	name := str(body["name"])
	if name == "" {
		name = uuid4()
	}
	executionARN := arn("states", s.region(), "execution:"+machineRow.Name+":"+name)
	if row, _ := s.execution(ctx, executionARN); row != nil {
		jsonError(w, http.StatusBadRequest, "ExecutionAlreadyExists", "execution already exists")
		return
	}
	now := s.store().Now(ctx)
	input := stringOr(body["input"], "{}")
	output := input
	metadata := map[string]any{
		"executionArn": executionARN, "stateMachineArn": machine["stateMachineArn"], "name": name,
		"status": "SUCCEEDED", "startDate": float64(now.Unix()), "stopDate": float64(now.Unix()),
		"input": input, "inputDetails": map[string]any{"included": true},
		"output": output, "outputDetails": map[string]any{"included": true}, "simulated": true,
	}
	encoded, _ := marshalJSON(metadata)
	if err := s.putPrimary(ctx, "aws_sfn_executions", executionARN, machineRow.Name, encoded, nil, nil); err != nil {
		jsonError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	s.register(ctx, "stepfunctions", "execution", executionARN, s.region(), metadata)
	response := map[string]any{"executionArn": executionARN, "startDate": metadata["startDate"]}
	if synchronous {
		for _, key := range []string{"status", "stopDate", "input", "inputDetails", "output", "outputDetails"} {
			response[key] = metadata[key]
		}
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *stepFunctionsService) describeExecution(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	_, metadata := s.execution(ctx, str(body["executionArn"]))
	if metadata == nil {
		jsonError(w, http.StatusBadRequest, "ExecutionDoesNotExist", "execution does not exist")
		return
	}
	writeJSON(w, http.StatusOK, metadata)
}

func (s *stepFunctionsService) listExecutions(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	machineName := stateMachineName(str(body["stateMachineArn"]))
	rows, err := s.listPrimary(ctx, "aws_sfn_executions")
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	items := []any{}
	for _, row := range rows {
		if machineName != "" && row.Region != machineName {
			continue
		}
		metadata := map[string]any{}
		unmarshalJSON(row.Attributes, &metadata)
		if status := str(body["statusFilter"]); status != "" && str(metadata["status"]) != status {
			continue
		}
		items = append(items, map[string]any{
			"executionArn": row.Name, "stateMachineArn": metadata["stateMachineArn"],
			"name": executionNameFromARN(row.Name), "status": metadata["status"],
			"startDate": metadata["startDate"], "stopDate": metadata["stopDate"],
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"executions": items})
}

func (s *stepFunctionsService) stopExecution(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	row, metadata := s.execution(ctx, str(body["executionArn"]))
	if row == nil {
		jsonError(w, http.StatusBadRequest, "ExecutionDoesNotExist", "execution does not exist")
		return
	}
	now := s.store().Now(ctx)
	metadata["status"], metadata["stopDate"] = "ABORTED", float64(now.Unix())
	metadata["error"], metadata["cause"] = str(body["error"]), str(body["cause"])
	encoded, _ := marshalJSON(metadata)
	_ = s.putPrimary(ctx, "aws_sfn_executions", row.Name, row.Region, encoded, nil, nil)
	s.register(ctx, "stepfunctions", "execution", row.Name, s.region(), metadata)
	writeJSON(w, http.StatusOK, map[string]any{"stopDate": metadata["stopDate"]})
}

func (s *stepFunctionsService) getExecutionHistory(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	_, metadata := s.execution(ctx, str(body["executionArn"]))
	if metadata == nil {
		jsonError(w, http.StatusBadRequest, "ExecutionDoesNotExist", "execution does not exist")
		return
	}
	events := []any{
		map[string]any{"timestamp": metadata["startDate"], "type": "ExecutionStarted", "id": 1, "executionStartedEventDetails": map[string]any{"input": metadata["input"], "inputDetails": map[string]any{"truncated": false}, "roleArn": ""}},
	}
	if str(metadata["status"]) == "ABORTED" {
		events = append(events, map[string]any{"timestamp": metadata["stopDate"], "type": "ExecutionAborted", "id": 2, "previousEventId": 1, "executionAbortedEventDetails": map[string]any{"error": metadata["error"], "cause": metadata["cause"]}})
	} else {
		events = append(events, map[string]any{"timestamp": metadata["stopDate"], "type": "ExecutionSucceeded", "id": 2, "previousEventId": 1, "executionSucceededEventDetails": map[string]any{"output": metadata["output"], "outputDetails": map[string]any{"truncated": false}}})
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

func (s *stepFunctionsService) tags(ctx context.Context, w http.ResponseWriter, body map[string]any, operation string) {
	row, metadata := s.stateMachine(ctx, str(body["resourceArn"]))
	if row == nil {
		jsonError(w, http.StatusBadRequest, "StateMachineDoesNotExist", "state machine does not exist")
		return
	}
	tags := asList(metadata["tags"])
	if operation == "TagResource" {
		tags = append(tags, asList(body["tags"])...)
	} else if operation == "UntagResource" {
		remove := map[string]bool{}
		for _, key := range stringList(body["tagKeys"]) {
			remove[key] = true
		}
		filtered := []any{}
		for _, tag := range tags {
			if !remove[mapString(tag, "key")] {
				filtered = append(filtered, tag)
			}
		}
		tags = filtered
	}
	metadata["tags"] = tags
	encoded, _ := marshalJSON(metadata)
	_ = s.putPrimary(ctx, "aws_sfn_state_machines", row.Name, row.Region, encoded, nil, nil)
	s.register(ctx, "stepfunctions", "state_machine", row.Name, row.Region, metadata)
	if operation == "ListTagsForResource" {
		writeJSON(w, http.StatusOK, map[string]any{"tags": tags})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}
