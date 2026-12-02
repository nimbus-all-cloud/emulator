package aws

// SQS flow tests: CreateQueue, SendMessage, ReceiveMessage (visibility),
// DeleteMessage, attributes, purge; SNS fan-out to SQS with resource_links.

import (
	"net/http"
	"strings"
	"testing"

	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
)

func TestSQSAdvertisesConfiguredProviderEndpoint(t *testing.T) {
	svc := &sqsService{svc{deps: gateway.Deps{Config: gateway.Config{
		Port:        "1704",
		PublicURL:   "http://localhost:1704",
		ProviderURL: "http://127.0.0.1:1705/",
	}}}}
	if got, want := svc.queueURL("jobs"), "http://127.0.0.1:1705/000000000000/jobs"; got != want {
		t.Fatalf("queueURL() = %q, want %q", got, want)
	}
}

func TestSQSSendReceiveDelete(t *testing.T) {
	srv, store := newAWSHarness(t)
	base := srv.URL + "/aws/"

	// CreateQueue
	code, body := formPost(t, base, map[string]string{"Action": "CreateQueue", "QueueName": "q1"})
	if code != http.StatusOK || !strings.Contains(string(body), "<QueueUrl>") {
		t.Fatalf("CreateQueue: %d %s", code, body)
	}
	queueURL := between(string(body), "<QueueUrl>", "</QueueUrl>")

	// Registry write-through.
	res, _ := store.ListResources("aws", "sqs")
	if len(res) != 1 || res[0].Type != "queue" || res[0].Name != "q1" {
		t.Fatalf("registry: %+v", res)
	}

	// SendMessage
	code, body = formPost(t, base, map[string]string{
		"Action": "SendMessage", "QueueUrl": queueURL, "MessageBody": "hello world",
	})
	if code != http.StatusOK || !strings.Contains(string(body), "<MessageId>") {
		t.Fatalf("SendMessage: %d %s", code, body)
	}

	// GetQueueAttributes → ApproximateNumberOfMessages = 1
	code, body = formPost(t, base, map[string]string{
		"Action": "GetQueueAttributes", "QueueUrl": queueURL, "AttributeName.1": "ApproximateNumberOfMessages",
	})
	if !strings.Contains(string(body), "<Value>1</Value>") {
		t.Fatalf("GetQueueAttributes: %d %s", code, body)
	}

	// ReceiveMessage
	code, body = formPost(t, base, map[string]string{"Action": "ReceiveMessage", "QueueUrl": queueURL})
	if code != http.StatusOK || !strings.Contains(string(body), "<Body>hello world</Body>") {
		t.Fatalf("ReceiveMessage: %d %s", code, body)
	}
	receipt := between(string(body), "<ReceiptHandle>", "</ReceiptHandle>")
	if receipt == "" {
		t.Fatalf("no receipt handle: %s", body)
	}

	// Message is now invisible — a second receive returns nothing.
	code, body = formPost(t, base, map[string]string{"Action": "ReceiveMessage", "QueueUrl": queueURL})
	if strings.Contains(string(body), "<Message>") {
		t.Fatalf("visibility timeout violated: %s", body)
	}

	// DeleteMessage
	code, _ = formPost(t, base, map[string]string{
		"Action": "DeleteMessage", "QueueUrl": queueURL, "ReceiptHandle": receipt,
	})
	if code != http.StatusOK {
		t.Fatalf("DeleteMessage: %d", code)
	}
	code, body = formPost(t, base, map[string]string{
		"Action": "GetQueueAttributes", "QueueUrl": queueURL, "AttributeName.1": "All",
	})
	if !strings.Contains(string(body), "<Name>ApproximateNumberOfMessages</Name><Value>0</Value>") {
		t.Fatalf("queue not empty after delete: %s", body)
	}

	// Batch send + purge.
	code, body = formPost(t, base, map[string]string{
		"Action": "SendMessageBatch", "QueueUrl": queueURL,
		"SendMessageBatchRequestEntry.1.Id":          "a",
		"SendMessageBatchRequestEntry.1.MessageBody": "m1",
		"SendMessageBatchRequestEntry.2.Id":          "b",
		"SendMessageBatchRequestEntry.2.MessageBody": "m2",
	})
	if code != http.StatusOK || strings.Count(string(body), "<SendMessageBatchResultEntry>") != 2 {
		t.Fatalf("SendMessageBatch: %d %s", code, body)
	}
	code, _ = formPost(t, base, map[string]string{"Action": "PurgeQueue", "QueueUrl": queueURL})
	if code != http.StatusOK {
		t.Fatalf("PurgeQueue: %d", code)
	}
	code, body = formPost(t, base, map[string]string{"Action": "ReceiveMessage", "QueueUrl": queueURL})
	if strings.Contains(string(body), "<Message>") {
		t.Fatalf("purge failed: %s", body)
	}

	// ListQueues + DeleteQueue.
	code, body = formPost(t, base, map[string]string{"Action": "ListQueues"})
	if !strings.Contains(string(body), queueURL) {
		t.Fatalf("ListQueues: %s", body)
	}
	code, _ = formPost(t, base, map[string]string{"Action": "DeleteQueue", "QueueUrl": queueURL})
	if code != http.StatusOK {
		t.Fatalf("DeleteQueue: %d", code)
	}
	res, _ = store.ListResources("aws", "sqs")
	if len(res) != 0 {
		t.Fatalf("registry after delete: %+v", res)
	}
}

func TestSNSFanoutToSQS(t *testing.T) {
	srv, store := newAWSHarness(t)
	base := srv.URL + "/aws/"

	code, body := formPost(t, base, map[string]string{"Action": "CreateTopic", "Name": "events"})
	if code != http.StatusOK {
		t.Fatalf("CreateTopic: %d %s", code, body)
	}
	topicARN := between(string(body), "<TopicArn>", "</TopicArn>")
	code, body = formPost(t, base, map[string]string{"Action": "CreateQueue", "QueueName": "sub-q"})
	queueURL := between(string(body), "<QueueUrl>", "</QueueUrl>")
	queueARN := "arn:aws:sqs:us-east-1:000000000000:sub-q"

	code, body = formPost(t, base, map[string]string{
		"Action": "Subscribe", "TopicArn": topicARN, "Protocol": "sqs", "Endpoint": queueARN,
	})
	if code != http.StatusOK || !strings.Contains(string(body), "<SubscriptionArn>") {
		t.Fatalf("Subscribe: %d %s", code, body)
	}

	// resource_links edge recorded (SPEC §8.1).
	links, err := store.ListLinks()
	if err != nil || len(links) != 1 || links[0].LinkType != "subscribes" {
		t.Fatalf("links: %v %+v", err, links)
	}
	if !strings.Contains(links[0].FromID, "sns/topic/events") || !strings.Contains(links[0].ToID, "sqs/queue/sub-q") {
		t.Fatalf("link endpoints: %+v", links[0])
	}

	// Publish fans out to the SQS queue.
	code, body = formPost(t, base, map[string]string{
		"Action": "Publish", "TopicArn": topicARN, "Message": "fanout-test", "Subject": "s",
	})
	if code != http.StatusOK || !strings.Contains(string(body), "<MessageId>") {
		t.Fatalf("Publish: %d %s", code, body)
	}
	code, body = formPost(t, base, map[string]string{"Action": "ReceiveMessage", "QueueUrl": queueURL})
	if !strings.Contains(string(body), "fanout-test") {
		t.Fatalf("fan-out message missing: %d %s", code, body)
	}

	// ListSubscriptionsByTopic.
	code, body = formPost(t, base, map[string]string{"Action": "ListSubscriptionsByTopic", "TopicArn": topicARN})
	if !strings.Contains(string(body), queueARN) {
		t.Fatalf("ListSubscriptionsByTopic: %s", body)
	}
	subARN := between(string(body), "<SubscriptionArn>", "</SubscriptionArn>")
	code, _ = formPost(t, base, map[string]string{"Action": "Unsubscribe", "SubscriptionArn": subARN})
	if code != http.StatusOK {
		t.Fatalf("Unsubscribe: %d", code)
	}
}
