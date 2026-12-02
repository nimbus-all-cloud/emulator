package gcp

import (
	"context"
	"io"
	"net"
	"testing"

	firestorepb "cloud.google.com/go/firestore/apiv1/firestorepb"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
)

func TestFirestoreGRPCOfficialClientCRUDListAndQuery(t *testing.T) {
	store, err := db.Open(db.Config{SQLitePath: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	service := newFirestoreService(base{deps: gateway.Deps{Store: store}})
	if err := store.ApplyMigrations(service.Migrations()); err != nil {
		t.Fatal(err)
	}

	listener := bufconn.Listen(1 << 20)
	grpcServer := grpc.NewServer()
	service.RegisterGRPC(grpcServer)
	go func() { _ = grpcServer.Serve(listener) }()
	t.Cleanup(grpcServer.Stop)
	connection, err := grpc.NewClient("passthrough:///bufconn",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = connection.Close() })

	client := firestorepb.NewFirestoreClient(connection)
	ctx := context.Background()
	parent := "projects/nimbus-project/databases/(default)/documents"
	created, err := client.CreateDocument(ctx, &firestorepb.CreateDocumentRequest{
		Parent: parent, CollectionId: "widgets", DocumentId: "grpc-widget",
		Document: &firestorepb.Document{Fields: map[string]*firestorepb.Value{
			"name": {ValueType: &firestorepb.Value_StringValue{StringValue: "first"}},
		}},
	})
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	if created.GetName() != parent+"/widgets/grpc-widget" || created.GetFields()["name"].GetStringValue() != "first" {
		t.Fatalf("created document = %v", created)
	}

	got, err := client.GetDocument(ctx, &firestorepb.GetDocumentRequest{Name: created.GetName()})
	if err != nil || got.GetFields()["name"].GetStringValue() != "first" {
		t.Fatalf("GetDocument = %v, %v", got, err)
	}
	listed, err := client.ListDocuments(ctx, &firestorepb.ListDocumentsRequest{Parent: parent, CollectionId: "widgets"})
	if err != nil || len(listed.GetDocuments()) != 1 {
		t.Fatalf("ListDocuments = %v, %v", listed, err)
	}

	got.Fields["name"] = &firestorepb.Value{ValueType: &firestorepb.Value_StringValue{StringValue: "updated"}}
	updated, err := client.UpdateDocument(ctx, &firestorepb.UpdateDocumentRequest{Document: got})
	if err != nil || updated.GetFields()["name"].GetStringValue() != "updated" {
		t.Fatalf("UpdateDocument = %v, %v", updated, err)
	}

	query, err := client.RunQuery(ctx, &firestorepb.RunQueryRequest{
		Parent: parent,
		QueryType: &firestorepb.RunQueryRequest_StructuredQuery{StructuredQuery: &firestorepb.StructuredQuery{
			From: []*firestorepb.StructuredQuery_CollectionSelector{{CollectionId: "widgets"}},
		}},
	})
	if err != nil {
		t.Fatalf("RunQuery: %v", err)
	}
	result, err := query.Recv()
	if err != nil || result.GetDocument().GetName() != created.GetName() {
		t.Fatalf("RunQuery result = %v, %v", result, err)
	}
	if _, err := query.Recv(); err != io.EOF {
		t.Fatalf("RunQuery trailing receive = %v", err)
	}

	collections, err := client.ListCollectionIds(ctx, &firestorepb.ListCollectionIdsRequest{Parent: parent})
	if err != nil || len(collections.GetCollectionIds()) != 1 || collections.GetCollectionIds()[0] != "widgets" {
		t.Fatalf("ListCollectionIds = %v, %v", collections, err)
	}
	if _, err := client.DeleteDocument(ctx, &firestorepb.DeleteDocumentRequest{Name: created.GetName()}); err != nil {
		t.Fatalf("DeleteDocument: %v", err)
	}
}
