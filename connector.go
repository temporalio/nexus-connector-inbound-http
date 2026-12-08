// Package nexushttp provides an HTTP handler for invoking Temporal Standalone
// Nexus Operations through a Temporal Go SDK client it dials from
// caller-supplied client options.
package nexushttp

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"maps"
	"net/http"

	"github.com/temporalio/nexus-connector-inbound-http/handler"
	"go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/contrib/envconfig"
	"go.temporal.io/sdk/converter"
)

const (
	// clientName and clientVersion identify the connector to Temporal in place
	// of the Go SDK's "temporal-go" identity, which the SDK only attaches to
	// its own high-level calls and never to the WorkflowService stub.
	clientName    = handler.ClientName
	clientVersion = handler.ClientVersion

	clientNameHeader    = "client-name"
	clientVersionHeader = "client-version"
)

// identityHeadersProvider adds the connector's client name and version to every
// request, after any headers from the wrapped provider.
type identityHeadersProvider struct {
	next interface {
		GetHeaders(context.Context) (map[string]string, error)
	}
}

func (p identityHeadersProvider) GetHeaders(ctx context.Context) (map[string]string, error) {
	headers := map[string]string{}
	if p.next != nil {
		next, err := p.next.GetHeaders(ctx)
		if err != nil {
			return nil, err
		}
		maps.Copy(headers, next)
	}
	headers[clientNameHeader] = clientName
	headers[clientVersionHeader] = clientVersion
	return headers, nil
}

// RequestBodySizeLimit is a closed set of request body size configurations.
type RequestBodySizeLimit interface {
	requestBodySizeLimit()
}

// MaxRequestBodySize is an enforced request body size limit in bytes.
type MaxRequestBodySize int64

func (MaxRequestBodySize) requestBodySizeLimit() {}

// MaxRequestBodySizeNotEnforced disables request body size enforcement.
type MaxRequestBodySizeNotEnforced struct{}

func (MaxRequestBodySizeNotEnforced) requestBodySizeLimit() {}

// Options configures a Nexus HTTP handler.
type Options struct {
	// ClientOptions configures the Temporal client [NewHandler] dials. When it
	// is nil, NewHandler loads the options from Temporal environment
	// configuration with [envconfig.LoadDefaultClientOptions]: the TEMPORAL_*
	// environment variables layered over the temporal.toml profile they select.
	//
	// The connector calls Temporal through the client's low-level
	// WorkflowService, so only part of this struct reaches its requests:
	//
	//   - HostPort, Credentials, ConnectionOptions, and HeadersProvider open the
	//     connection and authenticate every call the connector makes. The connector adds its own
	//     client-name and client-version headers to HeadersProvider's, replacing
	//     any of the same name. HostPort
	//     defaults to [client.DefaultHostPort].
	//   - Namespace is written to every WorkflowService request. It defaults to
	//     [client.DefaultNamespace], matching the SDK client's own default.
	//   - Identity is written to start, cancel, and terminate requests whose
	//     body omits an identity. Unlike the SDK client, the connector does not
	//     synthesize an identity when this is empty; it leaves the field unset.
	//   - Logger and MetricsHandler, with DisableErrorCodeMetricTags, observe
	//     the connector's calls, because the SDK installs both as
	//     connection-level gRPC interceptors. Logger is unrelated to
	//     Options.Logger, which records the connector's own HTTP-layer errors.
	//   - Plugins are honored by client creation. A plugin that rewrites
	//     Namespace or Identity does not change what the connector sends: the
	//     connector reads both from these options as given.
	//
	// Every other field only affects the SDK's higher-level client APIs, which
	// the connector never calls, and is therefore ignored: DataConverter,
	// FailureConverter, ContextPropagators, Interceptors, ExternalStorage,
	// PayloadLimits, and the worker-only WorkerHeartbeatInterval, SdkName, and
	// SdkVersion. Use PayloadCodecs for payload encoding. TEMPORAL_CODEC_*
	// environment configuration is ignored for the same reason: it only
	// configures a remote data converter.
	ClientOptions *client.Options

	// PayloadCodecs are applied by the connector when reading and writing
	// operation input, result, and failure payloads. Direct WorkflowService
	// calls bypass the client's data converter.
	//
	// Codecs implementing converter.PayloadCodecWithSerializationContext
	// receive a converter.NexusSerializationContext naming the operation's
	// endpoint, service, and operation for those payloads. User metadata is
	// encoded and decoded without context, as in the SDK.
	PayloadCodecs []converter.PayloadCodec

	// MaxRequestBodySize accepts a MaxRequestBodySize byte limit or
	// MaxRequestBodySizeNotEnforced. It defaults to 4 MiB when unset. A
	// MaxRequestBodySize of zero rejects non-empty request bodies.
	MaxRequestBodySize RequestBodySizeLimit

	// Logger records internal server errors, each under a generated ID that is
	// also the only detail the caller receives. It defaults to slog.Default().
	Logger *slog.Logger
}

// Handler serves the complete Standalone Nexus Operation API over HTTP and owns
// the Temporal connection it dialed. Close it to release that connection.
type Handler struct {
	mux http.Handler
	// close shuts down the dialed connection. The SDK client it came from is
	// not retained: the connector only needs the WorkflowService stub bound to
	// that connection, which it captured in mux.
	close func()
}

// NewHandler dials Temporal and returns a handler for the complete Standalone
// Nexus Operation API. The context bounds the connection attempt only; served
// requests use their own contexts. Callers own the returned handler's
// connection and must call [Handler.Close] when they are done with it.
func NewHandler(ctx context.Context, options Options) (*Handler, error) {
	clientOptions, err := resolveClientOptions(options)
	if err != nil {
		return nil, err
	}
	clientOptions.HeadersProvider = identityHeadersProvider{next: clientOptions.HeadersProvider}
	temporalClient, err := client.DialContext(ctx, clientOptions)
	if err != nil {
		return nil, fmt.Errorf("dial Temporal: %w", err)
	}
	mux, err := newHandler(temporalClient.WorkflowService(), clientOptions, options)
	if err != nil {
		temporalClient.Close()
		return nil, err
	}
	return &Handler{mux: mux, close: temporalClient.Close}, nil
}

// ServeHTTP implements [http.Handler].
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mux.ServeHTTP(w, r)
}

// Close closes the Temporal connection [NewHandler] dialed. It does not wait
// for in-flight HTTP requests; shut down the HTTP server first.
func (h *Handler) Close() {
	h.close()
}

// resolveClientOptions returns the client options to dial with, loading them
// from Temporal environment configuration when the caller supplied none.
func resolveClientOptions(options Options) (client.Options, error) {
	if options.ClientOptions != nil {
		return *options.ClientOptions, nil
	}
	clientOptions, err := envconfig.LoadDefaultClientOptions()
	if err != nil {
		return client.Options{}, fmt.Errorf("load Temporal environment configuration: %w", err)
	}
	return clientOptions, nil
}

// newHandler builds the standalone adapter without changing the SDK's dial
// options or moving payload codecs into the SDK's interceptor chain.
func newHandler(service workflowservice.WorkflowServiceClient, clientOptions client.Options, options Options) (http.Handler, error) {
	if len(options.PayloadCodecs) > 0 {
		service = codecClient{
			WorkflowServiceClient: service,
			codecs:                append([]converter.PayloadCodec(nil), options.PayloadCodecs...),
		}
	}
	var bodyLimit handler.RequestBodySizeLimit
	switch value := options.MaxRequestBodySize.(type) {
	case nil:
	case MaxRequestBodySize:
		bodyLimit = handler.MaxRequestBodySize(value)
	default:
		bodyLimit = handler.MaxRequestBodySizeNotEnforced{}
	}
	return handler.New(service, handler.Options{
		Namespace:          cmp.Or(clientOptions.Namespace, client.DefaultNamespace),
		Identity:           clientOptions.Identity,
		MaxRequestBodySize: bodyLimit,
		Logger:             options.Logger,
	})
}
