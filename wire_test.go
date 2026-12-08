package nexushttp

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	commonpb "go.temporal.io/api/common/v1"
	"go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/converter"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

type describeServer struct {
	workflowservice.UnimplementedWorkflowServiceServer
}

func (describeServer) DescribeNexusOperationExecution(context.Context, *workflowservice.DescribeNexusOperationExecutionRequest) (*workflowservice.DescribeNexusOperationExecutionResponse, error) {
	return &workflowservice.DescribeNexusOperationExecutionResponse{
		Input: &commonpb.Payload{
			Metadata: map[string][]byte{converter.MetadataEncoding: []byte("encoded/test")},
			Data:     []byte(`prefix:"from-server"`),
		},
	}, nil
}

// TestStandaloneWireContract checks the connector's client headers and that
// decoding happens after the caller's gRPC interceptors return.
func TestStandaloneWireContract(t *testing.T) {
	t.Parallel()

	described := make(chan metadata.MD, 1)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	server := grpc.NewServer(grpc.UnaryInterceptor(func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		if info.FullMethod == workflowservice.WorkflowService_DescribeNexusOperationExecution_FullMethodName {
			md, _ := metadata.FromIncomingContext(ctx)
			described <- md
		}
		return next(ctx, req)
	}))
	workflowservice.RegisterWorkflowServiceServer(server, describeServer{})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)

	var wirePayload string
	inspect := func(ctx context.Context, method string, req, reply any, conn *grpc.ClientConn, invoke grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		err := invoke(ctx, method, req, reply, conn, opts...)
		if err == nil && method == workflowservice.WorkflowService_DescribeNexusOperationExecution_FullMethodName {
			wirePayload = string(reply.(*workflowservice.DescribeNexusOperationExecutionResponse).GetInput().GetData())
		}
		return err
	}
	h, err := NewHandler(t.Context(), Options{
		ClientOptions: &client.Options{
			HostPort:          listener.Addr().String(),
			HeadersProvider:   staticHeaders{"x-a": "b"},
			ConnectionOptions: client.ConnectionOptions{DialOptions: []grpc.DialOption{grpc.WithChainUnaryInterceptor(inspect)}},
		},
		PayloadCodecs: []converter.PayloadCodec{&prefixCodec{}},
	})
	require.NoError(t, err)
	t.Cleanup(h.Close)

	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/operations/id", nil))
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Equal(t, `prefix:"from-server"`, wirePayload)
	var response map[string]any
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
	require.Equal(t, "from-server", response["input"])

	select {
	case md := <-described:
		require.Equal(t, []string{clientName}, md.Get(clientNameHeader))
		require.Equal(t, []string{clientVersion}, md.Get(clientVersionHeader))
		require.Equal(t, []string{"b"}, md.Get("x-a"))
	default:
		t.Fatal("Describe did not reach WorkflowService")
	}
}
