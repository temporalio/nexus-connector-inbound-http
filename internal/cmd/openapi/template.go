package main

// template is the hand-written part of the document: the routes, the
// parameters and responses that exist only in the connector, and the schemas
// the connector defines itself. Anything it refers to under
// #/components/schemas that it does not define is imported from the upstream
// OpenAPI document (see importSchemas).
//
// Two markers are resolved by the generator and never reach the output:
// x-upstream-operation names the upstream operation to take query parameters
// from, and a {upstream: name} parameter entry becomes that operation's query
// parameter of that name, with its keys optionally changed by override.
const template = `
openapi: 3.1.0
info:
  title: Nexus Inbound HTTP Connector
  version: 0.1.0
  description: |-
    HTTP API for Temporal Standalone Nexus Operations, served by the
    nexushttp.Handler. This project is experimental and the API is subject to
    change without notice.

    Request and response bodies use Temporal's protobuf JSON encoding, the one
    behind Temporal's grpc-gateway HTTP API: protobuf JSON field names,
    durations as strings such as "3600s", bytes as base64, and unknown request
    fields rejected. Enums are written canonically here; the camel-case
    spelling, for example Closed, is accepted too.

    Authentication, authorization, rate limiting, and TLS are not provided by
    the connector. The host application owns them. Every request runs against
    the single namespace the connector is configured with, so a namespace is
    never part of a request.

    Request bodies are limited to 4 MiB by default, which is configurable.
servers:
  - url: http://localhost:8080
tags:
  - name: Operations
paths:
  /operations/{id}:
    parameters:
      - $ref: '#/components/parameters/OperationId'
    post:
      tags: [Operations]
      operationId: startOperation
      summary: Start an operation
      description: |-
        Always returns 201 Created. started in the response is false when an
        existing operation was reused.
      parameters:
        - $ref: '#/components/parameters/RequestId'
        - $ref: '#/components/parameters/NoPayloadShorthand'
        - $ref: '#/components/parameters/Pretty'
      requestBody:
        required: true
        content:
          application/json:
            schema:
              $ref: '#/components/schemas/StartNexusOperationExecutionRequest'
            example:
              endpoint: myEndpoint
              service: myService
              operation: myOperation
              input: {hello: world}
              scheduleToCloseTimeout: 3600s
      responses:
        '201':
          description: Operation started or an existing one reused.
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/StartNexusOperationExecutionResponse'
        '400': {$ref: '#/components/responses/BadRequest'}
        '403': {$ref: '#/components/responses/Error'}
        '409': {$ref: '#/components/responses/Error'}
        '500': {$ref: '#/components/responses/InternalError'}
    get:
      x-upstream-operation: DescribeNexusOperationExecution
      tags: [Operations]
      operationId: describeOperation
      summary: Describe an operation
      parameters:
        - upstream: runId
        - upstream: includeInput
        - upstream: includeOutcome
        - upstream: longPollToken
        - $ref: '#/components/parameters/NoPayloadShorthand'
        - $ref: '#/components/parameters/Pretty'
      responses:
        '200':
          description: The operation.
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/DescribeNexusOperationExecutionResponse'
        '400': {$ref: '#/components/responses/BadRequest'}
        '404': {$ref: '#/components/responses/Error'}
        '500': {$ref: '#/components/responses/InternalError'}
  /operations/{id}/poll:
    parameters:
      - $ref: '#/components/parameters/OperationId'
    get:
      x-upstream-operation: PollNexusOperationExecution
      tags: [Operations]
      operationId: pollOperation
      summary: Long-poll for completion
      description: |-
        Waits until the operation reaches waitStage. When the operation closed
        with a failure, the response is 424 carrying a Nexus Failure instead of
        the poll response message.
      parameters:
        - upstream: runId
        - upstream: waitStage
          override:
            description: |-
              Stage to wait for. The operation may be in a more advanced stage when the poll is unblocked.
              Defaults to NEXUS_OPERATION_WAIT_STAGE_CLOSED when omitted.
            schema:
              default: NEXUS_OPERATION_WAIT_STAGE_CLOSED
        - $ref: '#/components/parameters/NoPayloadShorthand'
        - $ref: '#/components/parameters/Pretty'
      responses:
        '200':
          description: The operation reached the wait stage without a failure.
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/PollNexusOperationExecutionResponse'
        '400': {$ref: '#/components/responses/BadRequest'}
        '404': {$ref: '#/components/responses/Error'}
        '424': {$ref: '#/components/responses/OperationFailed'}
        '500': {$ref: '#/components/responses/InternalError'}
  /operations:
    get:
      x-upstream-operation: ListNexusOperationExecutions
      tags: [Operations]
      operationId: listOperations
      summary: List operations
      description: Returns exactly one page plus its continuation token.
      parameters:
        - upstream: query
        - upstream: pageSize
        - upstream: nextPageToken
        - $ref: '#/components/parameters/NoPayloadShorthand'
        - $ref: '#/components/parameters/Pretty'
      responses:
        '200':
          description: One page of operations.
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/ListNexusOperationExecutionsResponse'
        '400': {$ref: '#/components/responses/BadRequest'}
        '500': {$ref: '#/components/responses/InternalError'}
  /operation-count:
    get:
      x-upstream-operation: CountNexusOperationExecutions
      tags: [Operations]
      operationId: countOperations
      summary: Count operations
      parameters:
        - upstream: query
        - $ref: '#/components/parameters/NoPayloadShorthand'
        - $ref: '#/components/parameters/Pretty'
      responses:
        '200':
          description: The count.
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/CountNexusOperationExecutionsResponse'
        '400': {$ref: '#/components/responses/BadRequest'}
        '500': {$ref: '#/components/responses/InternalError'}
  /operations/{id}/cancel:
    parameters:
      - $ref: '#/components/parameters/OperationId'
    post:
      tags: [Operations]
      operationId: cancelOperation
      summary: Request cancellation of an operation
      description: Cancellation is eventually consistent, hence 202 Accepted.
      parameters:
        - $ref: '#/components/parameters/RunId'
        - $ref: '#/components/parameters/RequestId'
        - $ref: '#/components/parameters/NoPayloadShorthand'
        - $ref: '#/components/parameters/Pretty'
      requestBody:
        required: false
        content:
          application/json:
            schema:
              $ref: '#/components/schemas/RequestCancelNexusOperationExecutionRequest'
      responses:
        '202':
          description: Cancellation requested.
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/RequestCancelNexusOperationExecutionResponse'
        '400': {$ref: '#/components/responses/BadRequest'}
        '404': {$ref: '#/components/responses/Error'}
        '500': {$ref: '#/components/responses/InternalError'}
  /operations/{id}/terminate:
    parameters:
      - $ref: '#/components/parameters/OperationId'
    post:
      tags: [Operations]
      operationId: terminateOperation
      summary: Terminate an operation
      description: Termination takes effect immediately.
      parameters:
        - $ref: '#/components/parameters/RunId'
        - $ref: '#/components/parameters/RequestId'
        - $ref: '#/components/parameters/NoPayloadShorthand'
        - $ref: '#/components/parameters/Pretty'
      requestBody:
        required: false
        content:
          application/json:
            schema:
              $ref: '#/components/schemas/TerminateNexusOperationExecutionRequest'
      responses:
        '200':
          description: Operation terminated.
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/TerminateNexusOperationExecutionResponse'
        '400': {$ref: '#/components/responses/BadRequest'}
        '404': {$ref: '#/components/responses/Error'}
        '500': {$ref: '#/components/responses/InternalError'}
components:
  parameters:
    OperationId:
      name: id
      in: path
      required: true
      schema: {type: string, minLength: 1}
      description: Operation ID, unique among operations in the connector namespace.
    RunId:
      name: runId
      in: query
      schema: {type: string}
      description: |-
        Operation run ID. If empty the request targets the latest run.
        A runId in the request body takes precedence.
    RequestId:
      name: Request-Id
      in: header
      schema: {type: string}
      description: |-
        Temporal request ID, used as an idempotency token and generated when
        omitted. Clients retrying start, cancel, or terminate should reuse it.
    NoPayloadShorthand:
      name: noPayloadShorthand
      in: query
      allowEmptyValue: true
      schema: {type: boolean}
      description: |-
        Presence of this parameter, with any value, disables payload shorthand,
        so payloads use canonical protobuf JSON (metadata and data) instead of
        plain JSON values.
    Pretty:
      name: pretty
      in: query
      allowEmptyValue: true
      schema: {type: boolean}
      description: Presence of this parameter, with any value, indents success responses.
  responses:
    BadRequest:
      description: Invalid request.
      content:
        application/json:
          schema: {$ref: '#/components/schemas/Error'}
    Error:
      description: |-
        Error returned by Temporal, carrying the gRPC status message and the HTTP
        status grpc-gateway maps its code to. For example 403 when the endpoint
        does not allow the connector namespace, 404 for an unknown operation, and
        409 for an ID conflict.
      content:
        application/json:
          schema: {$ref: '#/components/schemas/Error'}
    InternalError:
      description: |-
        Internal error. The detail is logged by the connector and only a
        generated ID is returned: "internal error (ID: ...)".
      content:
        application/json:
          schema: {$ref: '#/components/schemas/Error'}
    OperationFailed:
      description: |-
        The operation closed with a failure. The body is a Nexus Failure
        preserving the Temporal failure type, details, stack trace, and cause
        chain.
      content:
        application/json:
          schema: {$ref: '#/components/schemas/NexusFailure'}
  schemas:
    Error:
      type: object
      required: [message]
      properties:
        message: {type: string}
      description: A subset of the Nexus Failure envelope.
    NexusFailure:
      type: object
      properties:
        message: {type: string}
        stackTrace: {type: string}
        metadata:
          type: object
          additionalProperties: {type: string}
          description: |-
            type is temporal.api.failure.v1.Failure for Temporal failures and
            nexus.HandlerError for Nexus handler failures.
        details:
          description: Structured JSON, to be decoded according to metadata.type.
        cause: {$ref: '#/components/schemas/NexusFailure'}
    Payload:
      description: |-
        With payload shorthand, which is the default, any JSON value is read and
        written as a json/plain payload, and null is a binary/null payload.
        Canonical protobuf JSON payloads (metadata and data) are accepted too,
        and are required with the noPayloadShorthand query parameter.
`
