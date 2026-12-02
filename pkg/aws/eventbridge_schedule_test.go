package aws

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
)

func TestEventBridgeSchedulesFollowWorkspaceClockOnceAcrossReplicas(t *testing.T) {
	server, store := newAWSHarness(t)
	base := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	var clock atomic.Int64
	clock.Store(base.UnixNano())
	store.SetWorkspaceClock("default", func(time.Time) time.Time { return time.Unix(0, clock.Load()).UTC() })
	t.Cleanup(func() { store.SetWorkspaceClock("default", nil) })

	deps := gateway.Deps{Store: store, Config: gateway.Config{DefaultRegion: "us-east-1"}}
	first := newEventBridge(deps).(*eventBridgeService)
	second := newEventBridge(deps).(*eventBridgeService)
	if err := first.Start(); err != nil {
		t.Fatal(err)
	}
	if err := second.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(first.Close)
	t.Cleanup(second.Close)

	status, body := jsonTarget(t, server.URL+"/aws/", "AWSEvents.PutRule", map[string]any{
		"Name": "every-minute", "ScheduleExpression": "rate(1 minute)", "State": "ENABLED",
	})
	requireAWSStatus(t, status, 200, body)
	if !strings.Contains(string(body), "rule/every-minute") {
		t.Fatalf("PutRule response = %s", body)
	}

	clock.Store(base.Add(time.Minute).UnixNano())
	deadline := time.Now().Add(3 * time.Second)
	for {
		var events int
		if err := store.DB().QueryRow(`SELECT COUNT(*) FROM aws_eventbridge_events WHERE workspace='default'`).Scan(&events); err != nil {
			t.Fatal(err)
		}
		if events == 1 {
			break
		}
		if events > 1 {
			t.Fatalf("schedule fired %d times across two schedulers", events)
		}
		if time.Now().After(deadline) {
			t.Fatal("scheduled rule did not fire after deterministic clock advance")
		}
		time.Sleep(25 * time.Millisecond)
	}

	status, body = jsonTarget(t, server.URL+"/aws/", "AWSEvents.DescribeRule", map[string]any{"Name": "every-minute"})
	requireAWSStatus(t, status, 200, body)
	if !strings.Contains(string(body), `"TriggerCount":1`) || !strings.Contains(string(body), `"LastScheduledAt":"2030-01-01T12:01:00Z"`) {
		t.Fatalf("scheduled rule state = %s", body)
	}

	// Leaving the clock at the same instant cannot produce a duplicate event.
	time.Sleep(250 * time.Millisecond)
	var events int
	if err := store.DB().QueryRowContext(context.Background(), `SELECT COUNT(*) FROM aws_eventbridge_events WHERE workspace='default'`).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if events != 1 {
		t.Fatalf("events after stable clock = %d, want 1", events)
	}
}

func TestEventBridgeRejectsUnsupportedSchedule(t *testing.T) {
	server, _ := newAWSHarness(t)
	status, body := jsonTarget(t, server.URL+"/aws/", "AWSEvents.PutRule", map[string]any{
		"Name": "invalid", "ScheduleExpression": "cron(0 12 ? * MON-FRI *)",
	})
	if status != 400 || !strings.Contains(string(body), "unsupported ScheduleExpression") {
		t.Fatalf("status = %d, body = %s", status, body)
	}
}
