package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"unicode/utf8"

	sdktranslator "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
	"github.com/tiktoken-go/tokenizer"
)

const maxCountTokensRequestBytes = 16 * 1024 * 1024

var (
	o200kOnce  sync.Once
	o200kCodec tokenizer.Codec
)

func getO200kCodec() tokenizer.Codec {
	o200kOnce.Do(func() {
		codec, err := tokenizer.Get(tokenizer.O200kBase)
		if err == nil {
			o200kCodec = codec
		}
	})
	return o200kCodec
}

// handleCountTokens provides local, zero-billing token estimation for
// executor.count_tokens across Claude, Responses, OpenAI Chat, and Gemini
// request payloads without calling Factory upstream inference.
func handleCountTokens(reqBytes []byte) ([]byte, bool) {
	var req executorRPCRequest
	if err := json.Unmarshal(reqBytes, &req); err != nil {
		return errorEnvelope("invalid_request", err.Error(), http.StatusBadRequest), false
	}
	if len(req.Payload) > maxCountTokensRequestBytes {
		return errorEnvelope("request_scoped", "count_tokens payload exceeds 16 MiB limit", http.StatusRequestEntityTooLarge), false
	}
	val, err := decodeJSON(req.Payload)
	if err != nil {
		return errorEnvelope("request_scoped", "factory: invalid JSON payload for count_tokens: "+err.Error(), http.StatusBadRequest), false
	}
	obj := objectOf(val)
	if obj == nil {
		return errorEnvelope("request_scoped", "factory: count_tokens payload must be a JSON object", http.StatusBadRequest), false
	}

	inputTokens := estimateRequestInputTokens(obj)
	clientFormat := normalizeClientFormat(req.Format)

	var respBody map[string]any
	if clientFormat == sdktranslator.FormatGemini {
		respBody = map[string]any{
			"totalTokens": inputTokens,
			"promptTokensDetails": []map[string]any{
				{"modality": "TEXT", "tokenCount": inputTokens},
			},
		}
	} else {
		respBody = map[string]any{
			"input_tokens": inputTokens,
		}
	}

	payload, errMarshal := json.Marshal(respBody)
	if errMarshal != nil {
		return errorEnvelope("marshal_error", errMarshal.Error(), http.StatusInternalServerError), false
	}
	return okEnvelope(map[string]any{
		"Payload": payload,
		"Headers": http.Header{"Content-Type": {"application/json"}},
	})
}

func estimateRequestInputTokens(req map[string]any) int64 {
	var sb strings.Builder
	var structuralOverhead int64

	// System instructions across Claude, Responses, and Gemini formats.
	collectTextValue(&sb, req["system"])
	collectTextValue(&sb, req["instructions"])
	collectTextValue(&sb, req["systemInstruction"])

	// Conversation turns across Messages/Chat, Responses, and Gemini.
	for _, listKey := range []string{"messages", "input", "contents"} {
		for _, item := range arrayOf(req[listKey]) {
			structuralOverhead += 4
			collectMessageItem(&sb, item)
		}
	}
	if rawInput, ok := stringAt(req, "input"); ok {
		appendText(&sb, rawInput)
	}

	// Tool declarations (strip binary data if any, count JSON structure).
	if tools := req["tools"]; tools != nil {
		if raw, err := encodeJSON(tools); err == nil {
			appendText(&sb, string(raw))
		}
	}

	tokens := countTextTokens(sb.String()) + structuralOverhead
	if tokens < 0 {
		return 0
	}
	return tokens
}

func collectMessageItem(sb *strings.Builder, item any) {
	if s, ok := item.(string); ok {
		appendText(sb, s)
		return
	}
	obj := objectOf(item)
	if obj == nil {
		return
	}
	if role, ok := stringAt(obj, "role"); ok {
		appendText(sb, role)
	}
	if name, ok := stringAt(obj, "name"); ok {
		appendText(sb, name)
	}
	// OpenAI Responses function_call / function_call_output fields
	if args, ok := stringAt(obj, "arguments"); ok {
		appendText(sb, args)
	}
	if output, ok := obj["output"]; ok {
		collectContentBlocks(sb, output)
	}
	if content, ok := obj["content"]; ok {
		collectContentBlocks(sb, content)
	}
	if parts, ok := obj["parts"]; ok {
		collectContentBlocks(sb, parts)
	}
	if toolCalls := arrayOf(obj["tool_calls"]); len(toolCalls) > 0 {
		for _, tc := range toolCalls {
			tcObj := objectOf(tc)
			if tcObj == nil {
				continue
			}
			if fn := objectOf(tcObj["function"]); fn != nil {
				if name, ok := stringAt(fn, "name"); ok {
					appendText(sb, name)
				}
				if args, ok := stringAt(fn, "arguments"); ok {
					appendText(sb, args)
				}
			}
		}
	}
}

func collectContentBlocks(sb *strings.Builder, value any) {
	switch v := value.(type) {
	case string:
		appendText(sb, v)
	case []any:
		for _, elem := range v {
			collectContentBlock(sb, elem)
		}
	case map[string]any:
		collectContentBlock(sb, v)
	}
}

func collectContentBlock(sb *strings.Builder, block any) {
	if s, ok := block.(string); ok {
		appendText(sb, s)
		return
	}
	obj := objectOf(block)
	if obj == nil {
		return
	}
	typ, _ := stringAt(obj, "type")
	switch typ {
	case "image", "document", "image_url", "input_image", "input_file", "file", "redacted_thinking":
		// Do not tokenize raw base64 media payloads or opaque redacted blobs.
		return
	case "thinking":
		if thinking, ok := stringAt(obj, "thinking"); ok {
			appendText(sb, thinking)
		}
		return
	case "tool_use":
		if name, ok := stringAt(obj, "name"); ok {
			appendText(sb, name)
		}
		if input := obj["input"]; input != nil {
			if raw, err := encodeJSON(input); err == nil {
				appendText(sb, string(raw))
			}
		}
		return
	case "tool_result":
		collectContentBlocks(sb, obj["content"])
		return
	}

	// Skip Gemini inlineData / fileData binary payloads.
	if obj["inlineData"] != nil || obj["inline_data"] != nil || obj["fileData"] != nil || obj["file_data"] != nil {
		return
	}

	if text, ok := stringAt(obj, "text"); ok {
		appendText(sb, text)
	}
	if fc := objectOf(obj["functionCall"]); fc != nil {
		if name, ok := stringAt(fc, "name"); ok {
			appendText(sb, name)
		}
		if args := fc["args"]; args != nil {
			if raw, err := encodeJSON(args); err == nil {
				appendText(sb, string(raw))
			}
		}
	}
	if fr := objectOf(obj["functionResponse"]); fr != nil {
		if name, ok := stringAt(fr, "name"); ok {
			appendText(sb, name)
		}
		if resp := fr["response"]; resp != nil {
			if raw, err := encodeJSON(resp); err == nil {
				appendText(sb, string(raw))
			}
		}
	}
	if summary := arrayOf(obj["summary"]); len(summary) > 0 {
		collectContentBlocks(sb, summary)
	}
}

func collectTextValue(sb *strings.Builder, value any) {
	switch v := value.(type) {
	case string:
		appendText(sb, v)
	case []any:
		for _, elem := range v {
			collectTextValue(sb, elem)
		}
	case map[string]any:
		if text, ok := stringAt(v, "text"); ok {
			appendText(sb, text)
		}
		if parts := arrayOf(v["parts"]); len(parts) > 0 {
			collectContentBlocks(sb, parts)
		}
	}
}

func appendText(sb *strings.Builder, s string) {
	if s == "" {
		return
	}
	if sb.Len() > 0 {
		sb.WriteByte('\n')
	}
	sb.WriteString(s)
}

func countTextTokens(text string) int64 {
	if text == "" {
		return 0
	}
	if codec := getO200kCodec(); codec != nil {
		if n, err := codec.Count(text); err == nil {
			return int64(n)
		}
	}
	// Fallback heuristic if tokenizer initialization fails: ~4 bytes per ASCII
	// token, ~1.5 tokens per multibyte rune.
	runes := utf8.RuneCountInString(text)
	bytesLen := len(text)
	if bytesLen == runes {
		return int64((bytesLen + 3) / 4)
	}
	return int64((bytesLen + 2) / 3)
}
