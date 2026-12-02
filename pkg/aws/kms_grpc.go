package aws

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"
)

const kmsGRPCServiceName = "nimbus.aws.kms.v1.KMS"

// RegisterGRPC adds Nimbus's language-neutral KMS compatibility service to
// the shared gRPC endpoint. Requests and responses use protobuf Struct with
// the same AWS field names as the TrentService JSON API.
func (s *kmsService) RegisterGRPC(server *grpc.Server) {
	server.RegisterService(&kmsGRPCServiceDesc, &kmsGRPCAdapter{service: s})
}

type kmsGRPCAdapter struct {
	service *kmsService
}

type kmsGRPCWireServer interface {
	isNimbusKMSGRPCServer()
}

func (*kmsGRPCAdapter) isNimbusKMSGRPCServer() {}

func (adapter *kmsGRPCAdapter) invoke(ctx context.Context, operation string, input *structpb.Struct) (*structpb.Struct, error) {
	body, err := json.Marshal(input.AsMap())
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "encode request: %v", err)
	}
	request := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body)).WithContext(ctx)
	request.Header.Set("Content-Type", "application/x-amz-json-1.1")
	request.Header.Set("X-Amz-Target", "TrentService."+operation)
	recorder := httptest.NewRecorder()
	adapter.service.serve(recorder, request)
	response := recorder.Result()
	defer response.Body.Close()
	object := map[string]any{}
	if recorder.Body.Len() > 0 {
		if err := json.Unmarshal(recorder.Body.Bytes(), &object); err != nil {
			return nil, status.Errorf(codes.Internal, "decode KMS response: %v", err)
		}
	}
	if response.StatusCode >= http.StatusBadRequest {
		message := str(object["message"])
		if message == "" {
			message = http.StatusText(response.StatusCode)
		}
		return nil, status.Error(kmsGRPCCode(response.StatusCode, response.Header.Get("X-Amzn-Errortype")), message)
	}
	output, err := structpb.NewStruct(object)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "encode KMS response: %v", err)
	}
	return output, nil
}

func kmsGRPCCode(httpStatus int, errorType string) codes.Code {
	switch {
	case httpStatus == http.StatusNotFound || strings.Contains(errorType, "NotFound"):
		return codes.NotFound
	case httpStatus == http.StatusConflict:
		return codes.AlreadyExists
	case httpStatus == http.StatusTooManyRequests:
		return codes.ResourceExhausted
	case httpStatus == http.StatusForbidden:
		return codes.PermissionDenied
	case httpStatus >= http.StatusInternalServerError:
		return codes.Internal
	default:
		return codes.InvalidArgument
	}
}

func kmsGRPCMethod(name, operation string) grpc.MethodDesc {
	fullMethod := "/" + kmsGRPCServiceName + "/" + name
	return grpc.MethodDesc{MethodName: name, Handler: func(server any, ctx context.Context, decode func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) {
		input := new(structpb.Struct)
		if err := decode(input); err != nil {
			return nil, err
		}
		invoke := func(ctx context.Context, request any) (any, error) {
			return server.(*kmsGRPCAdapter).invoke(ctx, operation, request.(*structpb.Struct))
		}
		if interceptor == nil {
			return invoke(ctx, input)
		}
		return interceptor(ctx, input, &grpc.UnaryServerInfo{Server: server, FullMethod: fullMethod}, invoke)
	}}
}

var kmsGRPCServiceDesc = grpc.ServiceDesc{
	ServiceName: kmsGRPCServiceName,
	HandlerType: (*kmsGRPCWireServer)(nil),
	Methods: []grpc.MethodDesc{
		kmsGRPCMethod("CreateKey", "CreateKey"),
		kmsGRPCMethod("DescribeKey", "DescribeKey"),
		kmsGRPCMethod("ListKeys", "ListKeys"),
		kmsGRPCMethod("Encrypt", "Encrypt"),
		kmsGRPCMethod("Decrypt", "Decrypt"),
		kmsGRPCMethod("ReEncrypt", "ReEncrypt"),
		kmsGRPCMethod("GenerateDataKey", "GenerateDataKey"),
		kmsGRPCMethod("CreateAlias", "CreateAlias"),
		kmsGRPCMethod("ListAliases", "ListAliases"),
		kmsGRPCMethod("DeleteAlias", "DeleteAlias"),
	},
}
