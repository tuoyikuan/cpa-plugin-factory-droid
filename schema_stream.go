package main

import (
	"encoding/json"
	"strings"
)

type wrappedBlock struct {
	partial strings.Builder
	initial any
}

// schemaStream holds a wrapped tool's argument deltas until it can emit the
// unwrapped input. It leaves other blocks and their IDs untouched.
type schemaStream struct {
	wrapped map[string]bool
	pending map[int64]*wrappedBlock
	event   []byte
}

func newSchemaStream(wrapped map[string]bool) *schemaStream {
	return &schemaStream{wrapped: wrapped, pending: make(map[int64]*wrappedBlock)}
}

func schemaDataLine(payload []byte) []byte {
	return append(append([]byte("data: "), payload...), '\n')
}

// rewriteStreamLine turns one upstream SSE line into the lines the caller
// receives: a wrapped tool's arguments come back unwrapped, and the caller's own
// tool names are restored.
func rewriteStreamLine(schema *schemaStream, names *nameStream, line []byte) [][]byte {
	var out [][]byte
	for _, unwrapped := range schema.line(line) {
		out = append(out, names.line(unwrapped)...)
	}
	return out
}

func (r *schemaStream) line(line []byte) [][]byte {
	if r == nil {
		return [][]byte{line}
	}
	if strings.HasPrefix(string(line), "event: content_block_delta") || strings.HasPrefix(string(line), "event: content_block_stop") {
		if r.event != nil {
			previous := r.event
			r.event = line
			return [][]byte{previous}
		}
		r.event = line
		return nil
	}
	eventLine := r.event
	r.event = nil
	pass := [][]byte{line}
	if eventLine != nil {
		pass = [][]byte{eventLine, line}
	}
	payload, ok := strings.CutPrefix(string(line), "data:")
	if !ok {
		return pass
	}
	value, err := decodeJSON([]byte(payload))
	if err != nil {
		return pass
	}
	event := objectOf(value)
	typ, _ := stringAt(event, "type")
	if typ == "error" || typ == "message_stop" {
		clear(r.pending)
	}
	number, ok := event["index"].(json.Number)
	if !ok {
		return pass
	}
	index, err := number.Int64()
	if err != nil {
		return pass
	}
	switch typ {
	case "content_block_start":
		block := objectOf(event["content_block"])
		name, _ := stringAt(block, "name")
		if blockType, _ := stringAt(block, "type"); blockType != "tool_use" || !r.wrapped[name] {
			return pass
		}
		r.pending[index] = &wrappedBlock{initial: block["input"]}
		block["input"] = map[string]any{}
		encoded, err := encodeJSON(event)
		if err == nil {
			return [][]byte{schemaDataLine(encoded)}
		}
	case "content_block_delta":
		block := r.pending[index]
		delta := objectOf(event["delta"])
		deltaType, _ := stringAt(delta, "type")
		if partial, ok := stringAt(delta, "partial_json"); block != nil && deltaType == "input_json_delta" && ok {
			block.partial.WriteString(partial)
			return nil
		}
	case "content_block_stop":
		block := r.pending[index]
		if block == nil {
			return pass
		}
		delete(r.pending, index)
		arguments := block.partial.String()
		if arguments == "" {
			if block.initial == nil {
				return pass
			}
			encoded, err := encodeJSON(block.initial)
			if err != nil {
				return pass
			}
			arguments = string(encoded)
		}
		if parsed, err := decodeJSON([]byte(arguments)); err == nil {
			if unwrapped, ok := unwrapAnthropicArgument(parsed); ok {
				if encoded, err := encodeJSON(unwrapped); err == nil {
					arguments = string(encoded)
				}
			}
		}
		encoded, err := encodeJSON(map[string]any{
			"type": "content_block_delta", "index": index,
			"delta": map[string]any{"type": "input_json_delta", "partial_json": arguments},
		})
		if err == nil {
			return append([][]byte{[]byte("event: content_block_delta\n"), schemaDataLine(encoded), []byte("\n")}, pass...)
		}
	}
	return pass
}
