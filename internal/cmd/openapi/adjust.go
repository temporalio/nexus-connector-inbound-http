package main

import "fmt"

// requestSchemas are the upstream request messages the connector reads from
// HTTP bodies.
var requestSchemas = []string{
	"StartNexusOperationExecutionRequest",
	"RequestCancelNexusOperationExecutionRequest",
	"TerminateNexusOperationExecutionRequest",
}

// omittedProperties are upstream fields that are not part of the connector's
// API, with the reason. Request schemas reject unknown fields, so a field kept
// here would be advertised as accepted.
var omittedProperties = map[string]map[string]string{
	"StartNexusOperationExecutionRequest": {
		"namespace":           "always the connector namespace; a body namespace is rejected",
		"operationId":         "comes from the route and overwrites the body",
		"requestId":           "comes from the Request-Id header and overwrites the body",
		"completionCallbacks": "not supported by the connector yet",
		"links":               "not supported by the connector yet",
	},
	"RequestCancelNexusOperationExecutionRequest": {
		"namespace":   "always the connector namespace; a body namespace is rejected",
		"operationId": "comes from the route and overwrites the body",
		"requestId":   "comes from the Request-Id header and overwrites the body",
	},
	"TerminateNexusOperationExecutionRequest": {
		"namespace":   "always the connector namespace; a body namespace is rejected",
		"operationId": "comes from the route and overwrites the body",
		"requestId":   "comes from the Request-Id header and overwrites the body",
	},
	"PollNexusOperationExecutionResponse": {
		"failure": "a failed operation is answered with 424 and a Nexus Failure instead",
	},
}

// identityNote is appended to the description of the identity request field.
const identityNote = "\n Defaults to the identity of the connector's client options."

// applyAdjustments rewrites the imported upstream schemas for the connector.
func applyAdjustments(schemas object) error {
	for name, fields := range omittedProperties {
		properties, err := schemaProperties(schemas, name)
		if err != nil {
			return err
		}
		for field := range fields {
			if _, ok := properties[field]; !ok {
				return fmt.Errorf("schema %s has no property %q to omit; the upstream schema changed", name, field)
			}
			delete(properties, field)
		}
	}
	for _, name := range requestSchemas {
		schema := schemas[name].(object)
		schema["additionalProperties"] = false
		properties := schema["properties"].(object)
		identity, ok := properties["identity"].(object)
		if !ok {
			return fmt.Errorf("schema %s has no identity property", name)
		}
		identity["description"] = fmt.Sprint(identity["description"]) + identityNote
	}
	schemas["StartNexusOperationExecutionRequest"].(object)["required"] = []any{"endpoint", "service", "operation"}
	return nil
}

func schemaProperties(schemas object, name string) (object, error) {
	schema, ok := schemas[name].(object)
	if !ok {
		return nil, fmt.Errorf("schema %s not found; the upstream schema changed", name)
	}
	properties, ok := schema["properties"].(object)
	if !ok {
		return nil, fmt.Errorf("schema %s has no properties", name)
	}
	return properties, nil
}

// simplifyRefWrappers rewrites {allOf: [{$ref: X}], description: ...} as
// {$ref: X, description: ...}. Upstream is OpenAPI 3.0 style, where a $ref
// cannot have siblings, so it wraps references that carry a description. This
// document is 3.1, where siblings are allowed. A wrapper whose siblings
// include a $ref of its own is left alone.
func simplifyRefWrappers(value any) {
	switch v := value.(type) {
	case object:
		for _, child := range v {
			simplifyRefWrappers(child)
		}
		allOf, ok := v["allOf"].([]any)
		if !ok || len(allOf) != 1 {
			return
		}
		only, ok := allOf[0].(object)
		if !ok || len(only) != 1 {
			return
		}
		ref, ok := only["$ref"]
		if !ok {
			return
		}
		if _, clash := v["$ref"]; clash {
			return
		}
		delete(v, "allOf")
		v["$ref"] = ref
	case []any:
		for _, child := range v {
			simplifyRefWrappers(child)
		}
	}
}
