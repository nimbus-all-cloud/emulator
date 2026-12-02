package gcp

import (
	"context"
	"encoding/base64"
	"net"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	pubsubv1 "google.golang.org/genproto/googleapis/pubsub/v1"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
)

// TestPubSubRESTFlow covers topic/subscription create → publish → pull →
// ack via the REST API, plus redelivery after the ack deadline.
func TestPubSubRESTFlow(t *testing.T) {
	_, h := newTestEnv(t)

	// Create topic.
	rec := doReq(t, h, "PUT", "/gcp/v1/projects/nimbus-project/topics/events", `{"labels":{"env":"test"}}`, nil)
	if rec.Code != 200 {
		t.Fatalf("create topic: %d %s", rec.Code, rec.Body.String())
	}
	if out := decodeJSON(t, rec); out["name"] != "projects/nimbus-project/topics/events" {
		t.Fatalf("topic name: %v", out)
	}

	// Create subscription.
	rec = doReq(t, h, "PUT", "/gcp/v1/projects/nimbus-project/subscriptions/events-sub",
		`{"topic":"projects/nimbus-project/topics/events","ackDeadlineSeconds":1}`, nil)
	if rec.Code != 200 {
		t.Fatalf("create subscription: %d %s", rec.Code, rec.Body.String())
	}

	// Publish two messages.
	rec = doReq(t, h, "POST", "/gcp/v1/projects/nimbus-project/topics/events:publish",
		`{"messages":[{"data":"`+base64.StdEncoding.EncodeToString([]byte("m1"))+`","attributes":{"k":"v"}},`+
			`{"data":"`+base64.StdEncoding.EncodeToString([]byte("m2"))+`"}]}`, nil)
	if rec.Code != 200 {
		t.Fatalf("publish: %d %s", rec.Code, rec.Body.String())
	}
	if ids, _ := decodeJSON(t, rec)["messageIds"].([]any); len(ids) != 2 {
		t.Fatalf("messageIds: %s", rec.Body.String())
	}

	// Pull one message; the lease hides it until the deadline passes.
	rec = doReq(t, h, "POST", "/gcp/v1/projects/nimbus-project/subscriptions/events-sub:pull",
		`{"maxMessages":1}`, nil)
	if rec.Code != 200 {
		t.Fatalf("pull: %d %s", rec.Code, rec.Body.String())
	}
	out := decodeJSON(t, rec)
	received, _ := out["receivedMessages"].([]any)
	if len(received) != 1 {
		t.Fatalf("pull: want 1 message, got %s", rec.Body.String())
	}
	first := received[0].(map[string]any)
	msg := first["message"].(map[string]any)
	if data, _ := base64.StdEncoding.DecodeString(msg["data"].(string)); string(data) != "m1" {
		t.Fatalf("message data: %v", msg)
	}
	ackID := first["ackId"].(string)

	// Immediate re-pull returns the second message (first is leased).
	rec = doReq(t, h, "POST", "/gcp/v1/projects/nimbus-project/subscriptions/events-sub:pull",
		`{"maxMessages":10}`, nil)
	out = decodeJSON(t, rec)
	received, _ = out["receivedMessages"].([]any)
	if len(received) != 1 {
		t.Fatalf("second pull: want 1 message, got %s", rec.Body.String())
	}

	// Ack the first message; it must never be redelivered.
	rec = doReq(t, h, "POST", "/gcp/v1/projects/nimbus-project/subscriptions/events-sub:acknowledge",
		`{"ackIds":["`+ackID+`"]}`, nil)
	if rec.Code != 200 {
		t.Fatalf("ack: %d %s", rec.Code, rec.Body.String())
	}

	// After the 1s deadline expires, the unacked second message is
	// redelivered; the acked first message is gone.
	time.Sleep(1100 * time.Millisecond)
	rec = doReq(t, h, "POST", "/gcp/v1/projects/nimbus-project/subscriptions/events-sub:pull",
		`{"maxMessages":10}`, nil)
	out = decodeJSON(t, rec)
	received, _ = out["receivedMessages"].([]any)
	if len(received) != 1 {
		t.Fatalf("redelivery pull: want 1 message, got %s", rec.Body.String())
	}
	msg = received[0].(map[string]any)["message"].(map[string]any)
	if data, _ := base64.StdEncoding.DecodeString(msg["data"].(string)); string(data) != "m2" {
		t.Fatalf("redelivered wrong message: %v", msg)
	}

	// Delete subscription and topic.
	for _, p := range []string{
		"/gcp/v1/projects/nimbus-project/subscriptions/events-sub",
		"/gcp/v1/projects/nimbus-project/topics/events",
	} {
		rec = doReq(t, h, "DELETE", p, "", nil)
		if rec.Code != 200 {
			t.Fatalf("delete %s: %d %s", p, rec.Code, rec.Body.String())
		}
	}
	rec = doReq(t, h, "GET", "/gcp/v1/projects/nimbus-project/topics/events", "", nil)
	if rec.Code != 404 {
		t.Fatalf("get deleted topic: want 404, got %d", rec.Code)
	}
}

// TestPubSubGRPC exercises the genproto Publisher/Subscriber gRPC servers
// over an in-memory bufconn connection.
func TestPubSubGRPC(t *testing.T) {
	store, err := db.Open(db.Config{SQLitePath: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	deps := gateway.Deps{Store: store}
	svc := newPubsubService(base{deps: deps})
	if err := store.ApplyMigrations(svc.Migrations()); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	lis := bufconn.Listen(1 << 20)
	gs := grpc.NewServer()
	svc.RegisterGRPC(gs)
	go gs.Serve(lis)
	t.Cleanup(gs.Stop)

	conn, err := grpc.NewClient("passthrough:///bufconn",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { conn.Close() })

	ctx := context.Background()
	pub := pubsubv1.NewPublisherClient(conn)
	sub := pubsubv1.NewSubscriberClient(conn)

	topic, err := pub.CreateTopic(ctx, &pubsubv1.Topic{Name: "projects/nimbus-project/topics/grpc-events"})
	if err != nil {
		t.Fatalf("grpc CreateTopic: %v", err)
	}
	if topic.GetName() != "projects/nimbus-project/topics/grpc-events" {
		t.Fatalf("topic: %v", topic)
	}
	if _, err := sub.CreateSubscription(ctx, &pubsubv1.Subscription{
		Name:  "projects/nimbus-project/subscriptions/grpc-sub",
		Topic: topic.GetName(),
	}); err != nil {
		t.Fatalf("grpc CreateSubscription: %v", err)
	}
	pubResp, err := pub.Publish(ctx, &pubsubv1.PublishRequest{
		Topic:    topic.GetName(),
		Messages: []*pubsubv1.PubsubMessage{{Data: []byte("grpc-m1")}},
	})
	if err != nil {
		t.Fatalf("grpc Publish: %v", err)
	}
	if len(pubResp.GetMessageIds()) != 1 {
		t.Fatalf("publish ids: %v", pubResp)
	}
	pullResp, err := sub.Pull(ctx, &pubsubv1.PullRequest{
		Subscription: "projects/nimbus-project/subscriptions/grpc-sub",
		MaxMessages:  10,
	})
	if err != nil {
		t.Fatalf("grpc Pull: %v", err)
	}
	if len(pullResp.GetReceivedMessages()) != 1 {
		t.Fatalf("pull: %v", pullResp)
	}
	got := pullResp.GetReceivedMessages()[0]
	if string(got.GetMessage().GetData()) != "grpc-m1" {
		t.Fatalf("message data: %q", got.GetMessage().GetData())
	}
	if _, err := sub.Acknowledge(ctx, &pubsubv1.AcknowledgeRequest{
		Subscription: "projects/nimbus-project/subscriptions/grpc-sub",
		AckIds:       []string{got.GetAckId()},
	}); err != nil {
		t.Fatalf("grpc Acknowledge: %v", err)
	}
	// Post-ack pull must be empty.
	pullResp, err = sub.Pull(ctx, &pubsubv1.PullRequest{
		Subscription: "projects/nimbus-project/subscriptions/grpc-sub",
		MaxMessages:  10,
	})
	if err != nil {
		t.Fatalf("grpc Pull 2: %v", err)
	}
	if len(pullResp.GetReceivedMessages()) != 0 {
		t.Fatalf("acked message redelivered: %v", pullResp)
	}
	// Listing via gRPC sees the topic.
	listResp, err := pub.ListTopics(ctx, &pubsubv1.ListTopicsRequest{Project: "projects/nimbus-project"})
	if err != nil || len(listResp.GetTopics()) != 1 {
		t.Fatalf("grpc ListTopics: %v %v", listResp, err)
	}
	if _, err := pub.DeleteTopic(ctx, &pubsubv1.DeleteTopicRequest{Topic: topic.GetName()}); err != nil {
		t.Fatalf("grpc DeleteTopic: %v", err)
	}
}
