package main

import (
	"bytes"
	"sort"
	"strings"
)

var geminiKeyOrder = []string{"model", "contents", "systemInstruction", "tools", "generationConfig"}

// Factory Gemini routes by the first key on large request bodies and uses
// the Accept header, rather than a JSON stream field, to select streaming.
func encodeGeminiBody(upstreamModel string, request map[string]any) ([]byte, error) {
	request["model"] = upstreamModel
	delete(request, "stream")
	if strings.EqualFold(strings.TrimSpace(upstreamModel), "gemini-4-neon") {
		if config := objectOf(request["generationConfig"]); config != nil {
			for _, key := range []string{"temperature", "topP", "topK", "top_p", "top_k"} {
				delete(config, key)
			}
		}
	}
	switch instruction := request["systemInstruction"].(type) {
	case string:
		request["systemInstruction"] = map[string]any{"parts": []any{map[string]any{"text": instruction}}}
	case map[string]any:
		delete(instruction, "role")
	}
	return encodeOrderedObject(request, geminiKeyOrder)
}

func encodeOrderedObject(obj map[string]any, order []string) ([]byte, error) {
	seen := make(map[string]struct{}, len(order))
	keys := make([]string, 0, len(obj))
	for _, key := range order {
		if _, exists := obj[key]; exists {
			keys = append(keys, key)
			seen[key] = struct{}{}
		}
	}
	var rest []string
	for key := range obj {
		if _, done := seen[key]; !done {
			rest = append(rest, key)
		}
	}
	sort.Strings(rest)
	keys = append(keys, rest...)

	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, key := range keys {
		if i > 0 {
			buf.WriteByte(',')
		}
		encodedKey, err := encodeJSON(key)
		if err != nil {
			return nil, err
		}
		encodedValue, err := encodeJSON(obj[key])
		if err != nil {
			return nil, err
		}
		buf.Write(encodedKey)
		buf.WriteByte(':')
		buf.Write(encodedValue)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}
