package gcp

import (
	"context"
	"encoding/json"
	"sort"
	"strconv"
	"strings"

	firestorepb "cloud.google.com/go/firestore/apiv1/firestorepb"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// RegisterGRPC exposes the official google.firestore.v1.Firestore service on
// Nimbus's shared h2c endpoint. The supported 1.0 subset is document CRUD,
// list, batch-get, collection-id listing, and structured RunQuery; all calls
// use the same durable rows and workspace boundary as the REST API.
func (s *firestoreService) RegisterGRPC(server *grpc.Server) {
	firestorepb.RegisterFirestoreServer(server, &firestoreGRPC{svc: s})
}

type firestoreGRPC struct {
	firestorepb.UnimplementedFirestoreServer
	svc *firestoreService
}

func splitFirestoreDocumentName(name string) (project, database, relative string, ok bool) {
	parts := strings.Split(strings.Trim(name, "/"), "/")
	if len(parts) < 5 || parts[0] != "projects" || parts[2] != "databases" || parts[4] != "documents" {
		return "", "", "", false
	}
	project, database = normalizeProject(parts[1]), parts[3]
	if len(parts) > 5 {
		relative = strings.Join(parts[5:], "/")
	}
	return project, database, relative, true
}

func firestoreDocumentMessage(document fsDoc) (*firestorepb.Document, error) {
	raw, err := json.Marshal(document.json())
	if err != nil {
		return nil, err
	}
	message := new(firestorepb.Document)
	if err := protojson.Unmarshal(raw, message); err != nil {
		return nil, err
	}
	return message, nil
}

func firestoreDocumentFields(document *firestorepb.Document) (map[string]any, error) {
	raw, err := protojson.Marshal(document)
	if err != nil {
		return nil, err
	}
	object := map[string]any{}
	if err := json.Unmarshal(raw, &object); err != nil {
		return nil, err
	}
	fields, _ := object["fields"].(map[string]any)
	if fields == nil {
		fields = map[string]any{}
	}
	return fields, nil
}

func firestoreStatus(err error, action string) error {
	if err == nil {
		return nil
	}
	return status.Errorf(codes.Internal, "%s: %v", action, err)
}

func (server *firestoreGRPC) GetDocument(ctx context.Context, request *firestorepb.GetDocumentRequest) (*firestorepb.Document, error) {
	if _, _, relative, ok := splitFirestoreDocumentName(request.GetName()); !ok || relative == "" {
		return nil, status.Error(codes.InvalidArgument, "a complete document name is required")
	}
	document, err := server.svc.getDoc(ctx, strings.Trim(request.GetName(), "/"))
	if err != nil {
		return nil, firestoreStatus(err, "get document")
	}
	if document == nil {
		return nil, status.Errorf(codes.NotFound, "document %s not found", request.GetName())
	}
	message, err := firestoreDocumentMessage(*document)
	return message, firestoreStatus(err, "encode document")
}

func (server *firestoreGRPC) CreateDocument(ctx context.Context, request *firestorepb.CreateDocumentRequest) (*firestorepb.Document, error) {
	project, database, parent, ok := splitFirestoreDocumentName(request.GetParent())
	if !ok || request.GetCollectionId() == "" || request.GetDocument() == nil {
		return nil, status.Error(codes.InvalidArgument, "parent, collection_id, and document are required")
	}
	documentID := strings.TrimSpace(request.GetDocumentId())
	if documentID == "" {
		documentID = fsDocID()
	}
	if strings.Contains(documentID, "/") {
		return nil, status.Error(codes.InvalidArgument, "document_id cannot contain a slash")
	}
	relative := docName(parent, request.GetCollectionId()+"/"+documentID)
	name := docName(docBase(project, database), relative)
	if existing, err := server.svc.getDoc(ctx, name); err != nil {
		return nil, firestoreStatus(err, "check document")
	} else if existing != nil {
		return nil, status.Errorf(codes.AlreadyExists, "document %s already exists", name)
	}
	fields, err := firestoreDocumentFields(request.GetDocument())
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "invalid document fields: %v", err)
	}
	now := server.svc.now(ctx)
	document := fsDoc{Name: name, Fields: fields, CreateAt: now, UpdateAt: now, Parent: parent, CollectID: request.GetCollectionId(), DocID: documentID}
	if err := server.svc.putDoc(ctx, project, database, &document); err != nil {
		return nil, firestoreStatus(err, "create document")
	}
	message, err := firestoreDocumentMessage(document)
	return message, firestoreStatus(err, "encode document")
}

func (server *firestoreGRPC) UpdateDocument(ctx context.Context, request *firestorepb.UpdateDocumentRequest) (*firestorepb.Document, error) {
	input := request.GetDocument()
	if input == nil {
		return nil, status.Error(codes.InvalidArgument, "document is required")
	}
	project, database, relative, ok := splitFirestoreDocumentName(input.GetName())
	parent, collection, documentID := splitDocPath(relative)
	if !ok || collection == "" || documentID == "" {
		return nil, status.Error(codes.InvalidArgument, "document.name must be complete")
	}
	incoming, err := firestoreDocumentFields(input)
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "invalid document fields: %v", err)
	}
	existing, err := server.svc.getDoc(ctx, input.GetName())
	if err != nil {
		return nil, firestoreStatus(err, "get document")
	}
	fields := incoming
	createdAt := server.svc.now(ctx)
	if existing != nil {
		createdAt = existing.CreateAt
	}
	if mask := request.GetUpdateMask(); mask != nil && len(mask.GetFieldPaths()) > 0 {
		fields = map[string]any{}
		if existing != nil {
			for key, value := range existing.Fields {
				fields[key] = value
			}
		}
		for _, path := range mask.GetFieldPaths() {
			if value, exists := incoming[path]; exists {
				fields[path] = value
			} else {
				delete(fields, path)
			}
		}
	}
	document := fsDoc{Name: input.GetName(), Fields: fields, CreateAt: createdAt, UpdateAt: server.svc.now(ctx), Parent: parent, CollectID: collection, DocID: documentID}
	if err := server.svc.putDoc(ctx, project, database, &document); err != nil {
		return nil, firestoreStatus(err, "update document")
	}
	message, err := firestoreDocumentMessage(document)
	return message, firestoreStatus(err, "encode document")
}

func (server *firestoreGRPC) DeleteDocument(ctx context.Context, request *firestorepb.DeleteDocumentRequest) (*emptypb.Empty, error) {
	project, database, relative, ok := splitFirestoreDocumentName(request.GetName())
	if !ok || relative == "" {
		return nil, status.Error(codes.InvalidArgument, "a complete document name is required")
	}
	document, err := server.svc.getDoc(ctx, request.GetName())
	if err != nil {
		return nil, firestoreStatus(err, "get document")
	}
	if document == nil {
		return nil, status.Errorf(codes.NotFound, "document %s not found", request.GetName())
	}
	if err := server.svc.deletePrimary(ctx, "gcp_firestore_documents", request.GetName()); err != nil {
		return nil, firestoreStatus(err, "delete document")
	}
	server.svc.deregisterCollectionIfEmpty(ctx, project, database, document.Parent, document.CollectID)
	return &emptypb.Empty{}, nil
}

func (server *firestoreGRPC) ListDocuments(ctx context.Context, request *firestorepb.ListDocumentsRequest) (*firestorepb.ListDocumentsResponse, error) {
	project, database, parent, ok := splitFirestoreDocumentName(request.GetParent())
	if !ok || request.GetCollectionId() == "" {
		return nil, status.Error(codes.InvalidArgument, "parent and collection_id are required")
	}
	documents, err := server.svc.scanDocs(ctx, `project = ? AND database = ? AND parent = ? AND collection = ?`, project, database, parent, request.GetCollectionId())
	if err != nil {
		return nil, firestoreStatus(err, "list documents")
	}
	offset, _ := strconv.Atoi(request.GetPageToken())
	if offset < 0 || offset > len(documents) {
		offset = 0
	}
	limit := int(request.GetPageSize())
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	end := offset + limit
	if end > len(documents) {
		end = len(documents)
	}
	response := &firestorepb.ListDocumentsResponse{}
	for _, document := range documents[offset:end] {
		message, err := firestoreDocumentMessage(document)
		if err != nil {
			return nil, firestoreStatus(err, "encode document")
		}
		response.Documents = append(response.Documents, message)
	}
	if end < len(documents) {
		response.NextPageToken = strconv.Itoa(end)
	}
	return response, nil
}

func (server *firestoreGRPC) BatchGetDocuments(request *firestorepb.BatchGetDocumentsRequest, stream firestorepb.Firestore_BatchGetDocumentsServer) error {
	for _, name := range request.GetDocuments() {
		document, err := server.svc.getDoc(stream.Context(), name)
		if err != nil {
			return firestoreStatus(err, "batch get document")
		}
		response := &firestorepb.BatchGetDocumentsResponse{ReadTime: timestamppb.New(server.svc.store().Now(stream.Context()))}
		if document == nil {
			response.Result = &firestorepb.BatchGetDocumentsResponse_Missing{Missing: name}
		} else {
			message, err := firestoreDocumentMessage(*document)
			if err != nil {
				return firestoreStatus(err, "encode document")
			}
			response.Result = &firestorepb.BatchGetDocumentsResponse_Found{Found: message}
		}
		if err := stream.Send(response); err != nil {
			return err
		}
	}
	return nil
}

func (server *firestoreGRPC) RunQuery(request *firestorepb.RunQueryRequest, stream firestorepb.Firestore_RunQueryServer) error {
	project, database, parent, ok := splitFirestoreDocumentName(request.GetParent())
	query := request.GetStructuredQuery()
	if !ok || query == nil || len(query.GetFrom()) == 0 || query.GetFrom()[0].GetCollectionId() == "" {
		return status.Error(codes.InvalidArgument, "parent and structured_query.from are required")
	}
	collection := query.GetFrom()[0].GetCollectionId()
	documents, err := server.svc.scanDocs(stream.Context(), `project = ? AND database = ? AND parent = ? AND collection = ?`, project, database, parent, collection)
	if err != nil {
		return firestoreStatus(err, "run query")
	}
	raw, err := protojson.Marshal(query)
	if err != nil {
		return status.Errorf(codes.InvalidArgument, "invalid structured query: %v", err)
	}
	decoded := map[string]any{}
	_ = json.Unmarshal(raw, &decoded)
	if where, ok := decoded["where"].(map[string]any); ok {
		filters := flattenFilters(where)
		filtered := make([]fsDoc, 0, len(documents))
		for _, document := range documents {
			if matchAll(document.Fields, filters) {
				filtered = append(filtered, document)
			}
		}
		documents = filtered
	}
	if orders, ok := decoded["orderBy"].([]any); ok && len(orders) > 0 {
		sort.SliceStable(documents, func(i, j int) bool {
			for _, value := range orders {
				order := objOf(value)
				field := str(obj(order, "field"), "fieldPath")
				comparison := compareFSValues(documents[i].Fields[field], documents[j].Fields[field])
				if comparison != 0 {
					if strings.HasPrefix(str(order, "direction"), "DESC") {
						return comparison > 0
					}
					return comparison < 0
				}
			}
			return false
		})
	}
	if limit, ok := decoded["limit"].(float64); ok && int(limit) >= 0 && int(limit) < len(documents) {
		documents = documents[:int(limit)]
	}
	readTime := timestamppb.New(server.svc.store().Now(stream.Context()))
	for _, document := range documents {
		message, err := firestoreDocumentMessage(document)
		if err != nil {
			return firestoreStatus(err, "encode document")
		}
		if err := stream.Send(&firestorepb.RunQueryResponse{Document: message, ReadTime: readTime}); err != nil {
			return err
		}
	}
	return nil
}

func (server *firestoreGRPC) ListCollectionIds(ctx context.Context, request *firestorepb.ListCollectionIdsRequest) (*firestorepb.ListCollectionIdsResponse, error) {
	project, database, parent, ok := splitFirestoreDocumentName(request.GetParent())
	if !ok {
		return nil, status.Error(codes.InvalidArgument, "parent is required")
	}
	documents, err := server.svc.scanDocs(ctx, `project = ? AND database = ? AND parent = ?`, project, database, parent)
	if err != nil {
		return nil, firestoreStatus(err, "list collection ids")
	}
	seen := map[string]bool{}
	for _, document := range documents {
		seen[document.CollectID] = true
	}
	ids := make([]string, 0, len(seen))
	for collection := range seen {
		ids = append(ids, collection)
	}
	sort.Strings(ids)
	return &firestorepb.ListCollectionIdsResponse{CollectionIds: ids}, nil
}
