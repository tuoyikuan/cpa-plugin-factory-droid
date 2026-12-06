package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	sdktranslator "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
	_ "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator/builtin"
)

// supportedExecutorFormats lists every client wire format the unified Factory
// plugin accepts and emits directly. Same-protocol requests pass through
// untouched; cross-protocol requests are translated in-plugin via CLIProxyAPI's
// built-in sdk/translator registry.
func supportedExecutorFormats() []string {
	return []string{
		sdktranslator.FormatClaude.String(),
		sdktranslator.FormatOpenAIResponse.String(),
		sdktranslator.FormatOpenAI.String(),
		sdktranslator.FormatGemini.String(),
		sdktranslator.FormatInteractions.String(),
	}
}

func normalizeClientFormat(raw string) sdktranslator.Format {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "none":
		return sdktranslator.FormatOpenAI
	case "claude", "anthropic":
		return sdktranslator.FormatClaude
	case "responses", "openai-response", "openai-responses", "openai_responses":
		return sdktranslator.FormatOpenAIResponse
	case "codex":
		return sdktranslator.FormatCodex
	case "openai", "chat-completions", "chat_completions", "openai-chat-completions", "openai_chat_completions":
		return sdktranslator.FormatOpenAI
	case "gemini":
		return sdktranslator.FormatGemini
	case "interactions":
		return sdktranslator.FormatInteractions
	default:
		return sdktranslator.FromString(strings.TrimSpace(raw))
	}
}

func upstreamFormatForFlavor(flavor string) sdktranslator.Format {
	switch flavor {
	case "anthropic":
		return sdktranslator.FormatClaude
	case "responses":
		return sdktranslator.FormatCodex
	case "gemini":
		return sdktranslator.FormatGemini
	case "chat":
		return sdktranslator.FormatOpenAI
	default:
		return sdktranslator.FormatOpenAI
	}
}

func isPassthroughFormat(clientFormat sdktranslator.Format, flavor string) bool {
	switch flavor {
	case "anthropic":
		return clientFormat == sdktranslator.FormatClaude
	case "responses":
		return clientFormat == sdktranslator.FormatOpenAIResponse || clientFormat == sdktranslator.FormatCodex
	case "gemini":
		return clientFormat == sdktranslator.FormatGemini
	case "chat":
		return clientFormat == sdktranslator.FormatOpenAI
	default:
		return false
	}
}

// translateInboundRequest converts a client request into the wire format that
// Factory's upstream endpoint expects for the target model's flavor.
// Returns (payload, needsResponseTranslation, err).
func translateInboundRequest(
	clientFormat sdktranslator.Format,
	flavor string,
	upstreamModel string,
	spec *modelSpec,
	payload []byte,
	headers http.Header,
	stream bool,
) ([]byte, bool, error) {
	if isPassthroughFormat(clientFormat, flavor) {
		return payload, false, nil
	}

	targetFormat := upstreamFormatForFlavor(flavor)
	if !sdktranslator.HasRequestTransformer(clientFormat, targetFormat) {
		return nil, false, fmt.Errorf("factory: unsupported translation from %s to %s", clientFormat, targetFormat)
	}

	translated := sdktranslator.TranslateRequestEnvelope(context.Background(), clientFormat, targetFormat, sdktranslator.RequestEnvelope{
		Format: clientFormat,
		Model:  upstreamModel,
		Stream: stream,
		Body:   payload,
	})
	if translated.Err != nil {
		return nil, false, translated.Err
	}

	body := translated.Body
	if flavor == "anthropic" {
		body = normalizeAdaptiveClaudeThinking(body, spec)
	} else if flavor == "responses" && clientFormat == sdktranslator.FormatClaude {
		body = applyClaudeCodexReasoningSummary(body, headers)
	}
	return body, true, nil
}

// normalizeAdaptiveClaudeThinking ensures adaptive-only Claude models (5.x and
// Fable) never receive budget-based thinking.type="enabled" or a disallowed
// thinking.type="disabled" after cross-protocol translation.
func normalizeAdaptiveClaudeThinking(body []byte, spec *modelSpec) []byte {
	if spec == nil || spec.Thinking == nil {
		return body
	}
	// Adaptive-only models declare Levels without Min/Max budget bounds.
	if spec.Thinking.Min != 0 || spec.Thinking.Max != 0 || len(spec.Thinking.Levels) == 0 {
		return body
	}
	value, err := decodeJSON(body)
	if err != nil {
		return body
	}
	req := objectOf(value)
	if req == nil {
		return body
	}
	thinkingObj := objectOf(req["thinking"])
	if thinkingObj == nil {
		return body
	}
	typ, _ := stringAt(thinkingObj, "type")
	changed := false
	switch typ {
	case "enabled":
		budget := int64(0)
		switch rawBudget := thinkingObj["budget_tokens"].(type) {
		case json.Number:
			if n, errInt := rawBudget.Int64(); errInt == nil {
				budget = n
			}
		case float64:
			budget = int64(rawBudget)
		}
		delete(thinkingObj, "budget_tokens")
		thinkingObj["type"] = "adaptive"
		changed = true

		outCfg := objectOf(req["output_config"])
		if outCfg == nil {
			outCfg = map[string]any{}
			req["output_config"] = outCfg
		}
		if existing, _ := stringAt(outCfg, "effort"); strings.TrimSpace(existing) == "" && budget > 0 {
			outCfg["effort"] = mapBudgetToClaudeEffort(budget)
		}
	case "disabled":
		if !spec.Thinking.ZeroAllowed {
			delete(thinkingObj, "budget_tokens")
			thinkingObj["type"] = "adaptive"
			changed = true
		}
	}
	if !changed {
		return body
	}
	out, err := encodeJSON(req)
	if err != nil {
		return body
	}
	return out
}

func mapBudgetToClaudeEffort(budget int64) string {
	switch {
	case budget <= 4096:
		return "low"
	case budget <= 12288:
		return "medium"
	case budget <= 24576:
		return "high"
	default:
		return "max"
	}
}

// applyClaudeCodexReasoningSummary requests reasoning summaries when Claude
// Code asks for thinking-display-updates on a Responses-routed model.
func applyClaudeCodexReasoningSummary(body []byte, headers http.Header) []byte {
	if headers == nil {
		return body
	}
	hasUpdatesBeta := false
	for _, val := range headerValuesCI(headers, "Anthropic-Beta") {
		if strings.Contains(val, "thinking-display-updates") {
			hasUpdatesBeta = true
			break
		}
	}
	if !hasUpdatesBeta {
		return body
	}
	value, err := decodeJSON(body)
	if err != nil {
		return body
	}
	req := objectOf(value)
	if req == nil {
		return body
	}
	reasoning := objectOf(req["reasoning"])
	if reasoning == nil {
		return body
	}
	if effort, _ := stringAt(reasoning, "effort"); strings.EqualFold(strings.TrimSpace(effort), "none") {
		return body
	}
	if summary, _ := stringAt(reasoning, "summary"); strings.TrimSpace(summary) != "" {
		return body
	}
	reasoning["summary"] = "auto"
	out, err := encodeJSON(req)
	if err != nil {
		return body
	}
	return out
}

func translateNonStreamResponse(
	clientFormat sdktranslator.Format,
	flavor string,
	requestedModel string,
	originalReq []byte,
	translatedReq []byte,
	upstreamBody []byte,
) []byte {
	upstreamFormat := upstreamFormatForFlavor(flavor)
	if flavor == "responses" {
		// Codex non-stream response translators expect a response.completed event envelope.
		upstreamBody = wrapCodexNonStreamResponse(upstreamBody)
	}
	var param any
	return sdktranslator.TranslateNonStream(
		context.Background(),
		upstreamFormat,
		clientFormat,
		requestedModel,
		originalReq,
		translatedReq,
		upstreamBody,
		&param,
	)
}

type streamTranslator struct {
	ctx            context.Context
	upstreamFormat sdktranslator.Format
	clientFormat   sdktranslator.Format
	requestedModel string
	originalReq    []byte
	translatedReq  []byte
	param          any
	hasNative      bool
	sawDone        bool
}

func newStreamTranslator(
	clientFormat sdktranslator.Format,
	flavor string,
	requestedModel string,
	originalReq []byte,
	translatedReq []byte,
) *streamTranslator {
	upstreamFormat := upstreamFormatForFlavor(flavor)
	orig := originalReq
	if clientFormat == sdktranslator.FormatClaude {
		orig = ensureStreamTrueInJSON(orig)
	}
	return &streamTranslator{
		ctx:            context.Background(),
		upstreamFormat: upstreamFormat,
		clientFormat:   clientFormat,
		requestedModel: requestedModel,
		originalReq:    orig,
		translatedReq:  translatedReq,
		hasNative:      sdktranslator.HasStreamResponseTransformer(clientFormat, upstreamFormat),
	}
}

func ensureStreamTrueInJSON(raw []byte) []byte {
	val, err := decodeJSON(raw)
	if err != nil {
		return raw
	}
	obj := objectOf(val)
	if obj == nil {
		return raw
	}
	if s, ok := obj["stream"].(bool); ok && s {
		return raw
	}
	obj["stream"] = true
	out, err := encodeJSON(obj)
	if err != nil {
		return raw
	}
	return out
}

func (t *streamTranslator) line(raw []byte) [][]byte {
	trimmed := bytes.TrimRight(raw, "\r\n")
	if len(trimmed) == 0 {
		return nil
	}
	if t.upstreamFormat == sdktranslator.FormatOpenAI && isOpenAIDoneLine(trimmed) {
		t.sawDone = true
	}
	frames := sdktranslator.TranslateStream(
		t.ctx,
		t.upstreamFormat,
		t.clientFormat,
		t.requestedModel,
		t.originalReq,
		t.translatedReq,
		trimmed,
		&t.param,
	)
	if t.hasNative && len(frames) == 1 && bytes.Equal(frames[0], trimmed) {
		// Registry returned the raw upstream SSE line as fallback (e.g. an "event:" line).
		return nil
	}
	out := make([][]byte, 0, len(frames))
	for _, frame := range frames {
		if len(frame) > 0 {
			out = append(out, frame)
		}
	}
	return out
}

func (t *streamTranslator) finish() [][]byte {
	if t.upstreamFormat == sdktranslator.FormatOpenAI && !t.sawDone {
		return t.line([]byte("data: [DONE]"))
	}
	return nil
}

func isOpenAIDoneLine(line []byte) bool {
	if bytes.HasPrefix(line, []byte("data:")) {
		line = bytes.TrimSpace(line[5:])
	}
	return bytes.Equal(line, []byte("[DONE]"))
}
