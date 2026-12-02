// Package v1 is the stable Nimbus out-of-process service plugin contract.
//
// It deliberately depends only on public Go and gRPC packages: plugin
// authors never need to import a Nimbus internal package. Transport messages
// use protobuf Struct so compatible servers can also be implemented in
// languages other than Go without copying generated Nimbus-specific code.
package v1

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/structpb"
)

const (
	// APIVersion is the compatibility identifier carried by every manifest.
	APIVersion = "nimbus.plugin/v1"

	ManifestMethod = "/nimbus.plugin.v1.Plugin/Manifest"
	HandleMethod   = "/nimbus.plugin.v1.Plugin/Handle"
)

var identifierPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)

// Manifest identifies one remotely implemented gateway service.
type Manifest struct {
	APIVersion   string   `json:"api_version"`
	Name         string   `json:"name"`
	Provider     string   `json:"provider"`
	Service      string   `json:"service"`
	Version      string   `json:"version"`
	Routes       []string `json:"routes,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
}

// Validate rejects ambiguous manifests before Nimbus registers any routes.
func (m Manifest) Validate() error {
	if m.APIVersion != APIVersion {
		return fmt.Errorf("api_version must be %q", APIVersion)
	}
	if !identifierPattern.MatchString(m.Name) {
		return errors.New("name must be a lowercase DNS label")
	}
	if !identifierPattern.MatchString(m.Provider) {
		return errors.New("provider must be a lowercase DNS label")
	}
	if !identifierPattern.MatchString(m.Service) {
		return errors.New("service must be a lowercase DNS label")
	}
	if strings.TrimSpace(m.Version) == "" || len(m.Version) > 64 ||
		strings.ContainsAny(m.Version, "\r\n\t ") {
		return errors.New("version must be a non-empty token")
	}
	seen := map[string]bool{}
	for _, route := range m.Routes {
		if !strings.HasPrefix(route, "/") || strings.ContainsAny(route, "\r\n") {
			return fmt.Errorf("invalid route %q", route)
		}
		if seen[route] {
			return fmt.Errorf("duplicate route %q", route)
		}
		seen[route] = true
	}
	return nil
}

// Request is the provider request delivered to a plugin.
type Request struct {
	Method    string              `json:"method"`
	Path      string              `json:"path"`
	RawQuery  string              `json:"raw_query,omitempty"`
	Headers   map[string][]string `json:"headers,omitempty"`
	Body      []byte              `json:"body,omitempty"`
	Workspace string              `json:"workspace"`
	Region    string              `json:"region"`
	Partition string              `json:"partition"`
}

// Response is the complete response returned by a plugin.
type Response struct {
	Status  int                 `json:"status"`
	Headers map[string][]string `json:"headers,omitempty"`
	Body    []byte              `json:"body,omitempty"`
}

// Normalize validates and canonicalizes a plugin response.
func (r *Response) Normalize() error {
	if r.Status == 0 {
		r.Status = http.StatusOK
	}
	if r.Status < 100 || r.Status > 599 {
		return fmt.Errorf("status must be between 100 and 599")
	}
	for name, values := range r.Headers {
		if strings.TrimSpace(name) == "" || strings.ContainsAny(name, "\r\n") {
			return errors.New("response contains an invalid header name")
		}
		for _, value := range values {
			if strings.ContainsAny(value, "\r\n") {
				return fmt.Errorf("response header %q contains a newline", name)
			}
		}
	}
	return nil
}

// Event is the stable lifecycle/mutation envelope delivered by Nimbus.
type Event struct {
	ID        string          `json:"id"`
	Type      string          `json:"type"`
	Workspace string          `json:"workspace"`
	Provider  string          `json:"provider,omitempty"`
	Service   string          `json:"service,omitempty"`
	Method    string          `json:"method,omitempty"`
	Path      string          `json:"path,omitempty"`
	Status    int             `json:"status,omitempty"`
	At        time.Time       `json:"at"`
	Data      json.RawMessage `json:"data,omitempty"`
}

// Handler is implemented by Go plugins and adapted to the language-neutral
// gRPC service with RegisterPluginServer.
type Handler interface {
	Manifest(context.Context) (Manifest, error)
	Handle(context.Context, Request) (Response, error)
}

// Client is the typed client side of the plugin contract.
type Client interface {
	Manifest(context.Context, ...grpc.CallOption) (Manifest, error)
	Handle(context.Context, Request, ...grpc.CallOption) (Response, error)
}

type client struct {
	cc grpc.ClientConnInterface
}

// NewPluginClient builds a typed client over an existing gRPC connection.
func NewPluginClient(cc grpc.ClientConnInterface) Client {
	return &client{cc: cc}
}

func (c *client) Manifest(ctx context.Context, opts ...grpc.CallOption) (Manifest, error) {
	output := new(structpb.Struct)
	if err := c.cc.Invoke(ctx, ManifestMethod, &emptypb.Empty{}, output, opts...); err != nil {
		return Manifest{}, err
	}
	var manifest Manifest
	if err := fromStruct(output, &manifest); err != nil {
		return Manifest{}, fmt.Errorf("decode plugin manifest: %w", err)
	}
	if err := manifest.Validate(); err != nil {
		return Manifest{}, err
	}
	sort.Strings(manifest.Capabilities)
	return manifest, nil
}

func (c *client) Handle(ctx context.Context, request Request, opts ...grpc.CallOption) (Response, error) {
	input, err := toStruct(request)
	if err != nil {
		return Response{}, fmt.Errorf("encode plugin request: %w", err)
	}
	output := new(structpb.Struct)
	if err := c.cc.Invoke(ctx, HandleMethod, input, output, opts...); err != nil {
		return Response{}, err
	}
	var response Response
	if err := fromStruct(output, &response); err != nil {
		return Response{}, fmt.Errorf("decode plugin response: %w", err)
	}
	if err := response.Normalize(); err != nil {
		return Response{}, err
	}
	return response, nil
}

type grpcAdapter struct {
	handler Handler
}

type wireServer interface {
	isNimbusPluginServer()
}

func (*grpcAdapter) isNimbusPluginServer() {}

// RegisterPluginServer exposes a Handler on a gRPC registrar.
func RegisterPluginServer(registrar grpc.ServiceRegistrar, handler Handler) {
	registrar.RegisterService(&pluginServiceDesc, &grpcAdapter{handler: handler})
}

func manifestHandler(srv any, ctx context.Context, decode func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) {
	input := new(emptypb.Empty)
	if err := decode(input); err != nil {
		return nil, err
	}
	invoke := func(ctx context.Context, _ any) (any, error) {
		manifest, err := srv.(*grpcAdapter).handler.Manifest(ctx)
		if err != nil {
			return nil, err
		}
		if err := manifest.Validate(); err != nil {
			return nil, err
		}
		return toStruct(manifest)
	}
	if interceptor == nil {
		return invoke(ctx, input)
	}
	return interceptor(ctx, input, &grpc.UnaryServerInfo{Server: srv, FullMethod: ManifestMethod}, invoke)
}

func handleHandler(srv any, ctx context.Context, decode func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) {
	input := new(structpb.Struct)
	if err := decode(input); err != nil {
		return nil, err
	}
	invoke := func(ctx context.Context, value any) (any, error) {
		var request Request
		if err := fromStruct(value.(*structpb.Struct), &request); err != nil {
			return nil, fmt.Errorf("decode request: %w", err)
		}
		response, err := srv.(*grpcAdapter).handler.Handle(ctx, request)
		if err != nil {
			return nil, err
		}
		if err := response.Normalize(); err != nil {
			return nil, err
		}
		return toStruct(response)
	}
	if interceptor == nil {
		return invoke(ctx, input)
	}
	return interceptor(ctx, input, &grpc.UnaryServerInfo{Server: srv, FullMethod: HandleMethod}, invoke)
}

var pluginServiceDesc = grpc.ServiceDesc{
	ServiceName: "nimbus.plugin.v1.Plugin",
	HandlerType: (*wireServer)(nil),
	Methods: []grpc.MethodDesc{
		{MethodName: "Manifest", Handler: manifestHandler},
		{MethodName: "Handle", Handler: handleHandler},
	},
}

func toStruct(value any) (*structpb.Struct, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	object := map[string]any{}
	if err := json.Unmarshal(raw, &object); err != nil {
		return nil, err
	}
	return structpb.NewStruct(object)
}

func fromStruct(value *structpb.Struct, output any) error {
	raw, err := json.Marshal(value.AsMap())
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, output)
}
