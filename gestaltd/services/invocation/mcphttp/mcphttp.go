package mcphttp

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	mcpgo "github.com/mark3labs/mcp-go/mcp"
	"github.com/valon-technologies/gestalt/server/core/catalog"
)

const (
	Method      = http.MethodPost
	ContentType = "application/json"

	ConnectionParam = "_connection"
	InstanceParam   = "_instance"

	FieldMeta              = "_meta"
	FieldContent           = "content"
	FieldStructuredContent = "structuredContent"
	FieldIsError           = "isError"
)

var (
	ErrNotVisible       = errors.New("mcp operation is not visible on HTTP")
	ErrMethodNotAllowed = errors.New("mcp operation requires POST")
)

type ToolResultEnvelope struct {
	Meta              *mcpgo.Meta     `json:"_meta,omitempty"`
	Content           []mcpgo.Content `json:"content"`
	StructuredContent any             `json:"structuredContent,omitempty"`
	IsError           bool            `json:"isError"`
}

func IsPassthrough(op catalog.CatalogOperation) bool {
	return op.Transport == catalog.TransportMCPPassthrough
}

func VisibleOnHTTP(op catalog.CatalogOperation) bool {
	return !IsPassthrough(op) || !UsesReservedHTTPParams(op)
}

func ProjectCatalogOperation(op catalog.CatalogOperation) catalog.CatalogOperation {
	if !IsPassthrough(op) {
		return op
	}
	op.Method = Method
	op.OutputSchema = OutputSchema(op.OutputSchema)
	return op
}

func ValidateInvocation(op catalog.CatalogOperation, method string) error {
	if !IsPassthrough(op) {
		return nil
	}
	if !VisibleOnHTTP(op) {
		return ErrNotVisible
	}
	if method != Method {
		return ErrMethodNotAllowed
	}
	return nil
}

func UsesReservedHTTPParams(op catalog.CatalogOperation) bool {
	for _, param := range op.Parameters {
		if reservedHTTPParamName(param.Name) || reservedHTTPParamName(param.WireName) {
			return true
		}
	}
	if len(op.InputSchema) == 0 {
		return false
	}
	var schema any
	if err := json.Unmarshal(op.InputSchema, &schema); err != nil {
		return false
	}
	return schemaExposesReservedHTTPParams(schema, schema, map[string]struct{}{})
}

func EnvelopeFromToolResult(result *mcpgo.CallToolResult) ToolResultEnvelope {
	envelope := ToolResultEnvelope{
		Content: []mcpgo.Content{},
	}
	if result == nil {
		return envelope
	}
	envelope.Meta = result.Meta
	if result.Content != nil {
		envelope.Content = result.Content
	}
	envelope.StructuredContent = result.StructuredContent
	envelope.IsError = result.IsError
	return envelope
}

func MarshalToolResultEnvelope(result *mcpgo.CallToolResult) (string, error) {
	body, err := json.Marshal(EnvelopeFromToolResult(result))
	if err != nil {
		return "", err
	}
	return string(body), nil
}

func OutputSchema(structuredSchema json.RawMessage) json.RawMessage {
	structured := any(map[string]any{
		"type":                 "object",
		"additionalProperties": true,
	})
	if len(structuredSchema) > 0 && json.Valid(structuredSchema) {
		var parsed any
		if err := json.Unmarshal(structuredSchema, &parsed); err == nil && parsed != nil {
			structured = parsed
		}
	}
	schema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			FieldContent: map[string]any{
				"type": "array",
				"items": map[string]any{
					"type":                 "object",
					"additionalProperties": true,
				},
			},
			FieldStructuredContent: structured,
			FieldMeta: map[string]any{
				"type":                 "object",
				"additionalProperties": true,
			},
			FieldIsError: map[string]any{"type": "boolean"},
		},
		"required":             []string{FieldContent, FieldIsError},
		"additionalProperties": true,
	}
	raw, err := json.Marshal(schema)
	if err != nil {
		return nil
	}
	return raw
}

func reservedHTTPParamName(name string) bool {
	switch strings.TrimSpace(name) {
	case ConnectionParam, InstanceParam:
		return true
	default:
		return false
	}
}

func schemaExposesReservedHTTPParams(root, schema any, seenRefs map[string]struct{}) bool {
	obj, ok := schema.(map[string]any)
	if !ok {
		return false
	}
	if rawProps, ok := obj["properties"].(map[string]any); ok {
		for name := range rawProps {
			if reservedHTTPParamName(name) {
				return true
			}
		}
	}
	if rawRef, ok := obj["$ref"].(string); ok && strings.TrimSpace(rawRef) != "" {
		ref := strings.TrimSpace(rawRef)
		if _, seen := seenRefs[ref]; !seen {
			// Gestalt does not dereference remote schemas here; inspect local
			// siblings and local refs, but do not hide tools solely for unknown refs.
			if target, ok := resolveLocalJSONRef(root, ref); ok {
				seenRefs[ref] = struct{}{}
				if schemaExposesReservedHTTPParams(root, target, seenRefs) {
					return true
				}
			}
		}
	}
	for _, keyword := range []string{"allOf", "anyOf", "oneOf"} {
		branches, ok := obj[keyword].([]any)
		if !ok {
			continue
		}
		for _, branch := range branches {
			if schemaExposesReservedHTTPParams(root, branch, seenRefs) {
				return true
			}
		}
	}
	return false
}

func resolveLocalJSONRef(root any, ref string) (any, bool) {
	if ref == "#" {
		return root, true
	}
	if !strings.HasPrefix(ref, "#/") {
		return nil, false
	}
	cur := root
	for _, segment := range strings.Split(strings.TrimPrefix(ref, "#/"), "/") {
		segment = strings.ReplaceAll(strings.ReplaceAll(segment, "~1", "/"), "~0", "~")
		switch node := cur.(type) {
		case map[string]any:
			next, ok := node[segment]
			if !ok {
				return nil, false
			}
			cur = next
		case []any:
			return nil, false
		default:
			return nil, false
		}
	}
	return cur, true
}
