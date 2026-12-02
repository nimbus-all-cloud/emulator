package fidelity

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"
	"net/http"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/internalcall"
	"github.com/nimbus-all-cloud/emulator/pkg/sanitize"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
	"github.com/nimbus-all-cloud/emulator/pkg/workspaces"
)

type replayResponseWriter struct {
	header http.Header
	status int
	total  int64
	digest hash.Hash
	prefix bytes.Buffer
}

func newReplayResponseWriter() *replayResponseWriter {
	return &replayResponseWriter{header: make(http.Header), digest: sha256.New()}
}

func (writer *replayResponseWriter) Header() http.Header { return writer.header }
func (writer *replayResponseWriter) WriteHeader(status int) {
	if writer.status == 0 {
		writer.status = status
	}
}
func (writer *replayResponseWriter) Write(body []byte) (int, error) {
	if writer.status == 0 {
		writer.status = http.StatusOK
	}
	_, _ = writer.digest.Write(body)
	writer.total += int64(len(body))
	remaining := sanitize.MaxPayloadBytes + 1 - writer.prefix.Len()
	if remaining > 0 {
		if len(body) > remaining {
			_, _ = writer.prefix.Write(body[:remaining])
		} else {
			_, _ = writer.prefix.Write(body)
		}
	}
	return len(body), nil
}

func (writer *replayResponseWriter) payload() sanitize.Payload {
	return sanitize.PayloadPrefix(writer.prefix.Bytes(), writer.total, hex.EncodeToString(writer.digest.Sum(nil)), writer.header.Get("Content-Type"))
}

func (e *Engine) createReplayRun(ctx context.Context, capture Capture, isolated bool, target string) (ReplayRun, error) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	run := ReplayRun{
		ID: fidelityID("replay_"), Workspace: workspacectx.From(ctx), CaptureID: capture.ID,
		Status: "running", Isolated: isolated, TargetWorkspace: target, StartedBy: actor(ctx), StartedAt: now,
	}
	_, err := e.store.DB().ExecContext(ctx, e.store.Rebind(`INSERT INTO fidelity_replay_runs
		(workspace,id,capture_id,status,isolated,target_workspace,total,matched,mismatched,skipped,errors,
		started_by,started_at,completed_at,error) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`), run.Workspace, run.ID,
		run.CaptureID, run.Status, boolInt(run.Isolated), run.TargetWorkspace, 0, 0, 0, 0, 0,
		run.StartedBy, run.StartedAt, "", "")
	return run, err
}

func (e *Engine) finishReplayRun(ctx context.Context, run ReplayRun) (ReplayRun, error) {
	run.CompletedAt = time.Now().UTC().Format(time.RFC3339Nano)
	_, err := e.store.DB().ExecContext(ctx, e.store.Rebind(`UPDATE fidelity_replay_runs SET
		status=?,total=?,matched=?,mismatched=?,skipped=?,errors=?,completed_at=?,error=? WHERE workspace=? AND id=?`),
		run.Status, run.Total, run.Matched, run.Mismatched, run.Skipped, run.Errors, run.CompletedAt,
		trim(run.Error, 2048), run.Workspace, run.ID)
	return run, err
}

func (e *Engine) persistDiff(ctx context.Context, diff ReplayDiff) error {
	raw, _ := json.Marshal(diff.Differences)
	return e.store.DB().QueryRowContext(ctx, e.store.Rebind(`INSERT INTO fidelity_diffs
		(workspace,run_id,interaction_id,seq,outcome,expected_status,actual_status,expected_sha256,
		actual_sha256,differences,latency_ms,error,created_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?) RETURNING id`),
		diff.Workspace, diff.RunID, diff.InteractionID, diff.Sequence, diff.Outcome, diff.ExpectedStatus,
		diff.ActualStatus, diff.ExpectedSHA256, diff.ActualSHA256, string(raw), diff.LatencyMS,
		trim(diff.Error, 2048), diff.CreatedAt).Scan(&diff.ID)
}

func (e *Engine) recordReplayDiff(ctx context.Context, run *ReplayRun, diff ReplayDiff) {
	if err := e.persistDiff(ctx, diff); err != nil {
		run.Errors++
		if run.Error == "" {
			run.Error = "persist replay diff: " + err.Error()
		}
	}
}

func (e *Engine) Replay(ctx context.Context, captureID string, input ReplayInput) (ReplayRun, error) {
	if e.replayHandler == nil {
		return ReplayRun{}, fmt.Errorf("replay handler is unavailable")
	}
	capture, err := e.GetCapture(ctx, captureID)
	if err != nil {
		return ReplayRun{}, err
	}
	if capture.Status != "stopped" {
		return ReplayRun{}, fmt.Errorf("capture must be stopped before replay")
	}
	interactions, err := e.ListInteractions(ctx, captureID)
	if err != nil {
		return ReplayRun{}, err
	}
	isolated := true
	if input.Isolated != nil {
		isolated = *input.Isolated
	}
	sourceWorkspace := workspacectx.From(ctx)
	target := sourceWorkspace
	manager := workspaces.New(e.store)
	if isolated {
		if strings.TrimSpace(input.TargetWorkspace) != "" {
			return ReplayRun{}, fmt.Errorf("target_workspace is not accepted for isolated replay")
		}
		target = "replay-" + fidelityID("")[:20]
		if _, err := manager.Create(target, "Fidelity replay", "Disposable isolated cassette replay", ""); err != nil {
			return ReplayRun{}, fmt.Errorf("create replay workspace: %w", err)
		}
	} else if input.TargetWorkspace != "" && input.TargetWorkspace != sourceWorkspace {
		return ReplayRun{}, fmt.Errorf("in-place replay target must be the selected workspace")
	}
	run, err := e.createReplayRun(ctx, capture, isolated, target)
	if err != nil {
		if isolated {
			_ = manager.Delete(target)
		}
		return ReplayRun{}, err
	}
	cleaned := false
	cleanup := func() {
		if cleaned {
			return
		}
		cleaned = true
		if isolated {
			if err := manager.Delete(target); err != nil {
				run.Errors++
				run.Error = "purge replay workspace: " + err.Error()
			}
		}
	}
	defer func() {
		if run.Status == "running" {
			cleanup()
		}
	}()

	for _, interaction := range interactions {
		run.Total++
		diff := ReplayDiff{
			Workspace: sourceWorkspace, RunID: run.ID, InteractionID: interaction.ID, Sequence: interaction.Sequence,
			ExpectedStatus: interaction.ResponseStatus, ExpectedSHA256: interaction.Response.SHA256,
			CreatedAt: time.Now().UTC().Format(time.RFC3339Nano), Differences: []Difference{},
		}
		if interaction.Request.Omitted || interaction.Request.Truncated {
			diff.Outcome, diff.Error = "skipped", "request payload was omitted or truncated"
			run.Skipped++
			e.recordReplayDiff(ctx, &run, diff)
			continue
		}
		rawURL := "http://nimbus/" + interaction.Provider + interaction.Path
		if interaction.Query != "" {
			rawURL += "?" + interaction.Query
		}
		request, err := http.NewRequest(interaction.Method, rawURL, strings.NewReader(interaction.Request.Text))
		if err != nil {
			diff.Outcome, diff.Error = "error", err.Error()
			run.Errors++
			e.recordReplayDiff(ctx, &run, diff)
			continue
		}
		for key, values := range interaction.RequestHeaders {
			for _, value := range values {
				request.Header.Add(key, value)
			}
		}
		request.Header.Set(workspacectx.Header, target)
		replayContext := workspacectx.With(ctx, target)
		replayContext = workspacectx.WithIdentity(replayContext, workspacectx.Identity{Principal: "fidelity:" + actor(ctx), Role: "admin"})
		replayContext = internalcall.WithTrusted(replayContext)
		request = request.WithContext(replayContext)
		writer := newReplayResponseWriter()
		started := time.Now()
		e.replayHandler.ServeHTTP(writer, request)
		diff.LatencyMS = time.Since(started).Milliseconds()
		if writer.status == 0 {
			writer.status = http.StatusOK
		}
		actualPayload := writer.payload()
		diff.ActualStatus, diff.ActualSHA256 = writer.status, actualPayload.SHA256
		diff.Differences = compareInteraction(interaction, writer.status, sanitize.Headers(writer.header), actualPayload, capture)
		if len(diff.Differences) == 0 {
			diff.Outcome = "matched"
			run.Matched++
		} else {
			diff.Outcome = "mismatched"
			run.Mismatched++
		}
		e.recordReplayDiff(ctx, &run, diff)
	}
	cleanup()
	run.Status = "completed"
	if run.Error != "" {
		run.Status = "failed"
	}
	return e.finishReplayRun(ctx, run)
}

func scanReplayRun(scanner interface{ Scan(...any) error }) (ReplayRun, error) {
	var run ReplayRun
	var isolated int
	err := scanner.Scan(&run.ID, &run.Workspace, &run.CaptureID, &run.Status, &isolated, &run.TargetWorkspace,
		&run.Total, &run.Matched, &run.Mismatched, &run.Skipped, &run.Errors, &run.StartedBy,
		&run.StartedAt, &run.CompletedAt, &run.Error)
	run.Isolated = isolated != 0
	return run, err
}

const replayColumns = `id,workspace,capture_id,status,isolated,target_workspace,total,matched,mismatched,skipped,
	errors,started_by,started_at,completed_at,error`

func (e *Engine) GetReplayRun(ctx context.Context, id string) (ReplayRun, error) {
	return scanReplayRun(e.store.DB().QueryRowContext(ctx, e.store.Rebind(`SELECT `+replayColumns+`
		FROM fidelity_replay_runs WHERE workspace=? AND id=?`), workspacectx.From(ctx), id))
}

func (e *Engine) ListReplayRuns(ctx context.Context, limit int) ([]ReplayRun, error) {
	if limit < 1 || limit > 500 {
		limit = 100
	}
	rows, err := e.store.DB().QueryContext(ctx, e.store.Rebind(`SELECT `+replayColumns+`
		FROM fidelity_replay_runs WHERE workspace=? ORDER BY started_at DESC,id LIMIT ?`), workspacectx.From(ctx), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []ReplayRun{}
	for rows.Next() {
		run, err := scanReplayRun(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, run)
	}
	return result, rows.Err()
}

func scanReplayDiff(scanner interface{ Scan(...any) error }) (ReplayDiff, error) {
	var diff ReplayDiff
	var raw string
	err := scanner.Scan(&diff.ID, &diff.Workspace, &diff.RunID, &diff.InteractionID, &diff.Sequence,
		&diff.Outcome, &diff.ExpectedStatus, &diff.ActualStatus, &diff.ExpectedSHA256,
		&diff.ActualSHA256, &raw, &diff.LatencyMS, &diff.Error, &diff.CreatedAt)
	if err == nil {
		_ = json.Unmarshal([]byte(raw), &diff.Differences)
		if diff.Differences == nil {
			diff.Differences = []Difference{}
		}
	}
	return diff, err
}

func (e *Engine) ListReplayDiffs(ctx context.Context, runID string) ([]ReplayDiff, error) {
	rows, err := e.store.DB().QueryContext(ctx, e.store.Rebind(`SELECT id,workspace,run_id,interaction_id,seq,
		outcome,expected_status,actual_status,expected_sha256,actual_sha256,differences,latency_ms,error,created_at
		FROM fidelity_diffs WHERE workspace=? AND run_id=? ORDER BY seq`), workspacectx.From(ctx), runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []ReplayDiff{}
	for rows.Next() {
		diff, err := scanReplayDiff(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, diff)
	}
	return result, rows.Err()
}
