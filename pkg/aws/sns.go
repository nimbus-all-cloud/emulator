package aws

// SNS emulation: AWS query protocol per SPEC §5. Topics, subscriptions
// (sqs/http), Publish with fan-out to SQS subscriptions, and resource_links
// edges (link_type "subscribes") per SPEC §8.1.

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

const snsXMLNS = "http://sns.amazonaws.com/doc/2010-03-31/"

type snsService struct{ svc }

func newSNS(d gateway.Deps) gateway.Service { return &snsService{svc{deps: d}} }

func (s *snsService) Provider() string { return "aws" }
func (s *snsService) Name() string     { return "sns" }

func (s *snsService) Migrations() []db.Migration {
	return []db.Migration{{
		Name: "aws/sns/001_init",
		SQL: `
CREATE TABLE IF NOT EXISTS aws_sns_topics (
	workspace TEXT NOT NULL DEFAULT 'default',
	name TEXT NOT NULL,
	region TEXT NOT NULL DEFAULT '',
	attributes TEXT NOT NULL DEFAULT '{}',
	arn TEXT NOT NULL DEFAULT '',
	created_at TEXT,
	updated_at TEXT,
	PRIMARY KEY (workspace, name)
);
CREATE TABLE IF NOT EXISTS aws_sns_subscriptions (
	workspace TEXT NOT NULL DEFAULT 'default',
	arn TEXT NOT NULL,
	topic_arn TEXT NOT NULL,
	protocol TEXT NOT NULL DEFAULT '',
	endpoint TEXT NOT NULL DEFAULT '',
	attributes TEXT NOT NULL DEFAULT '{}',
	created_at TEXT,
	PRIMARY KEY (workspace, arn)
);`}}
}

func (s *snsService) RegisterHTTP(mux *http.ServeMux) {
	mux.HandleFunc("/", s.serve)
}

func (s *snsService) topicARN(name string) string { return arn("sns", s.region(), name) }

func (s *snsService) serve(w http.ResponseWriter, r *http.Request) {
	form, err := parseForm(r)
	if err != nil {
		queryError(w, http.StatusBadRequest, "InvalidRequest", err.Error())
		return
	}
	switch form.Get("Action") {
	case "CreateTopic":
		s.createTopic(w, form)
	case "ListTopics":
		s.listTopics(w, form)
	case "DeleteTopic":
		s.deleteTopic(w, form)
	case "Subscribe":
		s.subscribe(w, form)
	case "ListSubscriptions":
		s.listSubscriptions(w, form, "")
	case "ListSubscriptionsByTopic":
		s.listSubscriptions(w, form, form.Get("TopicArn"))
	case "Unsubscribe":
		s.unsubscribe(w, form)
	case "Publish":
		s.publish(w, form)
	case "GetTopicAttributes":
		s.getTopicAttributes(w, form)
	default:
		queryError(w, http.StatusBadRequest, "InvalidAction", "unknown or unsupported action: "+form.Get("Action"))
	}
}

func (s *snsService) createTopic(w http.ResponseWriter, form url.Values) {
	name := form.Get("Name")
	if name == "" {
		queryError(w, http.StatusBadRequest, "MissingParameter", "Name is required")
		return
	}
	topicARN := s.topicARN(name)
	attrs := map[string]any{
		"TopicArn":               topicARN,
		"DisplayName":            form.Get("Attributes.DisplayName"),
		"SubscriptionsConfirmed": 0,
	}
	if strings.HasSuffix(name, ".fifo") {
		attrs["FifoTopic"] = "true"
	}
	aj, _ := marshalJSON(attrs)
	if err := s.putPrimary(formContext(form), "aws_sns_topics", name, s.region(), aj, []string{"arn"}, []any{topicARN}); err != nil {
		queryError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	s.register(formContext(form), "sns", "topic", name, s.region(), attrs)
	queryResponse(w, "CreateTopic", snsXMLNS,
		fmt.Sprintf(`<CreateTopicResult><TopicArn>%s</TopicArn></CreateTopicResult>`, xmlEsc(topicARN)))
}

func (s *snsService) listTopics(w http.ResponseWriter, form url.Values) {
	rows, err := s.listPrimary(formContext(form), "aws_sns_topics")
	if err != nil {
		queryError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	var b strings.Builder
	b.WriteString(`<ListTopicsResult><Topics>`)
	for _, row := range rows {
		a := map[string]any{}
		unmarshalJSON(row.Attributes, &a)
		topicARN, _ := a["TopicArn"].(string)
		if topicARN == "" {
			topicARN = s.topicARN(row.Name)
		}
		fmt.Fprintf(&b, `<member><TopicArn>%s</TopicArn></member>`, xmlEsc(topicARN))
	}
	b.WriteString(`</Topics></ListTopicsResult>`)
	queryResponse(w, "ListTopics", snsXMLNS, b.String())
}

func (s *snsService) deleteTopic(w http.ResponseWriter, form url.Values) {
	topicARN := form.Get("TopicArn")
	name := arnLastSegment(topicARN)
	if !s.topicExists(form, name) {
		queryError(w, http.StatusNotFound, "NotFound", "Topic does not exist")
		return
	}
	s.store().DB().Exec(s.store().Rebind(`DELETE FROM aws_sns_subscriptions WHERE workspace = ? AND topic_arn = ?`), workspacectx.From(formContext(form)), topicARN)
	s.deletePrimary(formContext(form), "aws_sns_topics", name)
	s.deregister(formContext(form), "sns", "topic", name)
	s.store().RemoveLinksForContext(formContext(form), db.ResourceID("aws", "sns", "topic", name))
	queryResponse(w, "DeleteTopic", snsXMLNS, "")
}

func (s *snsService) topicExists(form url.Values, name string) bool {
	row, _ := s.getPrimary(formContext(form), "aws_sns_topics", name)
	return row != nil
}

func arnLastSegment(a string) string {
	// arn:aws:sns:region:account:name  OR  arn:aws:sqs:region:account:name
	if i := strings.LastIndexAny(a, ":"); i >= 0 {
		return a[i+1:]
	}
	return a
}

func (s *snsService) subscribe(w http.ResponseWriter, form url.Values) {
	topicARN := form.Get("TopicArn")
	protocol := strings.ToLower(form.Get("Protocol"))
	endpoint := form.Get("Endpoint")
	name := arnLastSegment(topicARN)
	if !s.topicExists(form, name) {
		queryError(w, http.StatusNotFound, "NotFound", "Topic does not exist")
		return
	}
	if protocol == "" || endpoint == "" {
		queryError(w, http.StatusBadRequest, "MissingParameter", "Protocol and Endpoint are required")
		return
	}
	subARN := topicARN + ":" + uuid4()
	attrs := map[string]any{
		"SubscriptionArn": subARN,
		"TopicArn":        topicARN,
		"Protocol":        protocol,
		"Endpoint":        endpoint,
		"Owner":           accountID,
		"Confirmed":       true,
	}
	aj, _ := marshalJSON(attrs)
	_, err := s.store().DB().Exec(s.store().Rebind(
		`INSERT INTO aws_sns_subscriptions (workspace, arn, topic_arn, protocol, endpoint, attributes, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(workspace, arn) DO UPDATE SET protocol=excluded.protocol, endpoint=excluded.endpoint, attributes=excluded.attributes`),
		workspacectx.From(formContext(form)), subARN, topicARN, protocol, endpoint, aj, s.nowTS(formContext(form)))
	if err != nil {
		queryError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	// Topology edge per SPEC §8.1: topic -> subscribed resource.
	switch protocol {
	case "sqs":
		queue := arnLastSegment(endpoint)
		s.store().AddLinkContext(formContext(form), db.ResourceID("aws", "sns", "topic", name),
			db.ResourceID("aws", "sqs", "queue", queue), "subscribes")
	case "lambda":
		fn := arnLastSegment(endpoint)
		s.store().AddLinkContext(formContext(form), db.ResourceID("aws", "sns", "topic", name),
			db.ResourceID("aws", "lambda", "function", fn), "subscribes")
	}
	queryResponse(w, "Subscribe", snsXMLNS,
		fmt.Sprintf(`<SubscribeResult><SubscriptionArn>%s</SubscriptionArn></SubscribeResult>`, xmlEsc(subARN)))
}

func (s *snsService) listSubscriptions(w http.ResponseWriter, form url.Values, topicARN string) {
	q := `SELECT arn, topic_arn, protocol, endpoint FROM aws_sns_subscriptions WHERE workspace = ?`
	args := []any{workspacectx.From(formContext(form))}
	if topicARN != "" {
		q += ` AND topic_arn = ?`
		args = append(args, topicARN)
	}
	q += ` ORDER BY arn`
	rows, err := s.store().DB().Query(s.store().Rebind(q), args...)
	if err != nil {
		queryError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	defer rows.Close()
	action, resultTag := "ListSubscriptions", "ListSubscriptionsResult"
	if topicARN != "" {
		action, resultTag = "ListSubscriptionsByTopic", "ListSubscriptionsByTopicResult"
	}
	var b strings.Builder
	fmt.Fprintf(&b, `<%s><Subscriptions>`, resultTag)
	for rows.Next() {
		var a, t, p, e string
		rows.Scan(&a, &t, &p, &e)
		fmt.Fprintf(&b, `<member><SubscriptionArn>%s</SubscriptionArn><Owner>%s</Owner><Protocol>%s</Protocol><Endpoint>%s</Endpoint><TopicArn>%s</TopicArn></member>`,
			xmlEsc(a), accountID, xmlEsc(p), xmlEsc(e), xmlEsc(t))
	}
	fmt.Fprintf(&b, `</Subscriptions></%s>`, resultTag)
	queryResponse(w, action, snsXMLNS, b.String())
}

func (s *snsService) unsubscribe(w http.ResponseWriter, form url.Values) {
	subARN := form.Get("SubscriptionArn")
	var topicARN, endpoint, protocol string
	err := s.store().DB().QueryRow(s.store().Rebind(
		`SELECT topic_arn, endpoint, protocol FROM aws_sns_subscriptions WHERE workspace = ? AND arn = ?`), workspacectx.From(formContext(form)), subARN).
		Scan(&topicARN, &endpoint, &protocol)
	if err == nil && protocol == "sqs" {
		s.store().RemoveLinksForContext(formContext(form), db.ResourceID("aws", "sqs", "queue", arnLastSegment(endpoint)))
	}
	s.store().DB().Exec(s.store().Rebind(`DELETE FROM aws_sns_subscriptions WHERE workspace = ? AND arn = ?`), workspacectx.From(formContext(form)), subARN)
	queryResponse(w, "Unsubscribe", snsXMLNS, "")
}

func (s *snsService) publish(w http.ResponseWriter, form url.Values) {
	topicARN := form.Get("TopicArn")
	if topicARN == "" {
		topicARN = form.Get("TargetArn")
	}
	name := arnLastSegment(topicARN)
	if !s.topicExists(form, name) {
		queryError(w, http.StatusNotFound, "NotFound", "Topic does not exist")
		return
	}
	message := form.Get("Message")
	subject := form.Get("Subject")
	messageID := uuid4()

	rows, err := s.store().DB().Query(s.store().Rebind(
		`SELECT protocol, endpoint FROM aws_sns_subscriptions WHERE workspace = ? AND topic_arn = ?`), workspacectx.From(formContext(form)), topicARN)
	if err != nil {
		queryError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	type sub struct{ proto, endpoint string }
	var subs []sub
	for rows.Next() {
		var x sub
		rows.Scan(&x.proto, &x.endpoint)
		subs = append(subs, x)
	}
	rows.Close()

	sqs := &sqsService{svc{deps: s.deps}}
	timestamp := s.nowTS(formContext(form))
	for _, x := range subs {
		switch x.proto {
		case "sqs":
			queue := arnLastSegment(x.endpoint)
			payload, _ := marshalJSON(map[string]any{
				"Type":      "Notification",
				"MessageId": messageID,
				"TopicArn":  topicARN,
				"Subject":   subject,
				"Message":   message,
				"Timestamp": timestamp,
			})
			if _, err := sqs.enqueue(form, queue, payload, "{}"); err != nil {
				s.deps.LoggerOrDefault().Warn("sns: fan-out to sqs failed", "queue", queue, "err", err)
			}
		case "http", "https":
			go s.deliverHTTP(x.endpoint, messageID, topicARN, subject, message, timestamp)
		}
	}
	queryResponse(w, "Publish", snsXMLNS,
		fmt.Sprintf(`<PublishResult><MessageId>%s</MessageId></PublishResult>`, messageID))
}

// deliverHTTP posts the SNS notification envelope to an HTTP(S) endpoint,
// best-effort with a short timeout.
func (s *snsService) deliverHTTP(endpoint, messageID, topicARN, subject, message, timestamp string) {
	payload, _ := marshalJSON(map[string]any{
		"Type":      "Notification",
		"MessageId": messageID,
		"TopicArn":  topicARN,
		"Subject":   subject,
		"Message":   message,
		"Timestamp": timestamp,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewBufferString(payload))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-amz-sns-message-type", "Notification")
	resp, err := http.DefaultClient.Do(req)
	if err == nil {
		resp.Body.Close()
	}
}

func (s *snsService) getTopicAttributes(w http.ResponseWriter, form url.Values) {
	topicARN := form.Get("TopicArn")
	name := arnLastSegment(topicARN)
	row, _ := s.getPrimary(formContext(form), "aws_sns_topics", name)
	if row == nil {
		queryError(w, http.StatusNotFound, "NotFound", "Topic does not exist")
		return
	}
	attrs := map[string]any{}
	unmarshalJSON(row.Attributes, &attrs)
	attrs["TopicArn"] = topicARN
	attrs["Owner"] = accountID
	var n int
	s.store().DB().QueryRow(s.store().Rebind(
		`SELECT COUNT(*) FROM aws_sns_subscriptions WHERE workspace = ? AND topic_arn = ?`), workspacectx.From(formContext(form)), topicARN).Scan(&n)
	attrs["SubscriptionsConfirmed"] = fmt.Sprint(n)
	var b strings.Builder
	b.WriteString(`<GetTopicAttributesResult><Attributes>`)
	for k, v := range attrs {
		fmt.Fprintf(&b, `<entry><key>%s</key><value>%v</value></entry>`, xmlEsc(k), xmlEsc(fmt.Sprint(v)))
	}
	b.WriteString(`</Attributes></GetTopicAttributesResult>`)
	queryResponse(w, "GetTopicAttributes", snsXMLNS, b.String())
}
