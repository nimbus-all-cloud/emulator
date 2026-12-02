package v1

import (
	"context"
	"net"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
)

type testPlugin struct{}

func (testPlugin) Manifest(context.Context) (Manifest, error) {
	return Manifest{
		APIVersion: APIVersion, Name: "example", Provider: "acme",
		Service: "ledger", Version: "1.2.3", Routes: []string{"/ledger"},
		Capabilities: []string{"events", "http"},
	}, nil
}

func (testPlugin) Handle(_ context.Context, request Request) (Response, error) {
	return Response{
		Status:  201,
		Headers: map[string][]string{"Content-Type": {"application/json"}},
		Body:    append([]byte("handled:"), request.Body...),
	}, nil
}

func TestGRPCRoundTrip(t *testing.T) {
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer()
	RegisterPluginServer(server, testPlugin{})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)

	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	client := NewPluginClient(conn)

	manifest, err := client.Manifest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if manifest.Provider != "acme" || manifest.Service != "ledger" || manifest.Version != "1.2.3" {
		t.Fatalf("manifest = %#v", manifest)
	}
	response, err := client.Handle(context.Background(), Request{
		Method: "POST", Path: "/entries", Workspace: "alpha", Region: "local-1",
		Partition: "acme", Body: []byte("payload"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if response.Status != 201 || string(response.Body) != "handled:payload" {
		t.Fatalf("response = %#v", response)
	}
}

func TestManifestAndResponseValidation(t *testing.T) {
	valid := Manifest{APIVersion: APIVersion, Name: "demo", Provider: "aws", Service: "long-tail", Version: "1.0.0"}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*Manifest){
		func(m *Manifest) { m.APIVersion = "v2" },
		func(m *Manifest) { m.Provider = "../aws" },
		func(m *Manifest) { m.Service = "" },
		func(m *Manifest) { m.Routes = []string{"relative"} },
	} {
		candidate := valid
		mutate(&candidate)
		if err := candidate.Validate(); err == nil {
			t.Fatalf("invalid manifest accepted: %#v", candidate)
		}
	}
	response := Response{Headers: map[string][]string{"X-Test": {"bad\nvalue"}}}
	if err := response.Normalize(); err == nil {
		t.Fatal("newline response header accepted")
	}
}
