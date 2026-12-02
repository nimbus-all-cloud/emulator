package aws

import (
	"context"
	"encoding/base64"
	"net"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
)

func kmsStruct(t *testing.T, value map[string]any) *structpb.Struct {
	t.Helper()
	message, err := structpb.NewStruct(value)
	if err != nil {
		t.Fatal(err)
	}
	return message
}

func TestKMSGRPCCreateAliasEncryptDecryptAndList(t *testing.T) {
	store, err := db.Open(db.Config{SQLitePath: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	service := newKMS(gateway.Deps{Store: store, Config: gateway.Config{DefaultRegion: "us-east-1"}}).(*kmsService)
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

	invoke := func(method string, input map[string]any) map[string]any {
		t.Helper()
		output := new(structpb.Struct)
		if err := connection.Invoke(context.Background(), "/"+kmsGRPCServiceName+"/"+method, kmsStruct(t, input), output); err != nil {
			t.Fatalf("%s: %v", method, err)
		}
		return output.AsMap()
	}
	created := invoke("CreateKey", map[string]any{"Description": "gRPC test key"})
	metadata := created["KeyMetadata"].(map[string]any)
	keyID := str(metadata["KeyId"])
	if keyID == "" {
		t.Fatalf("CreateKey response = %+v", created)
	}
	invoke("CreateAlias", map[string]any{"AliasName": "alias/grpc", "TargetKeyId": keyID})
	plaintText := base64.StdEncoding.EncodeToString([]byte("grpc-secret"))
	encrypted := invoke("Encrypt", map[string]any{"KeyId": "alias/grpc", "Plaintext": plaintText})
	ciphertext := str(encrypted["CiphertextBlob"])
	if ciphertext == "" || ciphertext == plaintText {
		t.Fatalf("Encrypt response = %+v", encrypted)
	}
	decrypted := invoke("Decrypt", map[string]any{"CiphertextBlob": ciphertext})
	if str(decrypted["Plaintext"]) != plaintText {
		t.Fatalf("Decrypt response = %+v", decrypted)
	}
	if keys := invoke("ListKeys", map[string]any{})["Keys"].([]any); len(keys) != 1 {
		t.Fatalf("ListKeys = %+v", keys)
	}
	if aliases := invoke("ListAliases", map[string]any{})["Aliases"].([]any); len(aliases) != 1 {
		t.Fatalf("ListAliases = %+v", aliases)
	}
}
