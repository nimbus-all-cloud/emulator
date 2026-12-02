package aws

// SQS emulation: AWS query protocol (form POST, Action=) per SPEC §5.
// Supports queues, send/receive/delete (incl. batch), visibility timeout,
// purge and queue attributes.

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

const sqsXMLNS = "http://queue.amazonaws.com/doc/2012-11-05/"

type sqsService struct{ svc }

func newSQS(d gateway.Deps) gateway.Service { return &sqsService{svc{deps: d}} }

func (s *sqsService) Provider() string { return "aws" }
func (s *sqsService) Name() string     { return "sqs" }

func (s *sqsService) Migrations() []db.Migration {
	return []db.Migration{{
		Name: "aws/sqs/001_init",
		SQL: `
CREATE TABLE IF NOT EXISTS aws_sqs_queues (
	workspace TEXT NOT NULL DEFAULT 'default',
	name TEXT NOT NULL,
	region TEXT NOT NULL DEFAULT '',
	attributes TEXT NOT NULL DEFAULT '{}',
	url TEXT NOT NULL DEFAULT '',
	created_at TEXT,
	updated_at TEXT,
	PRIMARY KEY (workspace, name)
);
CREATE TABLE IF NOT EXISTS aws_sqs_messages (
	workspace TEXT NOT NULL DEFAULT 'default',
	id TEXT NOT NULL,
	queue_name TEXT NOT NULL,
	body TEXT NOT NULL DEFAULT '',
	receipt_handle TEXT NOT NULL DEFAULT '',
	attributes TEXT NOT NULL DEFAULT '{}',
	sent_at TEXT,
	visible_at INTEGER NOT NULL DEFAULT 0,
	receive_count INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (workspace, id)
);`}}
}

func (s *sqsService) RegisterHTTP(mux *http.ServeMux) {
	mux.HandleFunc("/", s.serve)
}

func (s *sqsService) queueURL(name string) string {
	return fmt.Sprintf("%s/%s/%s", s.providerURL(), accountID, name)
}

// queueNameFromURL resolves a QueueUrl (or bare name) to a queue name.
func queueNameFromURL(u string) string {
	u = strings.TrimSuffix(u, "/")
	if i := strings.LastIndexByte(u, '/'); i >= 0 {
		return u[i+1:]
	}
	return u
}

func (s *sqsService) queueExists(form url.Values, name string) bool {
	row, _ := s.getPrimary(formContext(form), "aws_sqs_queues", name)
	return row != nil
}

func (s *sqsService) queueAttrs(form url.Values, name string) map[string]any {
	row, _ := s.getPrimary(formContext(form), "aws_sqs_queues", name)
	a := map[string]any{}
	if row != nil {
		unmarshalJSON(row.Attributes, &a)
	}
	return a
}

func (s *sqsService) serve(w http.ResponseWriter, r *http.Request) {
	form, err := parseForm(r)
	if err != nil {
		queryError(w, http.StatusBadRequest, "InvalidRequest", err.Error())
		return
	}
	switch form.Get("Action") {
	case "CreateQueue":
		s.createQueue(w, form)
	case "GetQueueUrl":
		s.getQueueURL(w, form)
	case "ListQueues":
		s.listQueues(w, form)
	case "DeleteQueue":
		s.deleteQueue(w, form)
	case "SendMessage":
		s.sendMessage(w, form)
	case "SendMessageBatch":
		s.sendMessageBatch(w, form)
	case "ReceiveMessage":
		s.receiveMessage(w, form)
	case "DeleteMessage":
		s.deleteMessage(w, form)
	case "DeleteMessageBatch":
		s.deleteMessageBatch(w, form)
	case "PurgeQueue":
		s.purgeQueue(w, form)
	case "GetQueueAttributes":
		s.getQueueAttributes(w, form)
	case "SetQueueAttributes":
		s.setQueueAttributes(w, form)
	default:
		queryError(w, http.StatusBadRequest, "InvalidAction", "unknown or unsupported action: "+form.Get("Action"))
	}
}

func (s *sqsService) createQueue(w http.ResponseWriter, form url.Values) {
	name := form.Get("QueueName")
	if name == "" {
		queryError(w, http.StatusBadRequest, "MissingParameter", "QueueName is required")
		return
	}
	attrs := map[string]any{
		"VisibilityTimeout":             "30",
		"DelaySeconds":                  "0",
		"MessageRetentionPeriod":        "345600",
		"MaximumMessageSize":            "262144",
		"ReceiveMessageWaitTimeSeconds": "0",
	}
	for i := 1; ; i++ {
		k, v := form.Get(fmt.Sprintf("Attribute.%d.Name", i)), form.Get(fmt.Sprintf("Attribute.%d.Value", i))
		if k == "" {
			break
		}
		attrs[k] = v
	}
	// FIFO flag.
	if strings.HasSuffix(name, ".fifo") {
		attrs["FifoQueue"] = "true"
	}
	aj, _ := marshalJSON(attrs)
	url := s.queueURL(name)
	if err := s.putPrimary(formContext(form), "aws_sqs_queues", name, s.region(), aj, []string{"url"}, []any{url}); err != nil {
		queryError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	s.register(formContext(form), "sqs", "queue", name, s.region(), attrs)
	queryResponse(w, "CreateQueue", sqsXMLNS,
		fmt.Sprintf(`<CreateQueueResult><QueueUrl>%s</QueueUrl></CreateQueueResult>`, xmlEsc(url)))
}

func (s *sqsService) getQueueURL(w http.ResponseWriter, form url.Values) {
	name := form.Get("QueueName")
	if !s.queueExists(form, name) {
		queryError(w, http.StatusBadRequest, "AWS.SimpleQueueService.NonExistentQueue", "The specified queue does not exist.")
		return
	}
	queryResponse(w, "GetQueueUrl", sqsXMLNS,
		fmt.Sprintf(`<GetQueueUrlResult><QueueUrl>%s</QueueUrl></GetQueueUrlResult>`, xmlEsc(s.queueURL(name))))
}

func (s *sqsService) listQueues(w http.ResponseWriter, form url.Values) {
	prefix := form.Get("QueueNamePrefix")
	rows, err := s.listPrimary(formContext(form), "aws_sqs_queues")
	if err != nil {
		queryError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	var b strings.Builder
	b.WriteString(`<ListQueuesResult>`)
	for _, row := range rows {
		if prefix != "" && !strings.HasPrefix(row.Name, prefix) {
			continue
		}
		fmt.Fprintf(&b, `<QueueUrl>%s</QueueUrl>`, xmlEsc(s.queueURL(row.Name)))
	}
	b.WriteString(`</ListQueuesResult>`)
	queryResponse(w, "ListQueues", sqsXMLNS, b.String())
}

func (s *sqsService) deleteQueue(w http.ResponseWriter, form url.Values) {
	name := queueNameFromURL(form.Get("QueueUrl"))
	if !s.queueExists(form, name) {
		queryError(w, http.StatusBadRequest, "AWS.SimpleQueueService.NonExistentQueue", "The specified queue does not exist.")
		return
	}
	s.store().DB().Exec(s.store().Rebind(`DELETE FROM aws_sqs_messages WHERE workspace = ? AND queue_name = ?`), workspacectx.From(formContext(form)), name)
	s.deletePrimary(formContext(form), "aws_sqs_queues", name)
	s.deregister(formContext(form), "sqs", "queue", name)
	s.store().RemoveLinksForContext(formContext(form), db.ResourceID("aws", "sqs", "queue", name))
	queryResponse(w, "DeleteQueue", sqsXMLNS, "")
}

// enqueue inserts one message; used by SendMessage and by the SNS fan-out.
func (s *sqsService) enqueue(form url.Values, queue, body string, attrsJSON string) (string, error) {
	id := uuid4()
	delay := 0
	if v, ok := s.queueAttrs(form, queue)["DelaySeconds"].(string); ok {
		delay, _ = strconv.Atoi(v)
	}
	_, err := s.store().DB().Exec(s.store().Rebind(
		`INSERT INTO aws_sqs_messages (workspace, id, queue_name, body, receipt_handle, attributes, sent_at, visible_at, receive_count)
		 VALUES (?, ?, ?, ?, '', ?, ?, ?, 0)`),
		workspacectx.From(formContext(form)), id, queue, body, attrsJSON, s.nowTS(formContext(form)), s.store().Now(formContext(form)).Unix()+int64(delay))
	return id, err
}

func (s *sqsService) sendMessage(w http.ResponseWriter, form url.Values) {
	queue := queueNameFromURL(form.Get("QueueUrl"))
	if !s.queueExists(form, queue) {
		queryError(w, http.StatusBadRequest, "AWS.SimpleQueueService.NonExistentQueue", "The specified queue does not exist.")
		return
	}
	body := form.Get("MessageBody")
	attrs := map[string]any{}
	if d := form.Get("DelaySeconds"); d != "" {
		attrs["DelaySeconds"] = d
	}
	aj, _ := marshalJSON(attrs)
	id, err := s.enqueue(form, queue, body, aj)
	if err != nil {
		queryError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	if d := form.Get("DelaySeconds"); d != "" {
		if sec, err := strconv.Atoi(d); err == nil && sec > 0 {
			s.store().DB().Exec(s.store().Rebind(
				`UPDATE aws_sqs_messages SET visible_at = ? WHERE workspace = ? AND id = ?`), s.store().Now(formContext(form)).Unix()+int64(sec), workspacectx.From(formContext(form)), id)
		}
	}
	queryResponse(w, "SendMessage", sqsXMLNS, fmt.Sprintf(
		`<SendMessageResult><MD5OfMessageBody>%s</MD5OfMessageBody><MessageId>%s</MessageId></SendMessageResult>`,
		md5hex([]byte(body)), id))
}

func (s *sqsService) sendMessageBatch(w http.ResponseWriter, form url.Values) {
	queue := queueNameFromURL(form.Get("QueueUrl"))
	if !s.queueExists(form, queue) {
		queryError(w, http.StatusBadRequest, "AWS.SimpleQueueService.NonExistentQueue", "The specified queue does not exist.")
		return
	}
	var b strings.Builder
	b.WriteString(`<SendMessageBatchResult>`)
	for i := 1; i <= 10; i++ {
		entryID := form.Get(fmt.Sprintf("SendMessageBatchRequestEntry.%d.Id", i))
		if entryID == "" {
			continue
		}
		body := form.Get(fmt.Sprintf("SendMessageBatchRequestEntry.%d.MessageBody", i))
		id, err := s.enqueue(form, queue, body, "{}")
		if err != nil {
			fmt.Fprintf(&b, `<BatchResultErrorEntry><Id>%s</Id><SenderFault>true</SenderFault><Code>InternalError</Code><Message>%s</Message></BatchResultErrorEntry>`,
				xmlEsc(entryID), xmlEsc(err.Error()))
			continue
		}
		fmt.Fprintf(&b, `<SendMessageBatchResultEntry><Id>%s</Id><MessageId>%s</MessageId><MD5OfMessageBody>%s</MD5OfMessageBody></SendMessageBatchResultEntry>`,
			xmlEsc(entryID), id, md5hex([]byte(body)))
	}
	b.WriteString(`</SendMessageBatchResult>`)
	queryResponse(w, "SendMessageBatch", sqsXMLNS, b.String())
}

func (s *sqsService) receiveMessage(w http.ResponseWriter, form url.Values) {
	queue := queueNameFromURL(form.Get("QueueUrl"))
	if !s.queueExists(form, queue) {
		queryError(w, http.StatusBadRequest, "AWS.SimpleQueueService.NonExistentQueue", "The specified queue does not exist.")
		return
	}
	maxN, _ := strconv.Atoi(form.Get("MaxNumberOfMessages"))
	if maxN <= 0 {
		maxN = 1
	}
	if maxN > 10 {
		maxN = 10
	}
	visibility := 30
	if v := form.Get("VisibilityTimeout"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			visibility = n
		}
	} else if v, ok := s.queueAttrs(form, queue)["VisibilityTimeout"].(string); ok {
		if n, err := strconv.Atoi(v); err == nil {
			visibility = n
		}
	}
	now := s.store().Now(formContext(form)).Unix()
	rows, err := s.store().DB().Query(s.store().Rebind(
		`SELECT id, body, receive_count FROM aws_sqs_messages
		 WHERE workspace = ? AND queue_name = ? AND visible_at <= ? ORDER BY sent_at LIMIT ?`), workspacectx.From(formContext(form)), queue, now, maxN)
	if err != nil {
		queryError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	type msg struct {
		id, body string
		count    int
	}
	var msgs []msg
	for rows.Next() {
		var m msg
		rows.Scan(&m.id, &m.body, &m.count)
		msgs = append(msgs, m)
	}
	rows.Close()

	var b strings.Builder
	b.WriteString(`<ReceiveMessageResult>`)
	for _, m := range msgs {
		receipt := randHex(32)
		s.store().DB().Exec(s.store().Rebind(
			`UPDATE aws_sqs_messages SET visible_at = ?, receipt_handle = ?, receive_count = receive_count + 1 WHERE workspace = ? AND id = ?`),
			now+int64(visibility), receipt, workspacectx.From(formContext(form)), m.id)
		fmt.Fprintf(&b, `<Message><MessageId>%s</MessageId><ReceiptHandle>%s</ReceiptHandle><MD5OfBody>%s</MD5OfBody><Body>%s</Body>`+
			`<Attribute><Name>ApproximateReceiveCount</Name><Value>%d</Value></Attribute>`+
			`<Attribute><Name>SentTimestamp</Name><Value>%d</Value></Attribute></Message>`,
			m.id, receipt, md5hex([]byte(m.body)), xmlEsc(m.body), m.count+1, now*1000)
	}
	b.WriteString(`</ReceiveMessageResult>`)
	queryResponse(w, "ReceiveMessage", sqsXMLNS, b.String())
}

func (s *sqsService) deleteMessage(w http.ResponseWriter, form url.Values) {
	queue := queueNameFromURL(form.Get("QueueUrl"))
	if !s.queueExists(form, queue) {
		queryError(w, http.StatusBadRequest, "AWS.SimpleQueueService.NonExistentQueue", "The specified queue does not exist.")
		return
	}
	s.store().DB().Exec(s.store().Rebind(
		`DELETE FROM aws_sqs_messages WHERE workspace = ? AND queue_name = ? AND receipt_handle = ?`),
		workspacectx.From(formContext(form)), queue, form.Get("ReceiptHandle"))
	queryResponse(w, "DeleteMessage", sqsXMLNS, "")
}

func (s *sqsService) deleteMessageBatch(w http.ResponseWriter, form url.Values) {
	queue := queueNameFromURL(form.Get("QueueUrl"))
	var b strings.Builder
	b.WriteString(`<DeleteMessageBatchResult>`)
	for i := 1; i <= 10; i++ {
		entryID := form.Get(fmt.Sprintf("DeleteMessageBatchRequestEntry.%d.Id", i))
		if entryID == "" {
			continue
		}
		receipt := form.Get(fmt.Sprintf("DeleteMessageBatchRequestEntry.%d.ReceiptHandle", i))
		s.store().DB().Exec(s.store().Rebind(
			`DELETE FROM aws_sqs_messages WHERE workspace = ? AND queue_name = ? AND receipt_handle = ?`), workspacectx.From(formContext(form)), queue, receipt)
		fmt.Fprintf(&b, `<DeleteMessageBatchResultEntry><Id>%s</Id></DeleteMessageBatchResultEntry>`, xmlEsc(entryID))
	}
	b.WriteString(`</DeleteMessageBatchResult>`)
	queryResponse(w, "DeleteMessageBatch", sqsXMLNS, b.String())
}

func (s *sqsService) purgeQueue(w http.ResponseWriter, form url.Values) {
	queue := queueNameFromURL(form.Get("QueueUrl"))
	if !s.queueExists(form, queue) {
		queryError(w, http.StatusBadRequest, "AWS.SimpleQueueService.NonExistentQueue", "The specified queue does not exist.")
		return
	}
	s.store().DB().Exec(s.store().Rebind(`DELETE FROM aws_sqs_messages WHERE workspace = ? AND queue_name = ?`), workspacectx.From(formContext(form)), queue)
	queryResponse(w, "PurgeQueue", sqsXMLNS, "")
}

func (s *sqsService) getQueueAttributes(w http.ResponseWriter, form url.Values) {
	queue := queueNameFromURL(form.Get("QueueUrl"))
	if !s.queueExists(form, queue) {
		queryError(w, http.StatusBadRequest, "AWS.SimpleQueueService.NonExistentQueue", "The specified queue does not exist.")
		return
	}
	attrs := s.queueAttrs(form, queue)
	now := s.store().Now(formContext(form)).Unix()
	var visible, invisible int
	s.store().DB().QueryRow(s.store().Rebind(
		`SELECT COUNT(*) FROM aws_sqs_messages WHERE workspace = ? AND queue_name = ? AND visible_at <= ?`), workspacectx.From(formContext(form)), queue, now).Scan(&visible)
	s.store().DB().QueryRow(s.store().Rebind(
		`SELECT COUNT(*) FROM aws_sqs_messages WHERE workspace = ? AND queue_name = ? AND visible_at > ?`), workspacectx.From(formContext(form)), queue, now).Scan(&invisible)
	attrs["ApproximateNumberOfMessages"] = strconv.Itoa(visible)
	attrs["ApproximateNumberOfMessagesNotVisible"] = strconv.Itoa(invisible)
	attrs["QueueArn"] = arn("sqs", s.region(), queue)

	names := map[string]bool{}
	for i := 1; ; i++ {
		n := form.Get(fmt.Sprintf("AttributeName.%d", i))
		if n == "" {
			break
		}
		names[n] = true
	}
	var b strings.Builder
	b.WriteString(`<GetQueueAttributesResult>`)
	for k, v := range attrs {
		if len(names) > 0 && !names["All"] && !names[k] {
			continue
		}
		fmt.Fprintf(&b, `<Attribute><Name>%s</Name><Value>%v</Value></Attribute>`, xmlEsc(k), xmlEsc(fmt.Sprint(v)))
	}
	b.WriteString(`</GetQueueAttributesResult>`)
	queryResponse(w, "GetQueueAttributes", sqsXMLNS, b.String())
}

func (s *sqsService) setQueueAttributes(w http.ResponseWriter, form url.Values) {
	queue := queueNameFromURL(form.Get("QueueUrl"))
	if !s.queueExists(form, queue) {
		queryError(w, http.StatusBadRequest, "AWS.SimpleQueueService.NonExistentQueue", "The specified queue does not exist.")
		return
	}
	updates := map[string]any{}
	for i := 1; ; i++ {
		k, v := form.Get(fmt.Sprintf("Attribute.%d.Name", i)), form.Get(fmt.Sprintf("Attribute.%d.Value", i))
		if k == "" {
			break
		}
		updates[k] = v
	}
	s.updateAttrs(formContext(form), "aws_sqs_queues", queue, func(a map[string]any) {
		for k, v := range updates {
			a[k] = v
		}
	})
	queryResponse(w, "SetQueueAttributes", sqsXMLNS, "")
}
