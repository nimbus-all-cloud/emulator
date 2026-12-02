package aws

import (
	"context"
	"encoding/base64"
	"net/http"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
)

func (s *extendedAWSService) serveExtendedProtocol(w http.ResponseWriter, r *http.Request) {
	switch s.name {
	case "elbv2", "autoscaling", "cloudformation", "ses", "emr", "elasticache":
		s.serveExtendedQuery(w, r)
	case "acm":
		s.serveACM(w, r)
	case "dynamodbstreams":
		s.serveDynamoDBStreams(w, r)
	case "firehose":
		s.serveFirehose(w, r)
	case "glue":
		s.serveGlue(w, r)
	case "athena":
		s.serveAthena(w, r)
	case "ebs":
		s.serveEBS(w, r)
	default:
		jsonError(w, http.StatusBadRequest, "ValidationException", "unsupported service: "+s.name)
	}
}

func (s *extendedAWSService) jsonRequest(w http.ResponseWriter, r *http.Request) (map[string]any, bool) {
	body := map[string]any{}
	if err := readJSONBody(r, &body); err != nil {
		jsonError(w, http.StatusBadRequest, "ValidationException", "invalid JSON body")
		return nil, false
	}
	return body, true
}

// ACM -----------------------------------------------------------------------

func (s *extendedAWSService) serveACM(w http.ResponseWriter, r *http.Request) {
	body, ok := s.jsonRequest(w, r)
	if !ok {
		return
	}
	ctx, op := r.Context(), targetOp(r)
	switch op {
	case "RequestCertificate":
		domain := strings.TrimSpace(str(body["DomainName"]))
		if domain == "" {
			jsonError(w, http.StatusBadRequest, "ValidationException", "DomainName is required")
			return
		}
		certificateARN := s.requestARN(ctx, "acm", "certificate/"+uuid4())
		certificate := map[string]any{
			"CertificateArn": certificateARN, "DomainName": domain, "Status": "ISSUED",
			"Type": "AMAZON_ISSUED", "KeyAlgorithm": "RSA_2048", "InUseBy": []any{},
			"CreatedAt": s.nowTS(ctx), "IssuedAt": s.nowTS(ctx), "Tags": valueOr(body["Tags"], []any{}),
			"SubjectAlternativeNames": valueOr(body["SubjectAlternativeNames"], []any{domain}),
		}
		if err := s.putRegionalResource(ctx, "", domain, certificate); err != nil {
			jsonError(w, http.StatusInternalServerError, "InternalFailure", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"CertificateArn": certificateARN})
	case "ListCertificates":
		rows, err := s.regionalRows(ctx, "")
		if err != nil {
			jsonError(w, http.StatusInternalServerError, "InternalFailure", err.Error())
			return
		}
		items := []any{}
		for _, row := range rows {
			certificate := extendedAttributes(row)
			items = append(items, map[string]any{"CertificateArn": certificate["CertificateArn"], "DomainName": row.Name})
		}
		writeJSON(w, http.StatusOK, map[string]any{"CertificateSummaryList": items})
	case "DescribeCertificate", "DeleteCertificate", "ListTagsForCertificate", "AddTagsToCertificate", "RemoveTagsFromCertificate":
		certificateARN := str(body["CertificateArn"])
		row, certificate, err := s.findRegionalResource(ctx, "", func(attrs map[string]any) bool { return str(attrs["CertificateArn"]) == certificateARN })
		if err != nil {
			jsonError(w, http.StatusInternalServerError, "InternalFailure", err.Error())
			return
		}
		if row == nil {
			jsonError(w, http.StatusBadRequest, "ResourceNotFoundException", "certificate not found")
			return
		}
		switch op {
		case "DescribeCertificate":
			writeJSON(w, http.StatusOK, map[string]any{"Certificate": certificate})
		case "DeleteCertificate":
			_ = s.deleteRegionalResource(ctx, row)
			writeJSON(w, http.StatusOK, map[string]any{})
		case "ListTagsForCertificate":
			writeJSON(w, http.StatusOK, map[string]any{"Tags": valueOr(certificate["Tags"], []any{})})
		default:
			certificate["Tags"] = valueOr(body["Tags"], valueOr(certificate["Tags"], []any{}))
			_ = s.putRegionalResource(ctx, "", row.Name, certificate)
			writeJSON(w, http.StatusOK, map[string]any{})
		}
	default:
		jsonError(w, http.StatusBadRequest, "ValidationException", "unsupported ACM operation: "+op)
	}
}

// DynamoDB Streams ----------------------------------------------------------

func (s *extendedAWSService) serveDynamoDBStreams(w http.ResponseWriter, r *http.Request) {
	body, ok := s.jsonRequest(w, r)
	if !ok {
		return
	}
	ctx, op := r.Context(), targetOp(r)
	switch op {
	case "ListStreams":
		rows, err := s.regionalRows(ctx, "")
		if err != nil {
			jsonError(w, http.StatusInternalServerError, "InternalFailure", err.Error())
			return
		}
		streams := []any{}
		for _, row := range rows {
			stream := extendedAttributes(row)
			if table := str(body["TableName"]); table != "" && table != str(stream["TableName"]) {
				continue
			}
			streams = append(streams, map[string]any{"StreamArn": stream["StreamArn"], "TableName": stream["TableName"], "StreamLabel": stream["StreamLabel"]})
		}
		writeJSON(w, http.StatusOK, map[string]any{"Streams": streams})
	case "DescribeStream":
		streamARN := str(body["StreamArn"])
		_, stream, err := s.findRegionalResource(ctx, "", func(attrs map[string]any) bool { return str(attrs["StreamArn"]) == streamARN })
		if err != nil || stream == nil {
			jsonError(w, http.StatusBadRequest, "ResourceNotFoundException", "stream not found")
			return
		}
		description := map[string]any{
			"StreamArn": stream["StreamArn"], "StreamLabel": stream["StreamLabel"], "StreamStatus": "ENABLED",
			"StreamViewType": stringOr(stream["StreamViewType"], "NEW_AND_OLD_IMAGES"), "TableName": stream["TableName"],
			"CreationRequestDateTime": stream["CreationRequestDateTime"],
			"Shards":                  []any{map[string]any{"ShardId": "shardId-000000000000", "SequenceNumberRange": map[string]any{"StartingSequenceNumber": "1"}}},
		}
		writeJSON(w, http.StatusOK, map[string]any{"StreamDescription": description})
	case "GetShardIterator":
		payload := str(body["StreamArn"]) + "|" + str(body["ShardId"])
		writeJSON(w, http.StatusOK, map[string]any{"ShardIterator": base64.RawURLEncoding.EncodeToString([]byte(payload))})
	case "GetRecords":
		writeJSON(w, http.StatusOK, map[string]any{"Records": []any{}, "NextShardIterator": str(body["ShardIterator"])})
	default:
		jsonError(w, http.StatusBadRequest, "ValidationException", "unsupported DynamoDB Streams operation: "+op)
	}
}

// Kinesis Data Firehose -----------------------------------------------------

func (s *extendedAWSService) serveFirehose(w http.ResponseWriter, r *http.Request) {
	body, ok := s.jsonRequest(w, r)
	if !ok {
		return
	}
	ctx, op := r.Context(), targetOp(r)
	name := str(body["DeliveryStreamName"])
	switch op {
	case "CreateDeliveryStream":
		if name == "" {
			jsonError(w, http.StatusBadRequest, "InvalidArgumentException", "DeliveryStreamName is required")
			return
		}
		if row, _, _ := s.regionalResource(ctx, "", name); row != nil {
			jsonError(w, http.StatusBadRequest, "ResourceInUseException", "delivery stream already exists")
			return
		}
		stream := map[string]any{
			"DeliveryStreamName": name, "DeliveryStreamARN": s.requestARN(ctx, "firehose", "deliverystream/"+name),
			"DeliveryStreamStatus": "ACTIVE", "DeliveryStreamType": stringOr(body["DeliveryStreamType"], "DirectPut"),
			"VersionId": "1", "CreateTimestamp": s.nowTS(ctx), "Destinations": firehoseDestinations(body),
			"Tags": valueOr(body["Tags"], []any{}),
		}
		if err := s.putRegionalResource(ctx, "", name, stream); err != nil {
			jsonError(w, http.StatusInternalServerError, "ServiceUnavailableException", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"DeliveryStreamARN": stream["DeliveryStreamARN"]})
	case "ListDeliveryStreams":
		rows, err := s.regionalRows(ctx, "")
		if err != nil {
			jsonError(w, http.StatusInternalServerError, "ServiceUnavailableException", err.Error())
			return
		}
		names := make([]string, 0, len(rows))
		for _, row := range rows {
			names = append(names, row.Name)
		}
		writeJSON(w, http.StatusOK, map[string]any{"DeliveryStreamNames": names, "HasMoreDeliveryStreams": false})
	case "DescribeDeliveryStream":
		_, stream, _ := s.regionalResource(ctx, "", name)
		if stream == nil {
			jsonError(w, http.StatusBadRequest, "ResourceNotFoundException", "delivery stream not found")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"DeliveryStreamDescription": stream})
	case "DeleteDeliveryStream":
		row, _, _ := s.regionalResource(ctx, "", name)
		if row == nil {
			jsonError(w, http.StatusBadRequest, "ResourceNotFoundException", "delivery stream not found")
			return
		}
		_ = s.deleteRegionalResource(ctx, row)
		writeJSON(w, http.StatusOK, map[string]any{})
	case "PutRecord":
		if row, _, _ := s.regionalResource(ctx, "", name); row == nil {
			jsonError(w, http.StatusBadRequest, "ResourceNotFoundException", "delivery stream not found")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"RecordId": uuid4(), "Encrypted": false})
	case "PutRecordBatch":
		records := asList(body["Records"])
		responses := make([]any, len(records))
		for i := range responses {
			responses[i] = map[string]any{"RecordId": uuid4()}
		}
		writeJSON(w, http.StatusOK, map[string]any{"FailedPutCount": 0, "RequestResponses": responses, "Encrypted": false})
	default:
		jsonError(w, http.StatusBadRequest, "InvalidArgumentException", "unsupported Firehose operation: "+op)
	}
}

func firehoseDestinations(body map[string]any) []any {
	for _, key := range []string{"ExtendedS3DestinationConfiguration", "S3DestinationConfiguration", "HttpEndpointDestinationConfiguration", "ElasticsearchDestinationConfiguration", "RedshiftDestinationConfiguration", "SplunkDestinationConfiguration"} {
		if value, ok := body[key]; ok {
			return []any{map[string]any{"DestinationId": "destinationId-000000000001", key: value}}
		}
	}
	return []any{}
}

// Glue Data Catalog ---------------------------------------------------------

func (s *extendedAWSService) serveGlue(w http.ResponseWriter, r *http.Request) {
	body, ok := s.jsonRequest(w, r)
	if !ok {
		return
	}
	ctx, op := r.Context(), targetOp(r)
	switch op {
	case "CreateDatabase":
		input, _ := body["DatabaseInput"].(map[string]any)
		name := str(input["Name"])
		if name == "" {
			jsonError(w, http.StatusBadRequest, "InvalidInputException", "DatabaseInput.Name is required")
			return
		}
		database := map[string]any{"Name": name, "Description": str(input["Description"]), "LocationUri": str(input["LocationUri"]), "Parameters": valueOr(input["Parameters"], map[string]any{}), "CreateTime": s.nowTS(ctx), "CatalogId": accountID}
		if err := s.putRegionalResource(ctx, "database", name, database); err != nil {
			jsonError(w, http.StatusInternalServerError, "InternalServiceException", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{})
	case "GetDatabase", "DeleteDatabase":
		name := str(body["Name"])
		row, database, _ := s.regionalResource(ctx, "database", name)
		if row == nil {
			jsonError(w, http.StatusBadRequest, "EntityNotFoundException", "database not found")
			return
		}
		if op == "DeleteDatabase" {
			_ = s.deleteRegionalResource(ctx, row)
			for _, table := range mustRegionalRows(s, ctx, "table") {
				attrs := extendedAttributes(table)
				if str(attrs["DatabaseName"]) == name {
					_ = s.deleteRegionalResource(ctx, &table)
				}
			}
			writeJSON(w, http.StatusOK, map[string]any{})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"Database": database})
	case "GetDatabases":
		rows := mustRegionalRows(s, ctx, "database")
		databases := []any{}
		for _, row := range rows {
			databases = append(databases, extendedAttributes(row))
		}
		writeJSON(w, http.StatusOK, map[string]any{"DatabaseList": databases})
	case "CreateTable":
		databaseName := str(body["DatabaseName"])
		input, _ := body["TableInput"].(map[string]any)
		name := str(input["Name"])
		if databaseName == "" || name == "" {
			jsonError(w, http.StatusBadRequest, "InvalidInputException", "DatabaseName and TableInput.Name are required")
			return
		}
		table := map[string]any{"DatabaseName": databaseName, "Name": name, "Owner": stringOr(input["Owner"], "nimbus"), "TableType": stringOr(input["TableType"], "EXTERNAL_TABLE"), "StorageDescriptor": valueOr(input["StorageDescriptor"], map[string]any{}), "Parameters": valueOr(input["Parameters"], map[string]any{}), "CreateTime": s.nowTS(ctx), "CatalogId": accountID}
		if err := s.putRegionalResource(ctx, "table", databaseName+"/"+name, table); err != nil {
			jsonError(w, http.StatusInternalServerError, "InternalServiceException", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{})
	case "GetTable", "DeleteTable":
		databaseName, name := str(body["DatabaseName"]), str(body["Name"])
		row, table, _ := s.regionalResource(ctx, "table", databaseName+"/"+name)
		if row == nil {
			jsonError(w, http.StatusBadRequest, "EntityNotFoundException", "table not found")
			return
		}
		if op == "DeleteTable" {
			_ = s.deleteRegionalResource(ctx, row)
			writeJSON(w, http.StatusOK, map[string]any{})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"Table": table})
	case "GetTables":
		databaseName := str(body["DatabaseName"])
		tables := []any{}
		for _, row := range mustRegionalRows(s, ctx, "table") {
			table := extendedAttributes(row)
			if str(table["DatabaseName"]) == databaseName {
				tables = append(tables, table)
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"TableList": tables})
	default:
		jsonError(w, http.StatusBadRequest, "InvalidInputException", "unsupported Glue operation: "+op)
	}
}

func mustRegionalRows(s *extendedAWSService, ctx context.Context, kind string) []db.Resource {
	rows, _ := s.regionalRows(ctx, kind)
	return rows
}

// Athena --------------------------------------------------------------------

func (s *extendedAWSService) serveAthena(w http.ResponseWriter, r *http.Request) {
	body, ok := s.jsonRequest(w, r)
	if !ok {
		return
	}
	ctx, op := r.Context(), targetOp(r)
	switch op {
	case "CreateWorkGroup":
		name := str(body["Name"])
		if name == "" {
			jsonError(w, http.StatusBadRequest, "InvalidRequestException", "Name is required")
			return
		}
		workgroup := map[string]any{"Name": name, "State": "ENABLED", "Description": str(body["Description"]), "Configuration": valueOr(body["Configuration"], map[string]any{}), "CreationTime": s.nowTS(ctx)}
		if err := s.putRegionalResource(ctx, "workgroup", name, workgroup); err != nil {
			jsonError(w, http.StatusInternalServerError, "InternalServerException", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{})
	case "ListWorkGroups":
		groups := []any{}
		for _, row := range mustRegionalRows(s, ctx, "workgroup") {
			attrs := extendedAttributes(row)
			groups = append(groups, map[string]any{"Name": row.Name, "State": attrs["State"], "Description": attrs["Description"], "CreationTime": attrs["CreationTime"]})
		}
		writeJSON(w, http.StatusOK, map[string]any{"WorkGroups": groups})
	case "GetWorkGroup", "DeleteWorkGroup":
		name := str(body["WorkGroup"])
		row, group, _ := s.regionalResource(ctx, "workgroup", name)
		if row == nil {
			jsonError(w, http.StatusBadRequest, "InvalidRequestException", "workgroup not found")
			return
		}
		if op == "DeleteWorkGroup" {
			_ = s.deleteRegionalResource(ctx, row)
			writeJSON(w, http.StatusOK, map[string]any{})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"WorkGroup": group})
	case "StartQueryExecution":
		id := uuid4()
		query := map[string]any{"QueryExecutionId": id, "Query": str(body["QueryString"]), "WorkGroup": stringOr(body["WorkGroup"], "primary"), "Status": map[string]any{"State": "SUCCEEDED", "SubmissionDateTime": s.nowTS(ctx), "CompletionDateTime": s.nowTS(ctx)}, "ResultConfiguration": valueOr(body["ResultConfiguration"], map[string]any{})}
		if err := s.putRegionalResource(ctx, "query-execution", id, query); err != nil {
			jsonError(w, http.StatusInternalServerError, "InternalServerException", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"QueryExecutionId": id})
	case "GetQueryExecution":
		_, query, _ := s.regionalResource(ctx, "query-execution", str(body["QueryExecutionId"]))
		if query == nil {
			jsonError(w, http.StatusBadRequest, "InvalidRequestException", "query execution not found")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"QueryExecution": query})
	case "GetQueryResults":
		writeJSON(w, http.StatusOK, map[string]any{"ResultSet": map[string]any{"Rows": []any{}, "ResultSetMetadata": map[string]any{"ColumnInfo": []any{}}}, "UpdateCount": 0})
	default:
		jsonError(w, http.StatusBadRequest, "InvalidRequestException", "unsupported Athena operation: "+op)
	}
}

// EBS direct APIs -----------------------------------------------------------

func (s *extendedAWSService) serveEBS(w http.ResponseWriter, r *http.Request) {
	body, ok := s.jsonRequest(w, r)
	if !ok {
		return
	}
	ctx, op := r.Context(), targetOp(r)
	switch op {
	case "StartSnapshot":
		id := "snap-" + randHex(8)
		snapshot := map[string]any{"SnapshotId": id, "Status": "pending", "VolumeSize": intOf(body["VolumeSize"]), "BlockSize": 524288, "StartTime": s.nowTS(ctx), "Progress": 0, "Tags": valueOr(body["Tags"], []any{})}
		if err := s.putRegionalResource(ctx, "snapshot", id, snapshot); err != nil {
			jsonError(w, http.StatusInternalServerError, "InternalServerException", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, snapshot)
	case "CompleteSnapshot":
		id := str(body["SnapshotId"])
		row, snapshot, _ := s.regionalResource(ctx, "snapshot", id)
		if row == nil {
			jsonError(w, http.StatusNotFound, "ResourceNotFoundException", "snapshot not found")
			return
		}
		snapshot["Status"], snapshot["Progress"] = "completed", 100
		_ = s.putRegionalResource(ctx, "snapshot", id, snapshot)
		writeJSON(w, http.StatusOK, map[string]any{"Status": "completed"})
	case "PutSnapshotBlock":
		writeJSON(w, http.StatusOK, map[string]any{"Checksum": str(body["Checksum"]), "ChecksumAlgorithm": stringOr(body["ChecksumAlgorithm"], "SHA256")})
	case "ListSnapshotBlocks", "ListChangedBlocks":
		writeJSON(w, http.StatusOK, map[string]any{"Blocks": []any{}, "BlockSize": 524288, "ExpiryTime": s.store().Now(ctx).Add(24 * time.Hour).Format(time.RFC3339)})
	case "GetSnapshotBlock":
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("X-Amz-Data-Length", "0")
		w.WriteHeader(http.StatusOK)
	case "DeleteSnapshot": // Nimbus extension used by conformance/dashboard cleanup.
		row, _, _ := s.regionalResource(ctx, "snapshot", str(body["SnapshotId"]))
		if row != nil {
			_ = s.deleteRegionalResource(ctx, row)
		}
		writeJSON(w, http.StatusOK, map[string]any{})
	default:
		jsonError(w, http.StatusBadRequest, "ValidationException", "unsupported EBS operation: "+op)
	}
}
