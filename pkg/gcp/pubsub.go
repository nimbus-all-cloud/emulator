package gcp

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

// pubsubService implements SPEC §7 Pub/Sub: REST topics/subscriptions
// CRUD plus publish/pull/acknowledge, and gRPC Publisher/Subscriber servers
// (pubsub_grpc.go) backed by the same store.
//
// Semantics: publish persists one message row per subscription of the topic
// (messages published with no subscription attached are dropped, as in real
// Pub/Sub); ackId is the message row id (SPEC §7); acknowledge deletes the
// row; unacked messages become pullable again after the ack deadline
// (subscription ackDeadlineSeconds, default 10s).
type pubsubService struct {
	base
}

func newPubsubService(b base) *pubsubService { return &pubsubService{base: b} }

func (s *pubsubService) Name() string { return "pubsub" }
func (s *pubsubService) Migrations() []db.Migration {
	return pubsubMigrations(s.store())
}

// topicName builds/parses canonical resource names projects/{p}/topics/{t}.
func topicName(project, topic string) string {
	return fmt.Sprintf("projects/%s/topics/%s", normalizeProject(project), topic)
}

func subName(project, sub string) string {
	return fmt.Sprintf("projects/%s/subscriptions/%s", normalizeProject(project), sub)
}

// splitResourceName extracts the last segment of projects/{p}/<kind>/{id}.
func splitResourceName(name string) (project, id string) {
	parts := strings.Split(name, "/")
	if len(parts) >= 4 && parts[0] == "projects" {
		return parts[1], parts[len(parts)-1]
	}
	return DefaultProject, name
}

func (s *pubsubService) RegisterHTTP(mux *http.ServeMux) {
	mux.HandleFunc("PUT /v1/projects/{project}/topics/{topic}", s.createTopicREST)
	mux.HandleFunc("GET /v1/projects/{project}/topics/{topic}", s.getTopicREST)
	mux.HandleFunc("GET /v1/projects/{project}/topics", s.listTopicsREST)
	mux.HandleFunc("DELETE /v1/projects/{project}/topics/{topic}", s.deleteTopicREST)
	// POST on topics/{...}: publish (":publish" suffix parsed manually — Go
	// mux wildcards cannot carry a literal suffix).
	mux.HandleFunc("POST /v1/projects/{project}/topics/{rest...}", s.topicActionREST)

	mux.HandleFunc("PUT /v1/projects/{project}/subscriptions/{sub}", s.createSubscriptionREST)
	mux.HandleFunc("GET /v1/projects/{project}/subscriptions/{sub}", s.getSubscriptionREST)
	mux.HandleFunc("GET /v1/projects/{project}/subscriptions", s.listSubscriptionsREST)
	mux.HandleFunc("DELETE /v1/projects/{project}/subscriptions/{sub}", s.deleteSubscriptionREST)
	mux.HandleFunc("POST /v1/projects/{project}/subscriptions/{rest...}", s.subscriptionActionREST)
}

// --- topic store ops (shared REST/gRPC) ---

// createTopic inserts a topic, returning (created, error). An existing
// topic is reported via created=false.
func (s *pubsubService) createTopic(ctx context.Context, name string, labels map[string]string) (bool, map[string]any, error) {
	if existing, err := s.getPrimary(ctx, "gcp_pubsub_topics", name); err != nil {
		return false, nil, err
	} else if existing != nil {
		return false, decodeAttrs(existing.Attributes), nil
	}
	attrs := map[string]any{"name": name}
	if len(labels) > 0 {
		attrs["labels"] = labels
	}
	if err := s.putPrimary(ctx, "gcp_pubsub_topics", name, "", mustJSON(attrs), nil, nil); err != nil {
		return false, nil, err
	}
	s.register(ctx, "pubsub", "topic", name, "", attrs)
	return true, attrs, nil
}

func (s *pubsubService) getTopic(ctx context.Context, name string) (map[string]any, error) {
	row, err := s.getPrimary(ctx, "gcp_pubsub_topics", name)
	if row == nil || err != nil {
		return nil, err
	}
	attrs := decodeAttrs(row.Attributes)
	attrs["name"] = row.Name
	return attrs, nil
}

func (s *pubsubService) listTopics(ctx context.Context, project string) ([]map[string]any, error) {
	rows, err := s.listPrimary(ctx, "gcp_pubsub_topics", "")
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	prefix := "projects/" + normalizeProject(project) + "/"
	for i := range rows {
		if !strings.HasPrefix(rows[i].Name, prefix) {
			continue
		}
		attrs := decodeAttrs(rows[i].Attributes)
		attrs["name"] = rows[i].Name
		out = append(out, attrs)
	}
	return out, nil
}

func (s *pubsubService) deleteTopic(ctx context.Context, name string) error {
	if row, _ := s.getPrimary(ctx, "gcp_pubsub_topics", name); row == nil {
		return sql.ErrNoRows
	}
	// Delete the topic's subscriptions and their pending messages.
	subs, err := s.listPrimary(ctx, "gcp_pubsub_subscriptions", `topic = ?`, name)
	if err != nil {
		return err
	}
	for _, sub := range subs {
		_ = s.deleteSubscription(ctx, sub.Name)
	}
	_, _ = s.store().DB().Exec(s.store().Rebind(`DELETE FROM gcp_pubsub_messages WHERE workspace = ? AND topic = ?`), workspacectx.From(ctx), name)
	if err := s.deletePrimary(ctx, "gcp_pubsub_topics", name); err != nil {
		return err
	}
	s.deregister(ctx, "pubsub", "topic", name)
	return nil
}

// --- subscription store ops ---

func (s *pubsubService) createSubscription(ctx context.Context, name, topic string, ackDeadlineSeconds int, labels map[string]string) (map[string]any, bool, error) {
	if existing, err := s.getPrimary(ctx, "gcp_pubsub_subscriptions", name); err != nil {
		return nil, false, err
	} else if existing != nil {
		return decodeAttrs(existing.Attributes), false, nil
	}
	// Emulator leniency: auto-create the topic when missing.
	if row, _ := s.getPrimary(ctx, "gcp_pubsub_topics", topic); row == nil {
		if _, _, err := s.createTopic(ctx, topic, nil); err != nil {
			return nil, false, err
		}
		s.log().Info("gcp: auto-created missing topic for subscription (emulator leniency)",
			"topic", topic, "subscription", name)
	}
	if ackDeadlineSeconds <= 0 {
		ackDeadlineSeconds = 10
	}
	attrs := map[string]any{
		"name":                     name,
		"topic":                    topic,
		"ackDeadlineSeconds":       ackDeadlineSeconds,
		"messageRetentionDuration": "86400s",
	}
	if len(labels) > 0 {
		attrs["labels"] = labels
	}
	if err := s.putPrimary(ctx, "gcp_pubsub_subscriptions", name, "", mustJSON(attrs),
		[]string{"topic"}, []any{topic}); err != nil {
		return nil, false, err
	}
	s.register(ctx, "pubsub", "subscription", name, "", attrs)
	_ = s.store().AddLinkContext(ctx,
		db.ResourceID("gcp", "pubsub", "subscription", name),
		db.ResourceID("gcp", "pubsub", "topic", topic), "subscribes")
	return attrs, true, nil
}

func (s *pubsubService) getSubscription(ctx context.Context, name string) (map[string]any, error) {
	row, err := s.getPrimary(ctx, "gcp_pubsub_subscriptions", name)
	if row == nil || err != nil {
		return nil, err
	}
	attrs := decodeAttrs(row.Attributes)
	attrs["name"] = row.Name
	if _, ok := attrs["topic"]; !ok {
		var topic string
		if err := s.store().DB().QueryRow(s.store().Rebind(
			`SELECT topic FROM gcp_pubsub_subscriptions WHERE workspace = ? AND name = ?`), workspacectx.From(ctx), name).Scan(&topic); err == nil {
			attrs["topic"] = topic
		}
	}
	return attrs, nil
}

func (s *pubsubService) subscriptionAckDeadline(ctx context.Context, name string) int {
	attrs, err := s.getSubscription(ctx, name)
	if err != nil || attrs == nil {
		return 10
	}
	switch v := attrs["ackDeadlineSeconds"].(type) {
	case float64:
		return int(v)
	case int:
		return v
	}
	return 10
}

func (s *pubsubService) listSubscriptions(ctx context.Context, project string) ([]map[string]any, error) {
	rows, err := s.listPrimary(ctx, "gcp_pubsub_subscriptions", "")
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	prefix := "projects/" + normalizeProject(project) + "/"
	for i := range rows {
		if !strings.HasPrefix(rows[i].Name, prefix) {
			continue
		}
		attrs := decodeAttrs(rows[i].Attributes)
		attrs["name"] = rows[i].Name
		out = append(out, attrs)
	}
	return out, nil
}

func (s *pubsubService) deleteSubscription(ctx context.Context, name string) error {
	if row, _ := s.getPrimary(ctx, "gcp_pubsub_subscriptions", name); row == nil {
		return sql.ErrNoRows
	}
	_, _ = s.store().DB().Exec(s.store().Rebind(
		`DELETE FROM gcp_pubsub_messages WHERE workspace = ? AND subscription = ?`), workspacectx.From(ctx), name)
	if err := s.deletePrimary(ctx, "gcp_pubsub_subscriptions", name); err != nil {
		return err
	}
	s.deregister(ctx, "pubsub", "subscription", name)
	_ = s.store().RemoveLinksForContext(ctx, db.ResourceID("gcp", "pubsub", "subscription", name))
	return nil
}

// --- message store ops ---

type pubsubMessage struct {
	ID          int64
	Data        []byte
	Attributes  map[string]string
	PublishTime string
}

// publish persists one row per subscription of the topic and returns the
// assigned message ids (SPEC §7: messages persisted, ackId = row id).
func (s *pubsubService) publish(ctx context.Context, topic string, msgs []pubsubMessage) ([]string, error) {
	trow, err := s.getPrimary(ctx, "gcp_pubsub_topics", topic)
	if err != nil {
		return nil, err
	}
	if trow == nil {
		return nil, sql.ErrNoRows
	}
	subs, err := s.listPrimary(ctx, "gcp_pubsub_subscriptions", `topic = ?`, topic)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(msgs))
	for _, m := range msgs {
		ts := m.PublishTime
		if ts == "" {
			ts = s.now(ctx)
		}
		var firstID int64 = -1
		for _, sub := range subs {
			res, err := s.store().DB().Exec(s.store().Rebind(
				`INSERT INTO gcp_pubsub_messages(workspace, topic, subscription, data, msg_attributes, publish_time)
				 VALUES (?, ?, ?, ?, ?, ?)`),
				workspacectx.From(ctx), topic, sub.Name, m.Data, mustJSONMapString(m.Attributes), ts)
			if err != nil {
				return nil, err
			}
			if firstID < 0 {
				firstID, _ = res.LastInsertId()
			}
		}
		if firstID < 0 {
			// No subscriptions: message is dropped (real Pub/Sub behavior);
			// still return a synthetic id.
			ids = append(ids, "0")
			continue
		}
		ids = append(ids, strconv.FormatInt(firstID, 10))
	}
	return ids, nil
}

// mustJSONMapString marshals a string map (message attributes).
func mustJSONMapString(m map[string]string) string {
	if len(m) == 0 {
		return "{}"
	}
	return mustJSON(m)
}

// pull leases up to max unacked, deadline-expired messages for the
// subscription, extending their deadline, and returns them with ackIds.
func (s *pubsubService) pull(ctx context.Context, subscription string, maxMessages int) ([]pubsubMessage, []string, error) {
	if maxMessages <= 0 {
		maxMessages = 1
	}
	if maxMessages > 1000 {
		maxMessages = 1000
	}
	sub, err := s.getSubscription(ctx, subscription)
	if err != nil {
		return nil, nil, err
	}
	if sub == nil {
		return nil, nil, sql.ErrNoRows
	}
	deadlineSecs := s.subscriptionAckDeadline(ctx, subscription)
	newDeadline := s.store().Now(ctx).Add(time.Duration(deadlineSecs) * time.Second).Format(time.RFC3339Nano)
	now := s.now(ctx)
	rows, err := s.store().DB().Query(s.store().Rebind(
		`SELECT id, data, msg_attributes, publish_time FROM gcp_pubsub_messages
		 WHERE workspace = ? AND subscription = ? AND (deadline = '' OR deadline <= ?)
		 ORDER BY id LIMIT ?`), workspacectx.From(ctx), subscription, now, maxMessages)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var msgs []pubsubMessage
	var ackIDs []string
	for rows.Next() {
		var m pubsubMessage
		var attrs string
		if err := rows.Scan(&m.ID, &m.Data, &attrs, &m.PublishTime); err != nil {
			return nil, nil, err
		}
		m.Attributes = map[string]string{}
		dec := map[string]string{}
		if json.Unmarshal([]byte(attrs), &dec) == nil {
			m.Attributes = dec
		}
		msgs = append(msgs, m)
		ackIDs = append(ackIDs, strconv.FormatInt(m.ID, 10))
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	// Lease: bump deadline + delivery attempt so unacked messages are
	// redelivered only after the ack deadline passes (SPEC §7).
	for _, id := range ackIDs {
		_, _ = s.store().DB().Exec(s.store().Rebind(
			`UPDATE gcp_pubsub_messages SET deadline = ?, delivery_attempt = delivery_attempt + 1 WHERE workspace = ? AND id = ?`),
			newDeadline, workspacectx.From(ctx), id)
	}
	return msgs, ackIDs, nil
}

// acknowledge deletes messages by ackId (row id). Unknown ids are ignored.
func (s *pubsubService) acknowledge(ctx context.Context, subscription string, ackIDs []string) error {
	for _, a := range ackIDs {
		id, err := strconv.ParseInt(a, 10, 64)
		if err != nil {
			continue
		}
		if _, err := s.store().DB().Exec(s.store().Rebind(
			`DELETE FROM gcp_pubsub_messages WHERE workspace = ? AND id = ? AND subscription = ?`), workspacectx.From(ctx), id, subscription); err != nil {
			return err
		}
	}
	return nil
}

// --- REST handlers ---

func (s *pubsubService) createTopicREST(w http.ResponseWriter, r *http.Request) {
	name := topicName(r.PathValue("project"), r.PathValue("topic"))
	body, _ := readJSONBody(r)
	labels := map[string]string{}
	for k, v := range obj(body, "labels") {
		if sv, ok := v.(string); ok {
			labels[k] = sv
		}
	}
	created, attrs, err := s.createTopic(r.Context(), name, labels)
	if err != nil {
		internalErr(w, "create topic: "+err.Error())
		return
	}
	if !created {
		alreadyExists(w, fmt.Sprintf("topic %s already exists", name))
		return
	}
	writeJSON(w, http.StatusOK, attrs)
}

func (s *pubsubService) getTopicREST(w http.ResponseWriter, r *http.Request) {
	name := topicName(r.PathValue("project"), r.PathValue("topic"))
	attrs, err := s.getTopic(r.Context(), name)
	if err != nil {
		internalErr(w, "get topic: "+err.Error())
		return
	}
	if attrs == nil {
		notFound(w, fmt.Sprintf("topic %s not found", name))
		return
	}
	writeJSON(w, http.StatusOK, attrs)
}

func (s *pubsubService) listTopicsREST(w http.ResponseWriter, r *http.Request) {
	topics, err := s.listTopics(r.Context(), r.PathValue("project"))
	if err != nil {
		internalErr(w, "list topics: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"topics": topics})
}

func (s *pubsubService) deleteTopicREST(w http.ResponseWriter, r *http.Request) {
	name := topicName(r.PathValue("project"), r.PathValue("topic"))
	if err := s.deleteTopic(r.Context(), name); err == sql.ErrNoRows {
		notFound(w, fmt.Sprintf("topic %s not found", name))
		return
	} else if err != nil {
		internalErr(w, "delete topic: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

// topicActionREST handles POST .../topics/{topic}:publish.
func (s *pubsubService) topicActionREST(w http.ResponseWriter, r *http.Request) {
	project := r.PathValue("project")
	rest := r.PathValue("rest")
	topic, action, ok := strings.Cut(rest, ":")
	if !ok || action != "publish" || strings.Contains(topic, "/") {
		notFound(w, "unknown topic action: "+rest)
		return
	}
	name := topicName(project, topic)
	body, err := readJSONBody(r)
	if err != nil {
		badRequest(w, "invalid JSON body: "+err.Error())
		return
	}
	rawMsgs, _ := body["messages"].([]any)
	msgs := make([]pubsubMessage, 0, len(rawMsgs))
	for _, rm := range rawMsgs {
		mm, ok := rm.(map[string]any)
		if !ok {
			continue
		}
		m := pubsubMessage{Attributes: map[string]string{}}
		if d := str(mm, "data"); d != "" {
			dec, derr := base64.StdEncoding.DecodeString(d)
			if derr != nil {
				badRequest(w, "message data is not valid base64")
				return
			}
			m.Data = dec
		}
		for k, v := range obj(mm, "attributes") {
			if sv, ok := v.(string); ok {
				m.Attributes[k] = sv
			}
		}
		msgs = append(msgs, m)
	}
	ids, err := s.publish(r.Context(), name, msgs)
	if err == sql.ErrNoRows {
		notFound(w, fmt.Sprintf("topic %s not found", name))
		return
	}
	if err != nil {
		internalErr(w, "publish: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"messageIds": ids})
}

func (s *pubsubService) createSubscriptionREST(w http.ResponseWriter, r *http.Request) {
	name := subName(r.PathValue("project"), r.PathValue("sub"))
	body, err := readJSONBody(r)
	if err != nil {
		badRequest(w, "invalid JSON body: "+err.Error())
		return
	}
	topic := str(body, "topic")
	if topic == "" {
		badRequest(w, "subscription topic is required")
		return
	}
	if _, id := splitResourceName(topic); !strings.Contains(topic, "/") {
		topic = topicName(r.PathValue("project"), id)
	}
	deadline := 10
	if v, ok := body["ackDeadlineSeconds"].(float64); ok && v > 0 {
		deadline = int(v)
	}
	labels := map[string]string{}
	for k, v := range obj(body, "labels") {
		if sv, ok := v.(string); ok {
			labels[k] = sv
		}
	}
	attrs, created, err := s.createSubscription(r.Context(), name, topic, deadline, labels)
	if err != nil {
		internalErr(w, "create subscription: "+err.Error())
		return
	}
	if !created {
		alreadyExists(w, fmt.Sprintf("subscription %s already exists", name))
		return
	}
	writeJSON(w, http.StatusOK, attrs)
}

func (s *pubsubService) getSubscriptionREST(w http.ResponseWriter, r *http.Request) {
	name := subName(r.PathValue("project"), r.PathValue("sub"))
	attrs, err := s.getSubscription(r.Context(), name)
	if err != nil {
		internalErr(w, "get subscription: "+err.Error())
		return
	}
	if attrs == nil {
		notFound(w, fmt.Sprintf("subscription %s not found", name))
		return
	}
	writeJSON(w, http.StatusOK, attrs)
}

func (s *pubsubService) listSubscriptionsREST(w http.ResponseWriter, r *http.Request) {
	subs, err := s.listSubscriptions(r.Context(), r.PathValue("project"))
	if err != nil {
		internalErr(w, "list subscriptions: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"subscriptions": subs})
}

func (s *pubsubService) deleteSubscriptionREST(w http.ResponseWriter, r *http.Request) {
	name := subName(r.PathValue("project"), r.PathValue("sub"))
	if err := s.deleteSubscription(r.Context(), name); err == sql.ErrNoRows {
		notFound(w, fmt.Sprintf("subscription %s not found", name))
		return
	} else if err != nil {
		internalErr(w, "delete subscription: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

// subscriptionActionREST handles POST .../subscriptions/{sub}:pull,
// :acknowledge and :modifyAckDeadline.
func (s *pubsubService) subscriptionActionREST(w http.ResponseWriter, r *http.Request) {
	project := r.PathValue("project")
	rest := r.PathValue("rest")
	sub, action, ok := strings.Cut(rest, ":")
	if !ok || strings.Contains(sub, "/") {
		notFound(w, "unknown subscription action: "+rest)
		return
	}
	name := subName(project, sub)
	body, err := readJSONBody(r)
	if err != nil {
		badRequest(w, "invalid JSON body: "+err.Error())
		return
	}
	switch action {
	case "pull":
		max := 1
		if v, ok := body["maxMessages"].(float64); ok {
			max = int(v)
		}
		msgs, ackIDs, err := s.pull(r.Context(), name, max)
		if err == sql.ErrNoRows {
			notFound(w, fmt.Sprintf("subscription %s not found", name))
			return
		}
		if err != nil {
			internalErr(w, "pull: "+err.Error())
			return
		}
		received := []any{}
		for i, m := range msgs {
			received = append(received, map[string]any{
				"ackId": ackIDs[i],
				"message": map[string]any{
					"data":        base64.StdEncoding.EncodeToString(m.Data),
					"attributes":  m.Attributes,
					"messageId":   strconv.FormatInt(m.ID, 10),
					"publishTime": m.PublishTime,
				},
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{"receivedMessages": received})
	case "acknowledge":
		ackIDs := stringSlice(body["ackIds"])
		if err := s.acknowledge(r.Context(), name, ackIDs); err != nil {
			internalErr(w, "acknowledge: "+err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{})
	case "modifyAckDeadline":
		secs := 10
		if v, ok := body["ackDeadlineSeconds"].(float64); ok && v > 0 {
			secs = int(v)
		}
		deadline := s.store().Now(r.Context()).Add(time.Duration(secs) * time.Second).Format(time.RFC3339Nano)
		for _, as := range stringSlice(body["ackIds"]) {
			if id, perr := strconv.ParseInt(as, 10, 64); perr == nil {
				_, _ = s.store().DB().Exec(s.store().Rebind(
					`UPDATE gcp_pubsub_messages SET deadline = ? WHERE workspace = ? AND id = ? AND subscription = ?`),
					deadline, workspacectx.From(r.Context()), id, name)
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{})
	default:
		notFound(w, "unknown subscription action: "+rest)
	}
}

// stringSlice extracts a JSON string array field tolerantly.
func stringSlice(v any) []string {
	out := []string{}
	if arr, ok := v.([]any); ok {
		for _, a := range arr {
			if s, ok := a.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}
