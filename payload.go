package nexushttp

import (
	"context"
	"fmt"

	commonpb "go.temporal.io/api/common/v1"
	failurepb "go.temporal.io/api/failure/v1"
	"go.temporal.io/api/proxy"
	sdkpb "go.temporal.io/api/sdk/v1"
	"go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/converter"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
)

// codecClient applies the standalone connector's codecs outside the SDK
// connection, preserving the original interceptor ordering.
type codecClient struct {
	workflowservice.WorkflowServiceClient
	codecs []converter.PayloadCodec
}

func (h codecClient) StartNexusOperationExecution(
	ctx context.Context, req *workflowservice.StartNexusOperationExecutionRequest, opts ...grpc.CallOption,
) (*workflowservice.StartNexusOperationExecutionResponse, error) {
	serializationContext := nexusSerializationContext(req.GetEndpoint(), req.GetService(), req.GetOperation())
	if err := h.encodeOutbound(ctx, req, serializationContext); err != nil {
		return nil, fmt.Errorf("encode request payloads: %w", err)
	}
	return h.WorkflowServiceClient.StartNexusOperationExecution(ctx, req, opts...)
}

func (h codecClient) DescribeNexusOperationExecution(
	ctx context.Context, req *workflowservice.DescribeNexusOperationExecutionRequest, opts ...grpc.CallOption,
) (*workflowservice.DescribeNexusOperationExecutionResponse, error) {
	response, err := h.WorkflowServiceClient.DescribeNexusOperationExecution(ctx, req, opts...)
	return decodeResponse(ctx, h, response, err, "describe")
}

func (h codecClient) PollNexusOperationExecution(
	ctx context.Context, req *workflowservice.PollNexusOperationExecutionRequest, opts ...grpc.CallOption,
) (*workflowservice.PollNexusOperationExecutionResponse, error) {
	response, err := h.WorkflowServiceClient.PollNexusOperationExecution(ctx, req, opts...)
	return decodeResponse(ctx, h, response, err, "poll")
}

func (h codecClient) ListNexusOperationExecutions(
	ctx context.Context, req *workflowservice.ListNexusOperationExecutionsRequest, opts ...grpc.CallOption,
) (*workflowservice.ListNexusOperationExecutionsResponse, error) {
	response, err := h.WorkflowServiceClient.ListNexusOperationExecutions(ctx, req, opts...)
	return decodeResponse(ctx, h, response, err, "list")
}

func (h codecClient) CountNexusOperationExecutions(
	ctx context.Context, req *workflowservice.CountNexusOperationExecutionsRequest, opts ...grpc.CallOption,
) (*workflowservice.CountNexusOperationExecutionsResponse, error) {
	response, err := h.WorkflowServiceClient.CountNexusOperationExecutions(ctx, req, opts...)
	return decodeResponse(ctx, h, response, err, "count")
}

func (h codecClient) RequestCancelNexusOperationExecution(
	ctx context.Context, req *workflowservice.RequestCancelNexusOperationExecutionRequest, opts ...grpc.CallOption,
) (*workflowservice.RequestCancelNexusOperationExecutionResponse, error) {
	if err := h.encodeOutbound(ctx, req, nil); err != nil {
		return nil, fmt.Errorf("encode request payloads: %w", err)
	}
	response, err := h.WorkflowServiceClient.RequestCancelNexusOperationExecution(ctx, req, opts...)
	return decodeResponse(ctx, h, response, err, "cancel")
}

func (h codecClient) TerminateNexusOperationExecution(
	ctx context.Context, req *workflowservice.TerminateNexusOperationExecutionRequest, opts ...grpc.CallOption,
) (*workflowservice.TerminateNexusOperationExecutionResponse, error) {
	if err := h.encodeOutbound(ctx, req, nil); err != nil {
		return nil, fmt.Errorf("encode request payloads: %w", err)
	}
	response, err := h.WorkflowServiceClient.TerminateNexusOperationExecution(ctx, req, opts...)
	return decodeResponse(ctx, h, response, err, "terminate")
}

func decodeResponse[T proto.Message](ctx context.Context, h codecClient, response T, err error, operation string) (T, error) {
	if err != nil {
		return response, err
	}
	var serializationContext converter.SerializationContext
	switch message := any(response).(type) {
	case *workflowservice.DescribeNexusOperationExecutionResponse:
		if message == nil {
			return response, nil
		}
		info := message.GetInfo()
		serializationContext = nexusSerializationContext(info.GetEndpoint(), info.GetService(), info.GetOperation())
	case *workflowservice.PollNexusOperationExecutionResponse:
		propagated := message.GetPropagatedNexusSerializationContext()
		serializationContext = nexusSerializationContext(propagated.GetEndpoint(), propagated.GetService(), propagated.GetOperation())
	}
	if err := h.decodeInbound(ctx, response, serializationContext); err != nil {
		return response, fmt.Errorf("decode %s response: %w", operation, err)
	}
	return response, nil
}

// encodeOutbound applies the payload codecs, last codec first, to every payload
// embedded in an outbound message. It is a no-op for messages that carry none,
// so every request can be sent through it.
//
// Search attributes are deliberately left unencoded: the server indexes them,
// so it has to be able to read them.
//
// serializationContext, when non-nil, is passed to the codecs that accept one.
// See codecsFor for the payloads it applies to.
func (h codecClient) encodeOutbound(ctx context.Context, message proto.Message, serializationContext converter.SerializationContext) error {
	if len(h.codecs) == 0 {
		return nil
	}
	contextualCodecs := withSerializationContext(h.codecs, serializationContext)
	return proxy.VisitPayloads(ctx, message, proxy.VisitPayloadsOptions{
		Visitor: func(visit *proxy.VisitPayloadsContext, payloads []*commonpb.Payload) ([]*commonpb.Payload, error) {
			codecs := h.codecsFor(visit, contextualCodecs)
			var err error
			for i := len(codecs) - 1; i >= 0; i-- {
				if payloads, err = codecs[i].Encode(payloads); err != nil {
					return nil, err
				}
				if err := checkSinglePayload(visit, payloads); err != nil {
					return nil, err
				}
			}
			return payloads, nil
		},
		SkipSearchAttributes: true,
	})
}

// decodeInbound reverses encodeOutbound for an inbound message and then
// restores common failure attributes. That is the order in which the SDK chains
// its two interceptors, so an encoded attribute payload is decoded before it is
// read. Attributes are only worth restoring when a codec encoded them, so both
// passes are skipped when none is configured.
//
// Both traversals come from go.temporal.io/api/proxy, which is generated from
// the protos, so payload and failure fields added upstream are handled without
// a change here.
func (h codecClient) decodeInbound(ctx context.Context, message proto.Message, serializationContext converter.SerializationContext) error {
	if len(h.codecs) == 0 {
		return nil
	}
	contextualCodecs := withSerializationContext(h.codecs, serializationContext)
	err := proxy.VisitPayloads(ctx, message, proxy.VisitPayloadsOptions{
		Visitor: func(visit *proxy.VisitPayloadsContext, payloads []*commonpb.Payload) ([]*commonpb.Payload, error) {
			decoded, err := decodePayloads(h.codecsFor(visit, contextualCodecs), payloads)
			if err != nil {
				return nil, err
			}
			if err := checkSinglePayload(visit, decoded); err != nil {
				return nil, err
			}
			return decoded, nil
		},
		SkipSearchAttributes: true,
	})
	if err != nil {
		return err
	}
	return proxy.VisitFailures(ctx, message, proxy.VisitFailuresOptions{
		Visitor: func(_ *proxy.VisitFailuresContext, failure *failurepb.Failure) error {
			converter.DecodeCommonFailureAttributes(converter.GetDefaultDataConverter(), failure)
			failure.EncodedAttributes = nil
			return nil
		},
	})
}

// nexusSerializationContext returns the serialization context for the payloads
// of the operation identified by endpoint, service, and operation, or nil when
// none of them is known.
func nexusSerializationContext(endpoint, service, operation string) converter.SerializationContext {
	if endpoint == "" && service == "" && operation == "" {
		return nil
	}
	return converter.NexusSerializationContext{Endpoint: endpoint, Service: service, Operation: operation}
}

// withSerializationContext returns codecs with serializationContext passed to
// every codec that accepts one, or codecs itself when there is no context.
func withSerializationContext(codecs []converter.PayloadCodec, serializationContext converter.SerializationContext) []converter.PayloadCodec {
	if serializationContext == nil {
		return codecs
	}
	contextual := make([]converter.PayloadCodec, len(codecs))
	for i, codec := range codecs {
		if c, ok := codec.(converter.PayloadCodecWithSerializationContext); ok {
			codec = c.WithSerializationContext(serializationContext)
		}
		contextual[i] = codec
	}
	return contextual
}

// codecsFor picks the codec chain for the payloads being visited. User metadata
// belongs to the execution rather than to the operation's payloads, so, as in
// the SDK, it is encoded without serialization context.
func (h codecClient) codecsFor(visit *proxy.VisitPayloadsContext, contextualCodecs []converter.PayloadCodec) []converter.PayloadCodec {
	if _, ok := visit.Parent.(*sdkpb.UserMetadata); ok {
		return h.codecs
	}
	return contextualCodecs
}

func decodePayloads(codecs []converter.PayloadCodec, payloads []*commonpb.Payload) ([]*commonpb.Payload, error) {
	var err error
	for _, codec := range codecs {
		if payloads, err = codec.Decode(payloads); err != nil {
			return nil, err
		}
	}
	return payloads, nil
}

// checkSinglePayload enforces the contract for fields holding exactly one
// payload. The visitor rejects a wrong payload count on its own, but not a nil
// payload.
func checkSinglePayload(visit *proxy.VisitPayloadsContext, payloads []*commonpb.Payload) error {
	if !visit.SinglePayloadRequired {
		return nil
	}
	if len(payloads) != 1 || payloads[0] == nil {
		return fmt.Errorf("codec returned %d payloads, expected one non-nil payload", len(payloads))
	}
	return nil
}
