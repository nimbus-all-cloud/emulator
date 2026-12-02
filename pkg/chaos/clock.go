package chaos

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/cluster"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

// clockState is the deterministic-clock configuration. Exactly one of three
// modes:
//
//   - real time (Rate == 1, !Frozen): no workspace evaluator is installed.
//   - frozen (Frozen): Store.Now constantly returns FrozenTime in this workspace.
//   - scaled (Rate != 1): Store.Now returns Anchor + Rate*(realNow -
//     AnchorReal) — time runs at Rate speed from the anchor.
type clockState struct {
	Frozen     bool
	FrozenTime time.Time
	Rate       float64
	Anchor     time.Time
	AnchorReal time.Time
}

func realClock() clockState { return clockState{Rate: 1} }

// now evaluates st at real time realNow.
func (s clockState) now(realNow time.Time) time.Time {
	switch {
	case s.Frozen:
		return s.FrozenTime
	case s.Rate > 0 && s.Rate != 1:
		return s.Anchor.Add(time.Duration(float64(realNow.Sub(s.AnchorReal)) * s.Rate))
	default:
		return realNow.UTC()
	}
}

// ClockStatus is the GET /api/v1/chaos/clock response.
type ClockStatus struct {
	Workspace string  `json:"workspace"`
	Frozen    bool    `json:"frozen"`
	Time      string  `json:"time"` // current clock value, RFC3339
	Rate      float64 `json:"rate"`
}

// Clock returns the current clock state.
func (e *Engine) Clock() ClockStatus {
	return e.ClockContext(context.Background())
}

func (e *Engine) ClockContext(ctx context.Context) ClockStatus {
	workspace := workspacectx.From(ctx)
	e.mu.Lock()
	st, ok := e.clocks[workspace]
	e.mu.Unlock()
	if !ok {
		st = realClock()
	}
	return ClockStatus{
		Workspace: workspace,
		Frozen:    st.Frozen,
		Time:      st.now(time.Now()).UTC().Format(time.RFC3339Nano),
		Rate:      st.Rate,
	}
}

// SetClock installs a frozen or scaled clock. When frozen, at is the
// constant time (real now when zero). When not frozen, rate scales time
// from the anchor at (real now when zero); rate <= 0 means real time.
// The state is persisted in chaos_clock and applied only to this workspace.
func (e *Engine) SetClock(frozen bool, at time.Time, rate float64) error {
	return e.SetClockContext(context.Background(), frozen, at, rate)
}

func (e *Engine) SetClockContext(ctx context.Context, frozen bool, at time.Time, rate float64) error {
	workspace := workspacectx.From(ctx)
	realNow := time.Now()
	if at.IsZero() {
		at = realNow.UTC()
	}
	var st clockState
	switch {
	case frozen:
		st = clockState{Frozen: true, FrozenTime: at.UTC(), Rate: 1}
	case rate > 0 && rate != 1:
		st = clockState{Rate: rate, Anchor: at.UTC(), AnchorReal: realNow}
	default:
		st = realClock()
	}

	if _, err := e.store.DB().Exec(e.store.Rebind(`INSERT INTO chaos_clock
		(workspace, id, frozen, frozen_time, rate) VALUES (?, 1, ?, ?, ?)
		ON CONFLICT(workspace, id) DO UPDATE SET
			frozen=excluded.frozen, frozen_time=excluded.frozen_time,
			rate=excluded.rate`),
		workspace, boolInt(st.Frozen), persistedAnchor(st), st.Rate); err != nil {
		return fmt.Errorf("chaos: persist clock: %w", err)
	}

	e.mu.Lock()
	e.clocks[workspace] = st
	e.mu.Unlock()
	e.applyClock(workspace, st)
	e.notify(ctx, cluster.TopicChaosClock, map[string]any{"operation": "set"})
	return nil
}

// ResetClock deletes the persisted clock state and restores real time.
func (e *Engine) ResetClock() error {
	return e.ResetClockContext(context.Background())
}

func (e *Engine) ResetClockContext(ctx context.Context) error {
	workspace := workspacectx.From(ctx)
	if _, err := e.store.DB().Exec(e.store.Rebind(
		`DELETE FROM chaos_clock WHERE workspace = ? AND id = 1`), workspace); err != nil {
		return fmt.Errorf("chaos: reset clock: %w", err)
	}
	e.mu.Lock()
	delete(e.clocks, workspace)
	e.mu.Unlock()
	e.store.SetWorkspaceClock(workspace, nil)
	e.notify(ctx, cluster.TopicChaosClock, map[string]any{"operation": "reset"})
	return nil
}

// refreshClock re-reads one workspace after a cluster notification. The
// database row is the source of truth, so notifications may be coalesced or
// delivered more than once safely.
func (e *Engine) refreshClock(workspace string) error {
	if workspace == "" {
		workspace = workspacectx.DefaultName
	}
	var frozen int
	var frozenTime string
	var rate float64
	err := e.store.DB().QueryRow(e.store.Rebind(`SELECT frozen,frozen_time,rate
		FROM chaos_clock WHERE workspace = ? AND id = 1`), workspace).Scan(&frozen, &frozenTime, &rate)
	if err == sql.ErrNoRows {
		e.mu.Lock()
		delete(e.clocks, workspace)
		e.mu.Unlock()
		e.store.SetWorkspaceClock(workspace, nil)
		return nil
	}
	if err != nil {
		return err
	}
	st, err := decodeClockState(frozen, frozenTime, rate)
	if err != nil {
		return err
	}
	e.mu.Lock()
	e.clocks[workspace] = st
	e.mu.Unlock()
	e.applyClock(workspace, st)
	return nil
}

// applyClock attaches an evaluator to one workspace without changing the
// process wall clock or any other workspace.
func (e *Engine) applyClock(workspace string, st clockState) {
	if !st.Frozen && (st.Rate <= 0 || st.Rate == 1) {
		e.store.SetWorkspaceClock(workspace, nil)
		return
	}
	e.store.SetWorkspaceClock(workspace, st.now)
}

// loadClocks reads every persisted workspace clock.
func (e *Engine) loadClocks() (map[string]clockState, error) {
	rows, err := e.store.DB().Query(`SELECT workspace, frozen, frozen_time, rate FROM chaos_clock WHERE id = 1`)
	if err != nil {
		return nil, fmt.Errorf("chaos: load clocks: %w", err)
	}
	defer rows.Close()
	out := map[string]clockState{}
	for rows.Next() {
		var workspace, frozenTime string
		var frozen int
		var rate float64
		if err := rows.Scan(&workspace, &frozen, &frozenTime, &rate); err != nil {
			return nil, fmt.Errorf("chaos: load clock: %w", err)
		}
		st, err := decodeClockState(frozen, frozenTime, rate)
		if err != nil {
			return nil, err
		}
		out[workspace] = st
	}
	return out, rows.Err()
}

func decodeClockState(frozen int, frozenTime string, rate float64) (clockState, error) {
	st := clockState{Frozen: frozen != 0, Rate: rate}
	if st.Frozen {
		t, err := time.Parse(time.RFC3339Nano, frozenTime)
		if err != nil {
			return clockState{}, fmt.Errorf("chaos: parse frozen_time: %w", err)
		}
		st.FrozenTime = t
	} else if st.Rate > 0 && st.Rate != 1 {
		t, err := time.Parse(time.RFC3339Nano, frozenTime)
		if err != nil || t.IsZero() {
			t = time.Now().UTC()
		}
		st.Anchor = t
		st.AnchorReal = time.Now()
	}
	return st, nil
}

func persistedAnchor(st clockState) string {
	if st.Frozen {
		return st.FrozenTime.UTC().Format(time.RFC3339Nano)
	}
	if !st.Anchor.IsZero() {
		return st.Anchor.UTC().Format(time.RFC3339Nano)
	}
	return ""
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
