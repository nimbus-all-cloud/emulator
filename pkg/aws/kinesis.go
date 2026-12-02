package aws

// Kinesis emulates the native Kinesis_20131202 JSON protocol with one shard
// per stream. Records and iterator positions are durable and workspace-local,
// which makes SDK and Terraform tests deterministic without background
// workers.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

type kinesisService struct{ svc }

func newKinesis(d gateway.Deps) gateway.Service { return &kinesisService{svc{deps: d}} }
func (s *kinesisService) Provider() string      { return "aws" }
func (s *kinesisService) Name() string          { return "kinesis" }
func (s *kinesisService) Migrations() []db.Migration {
	return []db.Migration{{Name: "aws/kinesis/001_init", SQL: `
CREATE TABLE IF NOT EXISTS aws_kinesis_streams (
  workspace TEXT NOT NULL DEFAULT 'default', name TEXT NOT NULL,
  region TEXT NOT NULL DEFAULT '', attributes TEXT NOT NULL DEFAULT '{}',
  created_at TEXT, updated_at TEXT, PRIMARY KEY (workspace,name)
);
CREATE TABLE IF NOT EXISTS aws_kinesis_records (
  workspace TEXT NOT NULL DEFAULT 'default', stream_name TEXT NOT NULL,
  sequence INTEGER NOT NULL, partition_key TEXT NOT NULL, data TEXT NOT NULL,
  created_at TEXT NOT NULL, PRIMARY KEY (workspace,stream_name,sequence)
);
CREATE INDEX IF NOT EXISTS idx_aws_kinesis_records_stream
  ON aws_kinesis_records(workspace,stream_name,sequence);
`}}
}
func (s *kinesisService) RegisterHTTP(mux *http.ServeMux) { mux.HandleFunc("POST /", s.serve) }

func (s *kinesisService) serve(w http.ResponseWriter, r *http.Request) {
	body := map[string]any{}
	if err := readJSONBody(r, &body); err != nil {
		jsonError(w, http.StatusBadRequest, "InvalidArgumentException", "invalid JSON body")
		return
	}
	switch targetOp(r) {
	case "CreateStream":
		s.createStream(r.Context(), w, body)
	case "ListStreams":
		s.listStreams(r.Context(), w, body)
	case "DescribeStream", "DescribeStreamSummary":
		s.describeStream(r.Context(), w, body, targetOp(r))
	case "DeleteStream":
		s.deleteStream(r.Context(), w, body)
	case "PutRecord":
		s.putRecord(r.Context(), w, body)
	case "PutRecords":
		s.putRecords(r.Context(), w, body)
	case "GetShardIterator":
		s.getShardIterator(r.Context(), w, body)
	case "GetRecords":
		s.getRecords(r.Context(), w, body)
	case "AddTagsToStream", "RemoveTagsFromStream", "ListTagsForStream":
		s.tags(r.Context(), w, body, targetOp(r))
	default:
		jsonError(w, http.StatusBadRequest, "InvalidArgumentException", "unsupported Kinesis operation: "+targetOp(r))
	}
}

func kinesisName(body map[string]any) string {
	name := str(body["StreamName"])
	if name == "" {
		name = awsNameFromARN(str(body["StreamARN"]))
	}
	return name
}

func (s *kinesisService) stream(ctx context.Context, name string) (*primaryRow, map[string]any) {
	row, _ := s.getPrimary(ctx, "aws_kinesis_streams", name)
	if row == nil {
		return nil, nil
	}
	attrs := map[string]any{}
	unmarshalJSON(row.Attributes, &attrs)
	return row, attrs
}

func (s *kinesisService) streamARN(name string) string {
	return arn("kinesis", s.region(), "stream/"+name)
}

func (s *kinesisService) createStream(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	name := kinesisName(body)
	if name == "" {
		jsonError(w, http.StatusBadRequest, "InvalidArgumentException", "StreamName is required")
		return
	}
	if row, _ := s.stream(ctx, name); row != nil {
		jsonError(w, http.StatusBadRequest, "ResourceInUseException", "stream already exists")
		return
	}
	shards := intOf(body["ShardCount"])
	if shards <= 0 {
		shards = 1
	}
	attrs := map[string]any{
		"StreamName": name, "StreamARN": s.streamARN(name), "StreamStatus": "ACTIVE",
		"StreamModeDetails": map[string]any{"StreamMode": stringOr(mapString(body["StreamModeDetails"], "StreamMode"), "PROVISIONED")},
		"OpenShardCount":    shards, "RetentionPeriodHours": 24, "Tags": valueOr(body["Tags"], map[string]any{}),
	}
	encoded, _ := marshalJSON(attrs)
	if err := s.putPrimary(ctx, "aws_kinesis_streams", name, s.region(), encoded, nil, nil); err != nil {
		jsonError(w, http.StatusInternalServerError, "InternalFailure", err.Error())
		return
	}
	s.register(ctx, "kinesis", "stream", name, s.region(), attrs)
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *kinesisService) listStreams(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	rows, err := s.listPrimary(ctx, "aws_kinesis_streams")
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "InternalFailure", err.Error())
		return
	}
	names, summaries := []string{}, []any{}
	for _, row := range rows {
		attrs := map[string]any{}
		unmarshalJSON(row.Attributes, &attrs)
		names = append(names, row.Name)
		summaries = append(summaries, map[string]any{
			"StreamName": row.Name, "StreamARN": s.streamARN(row.Name),
			"StreamStatus":      stringOr(attrs["StreamStatus"], "ACTIVE"),
			"StreamModeDetails": valueOr(attrs["StreamModeDetails"], map[string]any{"StreamMode": "PROVISIONED"}),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"StreamNames": names, "StreamSummaries": summaries, "HasMoreStreams": false})
}

func (s *kinesisService) description(name string, attrs map[string]any) map[string]any {
	shardCount := intOf(attrs["OpenShardCount"])
	if shardCount <= 0 {
		shardCount = 1
	}
	shards := make([]any, 0, shardCount)
	for i := 0; i < shardCount; i++ {
		shards = append(shards, map[string]any{
			"ShardId":             fmt.Sprintf("shardId-%012d", i),
			"HashKeyRange":        map[string]any{"StartingHashKey": "0", "EndingHashKey": "340282366920938463463374607431768211455"},
			"SequenceNumberRange": map[string]any{"StartingSequenceNumber": "1"},
		})
	}
	return map[string]any{
		"StreamName": name, "StreamARN": s.streamARN(name), "StreamStatus": "ACTIVE",
		"Shards": shards, "HasMoreShards": false, "RetentionPeriodHours": 24,
		"EnhancedMonitoring": []any{}, "EncryptionType": "NONE",
		"StreamModeDetails": valueOr(attrs["StreamModeDetails"], map[string]any{"StreamMode": "PROVISIONED"}),
	}
}

func (s *kinesisService) describeStream(ctx context.Context, w http.ResponseWriter, body map[string]any, operation string) {
	name := kinesisName(body)
	_, attrs := s.stream(ctx, name)
	if attrs == nil {
		jsonError(w, http.StatusBadRequest, "ResourceNotFoundException", "stream not found")
		return
	}
	description := s.description(name, attrs)
	if operation == "DescribeStreamSummary" {
		summary := map[string]any{}
		for key, value := range description {
			if key != "Shards" && key != "HasMoreShards" {
				summary[key] = value
			}
		}
		summary["OpenShardCount"] = len(description["Shards"].([]any))
		writeJSON(w, http.StatusOK, map[string]any{"StreamDescriptionSummary": summary})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"StreamDescription": description})
}

func (s *kinesisService) deleteStream(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	name := kinesisName(body)
	if row, _ := s.stream(ctx, name); row == nil {
		jsonError(w, http.StatusBadRequest, "ResourceNotFoundException", "stream not found")
		return
	}
	_, _ = s.store().DB().Exec(s.store().Rebind(`DELETE FROM aws_kinesis_records WHERE workspace=? AND stream_name=?`), workspacectx.From(ctx), name)
	_ = s.deletePrimary(ctx, "aws_kinesis_streams", name)
	s.deregister(ctx, "kinesis", "stream", name)
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *kinesisService) appendRecord(ctx context.Context, stream, partitionKey, data string) (int64, error) {
	if row, _ := s.stream(ctx, stream); row == nil {
		return 0, fmt.Errorf("stream not found")
	}
	var sequence int64
	if err := s.store().DB().QueryRow(s.store().Rebind(`SELECT COALESCE(MAX(sequence),0)+1 FROM aws_kinesis_records WHERE workspace=? AND stream_name=?`), workspacectx.From(ctx), stream).Scan(&sequence); err != nil {
		return 0, err
	}
	_, err := s.store().DB().Exec(s.store().Rebind(`INSERT INTO aws_kinesis_records(workspace,stream_name,sequence,partition_key,data,created_at) VALUES(?,?,?,?,?,?)`),
		workspacectx.From(ctx), stream, sequence, partitionKey, data, s.nowTS(ctx))
	return sequence, err
}

func (s *kinesisService) putRecord(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	stream := kinesisName(body)
	sequence, err := s.appendRecord(ctx, stream, str(body["PartitionKey"]), str(body["Data"]))
	if err != nil {
		jsonError(w, http.StatusBadRequest, "ResourceNotFoundException", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ShardId": "shardId-000000000000", "SequenceNumber": strconv.FormatInt(sequence, 10)})
}

func (s *kinesisService) putRecords(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	stream := kinesisName(body)
	records := []any{}
	failed := 0
	for _, raw := range asList(body["Records"]) {
		record, _ := raw.(map[string]any)
		sequence, err := s.appendRecord(ctx, stream, str(record["PartitionKey"]), str(record["Data"]))
		if err != nil {
			failed++
			records = append(records, map[string]any{"ErrorCode": "ResourceNotFoundException", "ErrorMessage": err.Error()})
			continue
		}
		records = append(records, map[string]any{"ShardId": "shardId-000000000000", "SequenceNumber": strconv.FormatInt(sequence, 10)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"FailedRecordCount": failed, "Records": records})
}

type kinesisIterator struct {
	Stream string `json:"stream"`
	After  int64  `json:"after"`
}

func encodeKinesisIterator(iterator kinesisIterator) string {
	payload, _ := json.Marshal(iterator)
	return base64.RawURLEncoding.EncodeToString(payload)
}

func decodeKinesisIterator(value string) (kinesisIterator, error) {
	var iterator kinesisIterator
	payload, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return iterator, err
	}
	err = json.Unmarshal(payload, &iterator)
	return iterator, err
}

func (s *kinesisService) getShardIterator(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	name := kinesisName(body)
	if row, _ := s.stream(ctx, name); row == nil {
		jsonError(w, http.StatusBadRequest, "ResourceNotFoundException", "stream not found")
		return
	}
	after := int64(0)
	sequence, _ := strconv.ParseInt(str(body["StartingSequenceNumber"]), 10, 64)
	switch str(body["ShardIteratorType"]) {
	case "LATEST":
		_ = s.store().DB().QueryRow(s.store().Rebind(`SELECT COALESCE(MAX(sequence),0) FROM aws_kinesis_records WHERE workspace=? AND stream_name=?`), workspacectx.From(ctx), name).Scan(&after)
	case "AT_SEQUENCE_NUMBER":
		after = sequence - 1
	case "AFTER_SEQUENCE_NUMBER":
		after = sequence
	}
	writeJSON(w, http.StatusOK, map[string]any{"ShardIterator": encodeKinesisIterator(kinesisIterator{Stream: name, After: after})})
}

func (s *kinesisService) getRecords(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	iterator, err := decodeKinesisIterator(str(body["ShardIterator"]))
	if err != nil || iterator.Stream == "" {
		jsonError(w, http.StatusBadRequest, "InvalidArgumentException", "invalid ShardIterator")
		return
	}
	limit := intOf(body["Limit"])
	if limit <= 0 || limit > 10000 {
		limit = 10000
	}
	rows, err := s.store().DB().Query(s.store().Rebind(`SELECT sequence,partition_key,data,created_at FROM aws_kinesis_records WHERE workspace=? AND stream_name=? AND sequence>? ORDER BY sequence LIMIT ?`),
		workspacectx.From(ctx), iterator.Stream, iterator.After, limit)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "InternalFailure", err.Error())
		return
	}
	defer rows.Close()
	records := []any{}
	last := iterator.After
	for rows.Next() {
		var sequence int64
		var partitionKey, data, createdAt string
		if err := rows.Scan(&sequence, &partitionKey, &data, &createdAt); err != nil {
			jsonError(w, http.StatusInternalServerError, "InternalFailure", err.Error())
			return
		}
		last = sequence
		records = append(records, map[string]any{
			"SequenceNumber": strconv.FormatInt(sequence, 10), "PartitionKey": partitionKey,
			"Data": data, "ApproximateArrivalTimestamp": createdAt,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"Records": records, "MillisBehindLatest": 0,
		"NextShardIterator": encodeKinesisIterator(kinesisIterator{Stream: iterator.Stream, After: last}),
	})
}

func (s *kinesisService) tags(ctx context.Context, w http.ResponseWriter, body map[string]any, operation string) {
	name := kinesisName(body)
	row, attrs := s.stream(ctx, name)
	if row == nil {
		jsonError(w, http.StatusBadRequest, "ResourceNotFoundException", "stream not found")
		return
	}
	tags := map[string]any{}
	if existing, ok := attrs["Tags"].(map[string]any); ok {
		for key, value := range existing {
			tags[key] = value
		}
	}
	if operation == "AddTagsToStream" {
		if additions, ok := body["Tags"].(map[string]any); ok {
			for key, value := range additions {
				tags[key] = value
			}
		}
	} else if operation == "RemoveTagsFromStream" {
		for _, key := range stringList(body["TagKeys"]) {
			delete(tags, key)
		}
	}
	attrs["Tags"] = tags
	encoded, _ := marshalJSON(attrs)
	_ = s.putPrimary(ctx, "aws_kinesis_streams", name, row.Region, encoded, nil, nil)
	s.register(ctx, "kinesis", "stream", name, row.Region, attrs)
	if operation == "ListTagsForStream" {
		items := []any{}
		for key, value := range tags {
			items = append(items, map[string]any{"Key": key, "Value": fmt.Sprint(value)})
		}
		writeJSON(w, http.StatusOK, map[string]any{"Tags": items, "HasMoreTags": false})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}
