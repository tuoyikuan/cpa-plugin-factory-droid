package main

import (
	"encoding/json"
	"errors"
	"net/url"
	"strings"
)

// Factory's Anthropic endpoint requires an object schema without a root
// composition keyword. The wire envelope retains the caller's schema under
// one required property and is reversed when returning tool arguments.

// wrappedArgument is the single property a wrapped schema is declared with, and
// the key its arguments are carried under.
const wrappedArgument = "arguments"

// schemaCompositions are the root keywords Factory refuses.
var schemaCompositions = []string{"anyOf", "oneOf", "allOf"}

// errRecursiveToolSchema refuses a schema whose recursive anchor cannot be
// relocated under the wrapper without changing its resolution scope.
var errRecursiveToolSchema = errors.New("Factory: a recursive tool schema needs $id before it can be wrapped")

// defineSchemaWalkers returns the positions a schema walker visits, grouped by
// how they hold child schemas. Only these are visited: const, default and
// examples may hold ordinary data named $ref, properties or anyOf, which must
// not be rewritten.
func defineSchemaWalkers() (maps, lists, values []string) {
	// Maps of name -> schema.
	maps = []string{"properties", "patternProperties", "$defs", "definitions", "dependentSchemas"}
	// Lists of schemas.
	lists = []string{"anyOf", "oneOf", "allOf", "prefixItems"}
	// A schema, or a list of schemas.
	values = []string{
		"additionalProperties", "unevaluatedProperties", "propertyNames", "contains", "items",
		"additionalItems", "unevaluatedItems", "not", "if", "then", "else", "contentSchema",
	}
	return maps, lists, values
}

// legacyDraftSchema says whether a schema declares draft-03 or draft-04, where
// a schema's id is its "id".
func legacyDraftSchema(schema map[string]any) bool {
	version, _ := stringAt(schema, "$schema")
	return strings.Contains(version, "draft-03") || strings.Contains(version, "draft-04")
}

// hasCompositionKeyword says whether schema sets anyOf/oneOf/allOf at its root.
func hasCompositionKeyword(schema map[string]any) bool {
	for _, key := range schemaCompositions {
		if _, ok := schema[key]; ok {
			return true
		}
	}
	return false
}

// rebaseSchemaPointers moves a schema's local $ref/$dynamicRef pointers under
// the wrapper's properties/arguments, so they still resolve once the schema is
// nested there. A subschema with its own $id is a resource root and is left
// alone, except for a recursive anchor, which cannot move: that is refused
// rather than silently relocating its resolution scope.
func rebaseSchemaPointers(schema map[string]any, rebase, legacy bool) error {
	if schema == nil {
		return nil
	}
	id, hasID := stringAt(schema, "$id")
	if !hasID && legacy {
		id, hasID = stringAt(schema, "id")
	}
	if hasID && strings.SplitN(id, "#", 2)[0] != "" {
		rebase = false
	}
	if rebase {
		// Draft 2019-09's recursive anchor must remain a resource root.
		if anchor, _ := schema["$recursiveAnchor"].(bool); anchor {
			return errRecursiveToolSchema
		}
		if _, has := schema["$recursiveRef"]; has {
			return errRecursiveToolSchema
		}
		for _, key := range []string{"$ref", "$dynamicRef"} {
			ref, ok := schema[key].(string)
			if !ok || !strings.HasPrefix(ref, "#") {
				continue
			}
			pointer, err := url.PathUnescape(ref[1:])
			if err != nil {
				return err
			}
			if pointer == "" || strings.HasPrefix(pointer, "/") {
				schema[key] = "#/properties/" + wrappedArgument + ref[1:]
			}
		}
	}
	maps, lists, values := defineSchemaWalkers()
	for _, key := range maps {
		for _, child := range objectOf(schema[key]) {
			if err := rebaseSchemaPointers(objectOf(child), rebase, legacy); err != nil {
				return err
			}
		}
	}
	for _, key := range lists {
		for _, child := range arrayOf(schema[key]) {
			if err := rebaseSchemaPointers(objectOf(child), rebase, legacy); err != nil {
				return err
			}
		}
	}
	for _, key := range values {
		if children := arrayOf(schema[key]); children != nil {
			for _, child := range children {
				if err := rebaseSchemaPointers(objectOf(child), rebase, legacy); err != nil {
					return err
				}
			}
			continue
		}
		if err := rebaseSchemaPointers(objectOf(schema[key]), rebase, legacy); err != nil {
			return err
		}
	}
	for _, child := range objectOf(schema["dependencies"]) {
		if err := rebaseSchemaPointers(objectOf(child), rebase, legacy); err != nil {
			return err
		}
	}
	return nil
}

// truthyJSON mirrors the JS truthiness the $schema carry-over uses.
func truthyJSON(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case bool:
		return v
	case string:
		return v != ""
	case json.Number:
		return v.String() != "0"
	case []any:
		return len(v) > 0
	case map[string]any:
		return len(v) > 0
	default:
		return true
	}
}

func wrapAnthropicTools(request map[string]any) (map[string]bool, error) {
	tools := arrayOf(request["tools"])
	messages := arrayOf(request["messages"])
	if tools == nil || messages == nil {
		return nil, nil
	}
	wrapped := make(map[string]bool)
	for _, toolValue := range tools {
		tool := objectOf(toolValue)
		if tool == nil {
			continue
		}
		name, ok := stringAt(tool, "name")
		if !ok {
			continue
		}
		schema := objectOf(tool["input_schema"])
		if schema == nil || !hasCompositionKeyword(schema) {
			continue
		}
		if err := rebaseSchemaPointers(schema, true, legacyDraftSchema(schema)); err != nil {
			return nil, err
		}
		envelope := map[string]any{
			"type":                 "object",
			"properties":           map[string]any{wrappedArgument: schema},
			"required":             []any{wrappedArgument},
			"additionalProperties": false,
		}
		if version, has := schema["$schema"]; has && truthyJSON(version) {
			envelope["$schema"] = version
		}
		tool["input_schema"] = envelope
		if examples := arrayOf(tool["input_examples"]); examples != nil {
			wrappedExamples := make([]any, len(examples))
			for i, example := range examples {
				wrappedExamples[i] = map[string]any{wrappedArgument: example}
			}
			tool["input_examples"] = wrappedExamples
		}
		wrapped[name] = true
	}
	if len(wrapped) == 0 {
		return nil, nil
	}
	for _, messageValue := range messages {
		message := objectOf(messageValue)
		if message == nil {
			continue
		}
		if role, _ := stringAt(message, "role"); role != "assistant" {
			continue
		}
		for _, blockValue := range arrayOf(message["content"]) {
			block := objectOf(blockValue)
			if block == nil {
				continue
			}
			if typ, _ := stringAt(block, "type"); typ != "tool_use" {
				continue
			}
			if name, _ := stringAt(block, "name"); !wrapped[name] {
				continue
			}
			if input, has := block["input"]; has {
				block["input"] = map[string]any{wrappedArgument: input}
			}
		}
	}
	return wrapped, nil
}

func unwrapAnthropicArgument(input any) (any, bool) {
	if envelope := objectOf(input); envelope != nil {
		if value, has := envelope[wrappedArgument]; has && len(envelope) == 1 {
			return value, true
		}
	}
	return nil, false
}
