package handler

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"

	"github.com/stretchr/testify/require"
	nexuspb "go.temporal.io/api/nexus/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/api/workflowservice/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestPayloadShorthandNullRoundTrip(t *testing.T) {
	t.Parallel()

	request := httptest.NewRequest(http.MethodPost, "/operations/id", bytes.NewBufferString(
		`{"endpoint":"e","service":"s","operation":"o","input":null}`))
	query := newRequestQuery(request)
	message := &workflowservice.StartNexusOperationExecutionRequest{}
	require.NoError(t, decodeProtoBody(request.Body, query, message, false), "decode null input")
	materializeNullInput(message)
	payload := message.Input
	require.Equal(t, "binary/null", string(payload.Metadata["encoding"]))

	responseRecorder := httptest.NewRecorder()
	newBareHandler().writeProto(responseRecorder, query, http.StatusOK, &nexuspb.StartOperationResponse{
		Variant: &nexuspb.StartOperationResponse_SyncSuccess{
			SyncSuccess: &nexuspb.StartOperationResponse_Sync{Payload: payload},
		},
	})
	require.Contains(t, responseRecorder.Body.String(), `"encoding":"YmluYXJ5L251bGw="`)
}

func TestNoPayloadShorthandUsesCanonicalProtoJSON(t *testing.T) {
	t.Parallel()

	request := httptest.NewRequest(http.MethodPost, "/operations/id?noPayloadShorthand", bytes.NewBufferString(
		`{"endpoint":"e","service":"s","operation":"o","input":{"metadata":{"encoding":"anNvbi9wbGFpbg=="},"data":"eyJ4IjoxfQ=="}}`))
	query := newRequestQuery(request)
	message := &workflowservice.StartNexusOperationExecutionRequest{}
	require.NoError(t, decodeProtoBody(request.Body, query, message, false), "decode canonical input")
	require.Equal(t, `{"x":1}`, string(message.Input.Data))

	responseRecorder := httptest.NewRecorder()
	newBareHandler().writeProto(responseRecorder, query, http.StatusOK, &workflowservice.PollNexusOperationExecutionResponse{
		Outcome: &workflowservice.PollNexusOperationExecutionResponse_Result{Result: message.Input},
	})
	require.Contains(t, responseRecorder.Body.String(), `"data":"eyJ4IjoxfQ=="`)
}

func TestErrorMappings(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		err        error
		wantStatus int
		// wantMessage is empty for internal errors, which must be hidden.
		wantMessage string
	}{
		{"status", &statusError{statusCode: http.StatusTooManyRequests, Message: "busy"}, http.StatusTooManyRequests, "busy"},
		{"wrapped status", fmt.Errorf("encode request payloads: %w", &statusError{statusCode: http.StatusBadRequest, Message: "bad payload"}), http.StatusBadRequest, "bad payload"},
		{"grpc", status.Error(codes.DeadlineExceeded, "late"), http.StatusGatewayTimeout, "late"},
		{"service", serviceerror.NewNotFound("missing"), http.StatusNotFound, "missing"},
		{"grpc internal", status.Error(codes.Internal, "shard closed"), http.StatusInternalServerError, ""},
		{"unknown", errors.New("broken"), http.StatusInternalServerError, ""},
	}
	errorIDPattern := regexp.MustCompile(`^internal error \(ID: ([0-9a-f-]+)\)$`)
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var logs bytes.Buffer
			h := &handler{logger: slog.New(slog.NewTextHandler(&logs, nil))}
			recorder := httptest.NewRecorder()
			h.writeError(recorder, test.err)
			requireStatus(t, test.wantStatus, recorder)
			// Every error, classified or not, is a lone message field.
			message := requireLoneMessage(t, recorder.Body.Bytes())

			if test.wantMessage != "" {
				require.Equal(t, test.wantMessage, message)
				require.Zero(t, logs.Len(), "a classified error must not be logged")
				return
			}
			// The error itself only reaches the log. The caller gets the ID it
			// was logged under and nothing else.
			require.NotContains(t, recorder.Body.String(), test.err.Error(), "body leaked the error")
			require.Contains(t, logs.String(), test.err.Error())
			match := errorIDPattern.FindStringSubmatch(message)
			require.NotNil(t, match, "message = %q, want an error ID", message)
			require.Contains(t, logs.String(), "errorID="+match[1])
		})
	}
}

// TestConvertGRPCErrorMappings pins the HTTP status the connector returns for
// every gRPC code Temporal can produce. The mapping comes from grpc-gateway, so
// this is the connector's contract restated rather than a rule of its own.
func TestConvertGRPCErrorMappings(t *testing.T) {
	t.Parallel()
	tests := map[codes.Code]int{
		codes.Canceled:           499, // client closed request
		codes.Unknown:            http.StatusInternalServerError,
		codes.InvalidArgument:    http.StatusBadRequest,
		codes.DeadlineExceeded:   http.StatusGatewayTimeout,
		codes.NotFound:           http.StatusNotFound,
		codes.AlreadyExists:      http.StatusConflict,
		codes.PermissionDenied:   http.StatusForbidden,
		codes.ResourceExhausted:  http.StatusTooManyRequests,
		codes.FailedPrecondition: http.StatusBadRequest,
		codes.Aborted:            http.StatusConflict,
		codes.OutOfRange:         http.StatusBadRequest,
		codes.Unimplemented:      http.StatusNotImplemented,
		codes.Internal:           http.StatusInternalServerError,
		codes.Unavailable:        http.StatusServiceUnavailable,
		codes.DataLoss:           http.StatusInternalServerError,
		codes.Unauthenticated:    http.StatusUnauthorized,
	}
	for code, want := range tests {
		t.Run(code.String(), func(t *testing.T) {
			t.Parallel()
			converted := convertGRPCError(status.Error(code, "message"))
			statusErr, ok := converted.(*statusError)
			require.True(t, ok, "convertGRPCError(%q) = %#v, want a status error", code, converted)
			require.Equal(t, want, statusErr.statusCode)
			// The gRPC "rpc error: code = ... desc = " prefix is dropped, so a raw
			// status error reads the same as the equivalent serviceerror.
			require.Equal(t, "message", statusErr.Message)
		})
	}
}

// TestUnmappedGRPCCodeIsInternal pins that an unrecognized code resolves to 500
// and is therefore hidden rather than reported with its message.
func TestUnmappedGRPCCodeIsInternal(t *testing.T) {
	t.Parallel()
	err := status.Error(codes.Code(42), "unmapped")
	converted, ok := convertGRPCError(err).(*statusError)
	require.True(t, ok, "convertGRPCError = %#v, want a status error", converted)
	require.Equal(t, http.StatusInternalServerError, converted.statusCode)

	recorder := httptest.NewRecorder()
	newBareHandler().writeError(recorder, err)
	requireStatus(t, http.StatusInternalServerError, recorder)
	require.NotContains(t, recorder.Body.String(), "unmapped", "body leaked the error")
}

// newBareHandler builds a handler without routing, for tests that exercise a
// single helper rather than the HTTP API.
func newBareHandler() *handler {
	return &handler{logger: slog.New(slog.DiscardHandler)}
}

// requireStatus asserts the response status, reporting the body on failure.
func requireStatus(t *testing.T, want int, response *httptest.ResponseRecorder) {
	t.Helper()
	require.Equal(t, want, response.Code, "body = %s", response.Body.String())
}

// requireLoneMessage asserts the body is a JSON object holding nothing but a
// message field, and returns that message.
func requireLoneMessage(t *testing.T, body []byte) string {
	t.Helper()
	var decoded map[string]any
	require.NoError(t, json.Unmarshal(body, &decoded))
	require.Len(t, decoded, 1, "body = %s, want a lone message field", body)
	message, ok := decoded["message"].(string)
	require.True(t, ok, "body = %s, want a string message field", body)
	return message
}
