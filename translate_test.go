package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	sdktranslator "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
)

func TestUnifiedRegisterModelsAndSingleAuth(t *testing.T) {
	regRaw, ok := handleRegister(nil)
	if !ok {
		t.Fatalf("handleRegister failed: %s", string(regRaw))
	}
	var env rpcEnvelope
	if err := json.Unmarshal(regRaw, &env); err != nil {
		t.Fatalf("unmarshal register: %v", err)
	}
	var reg struct {
		Metadata struct {
			Name         string           `json:"Name"`
			Version      string           `json:"Version"`
			Author       string           `json:"Author"`
			ConfigFields []map[string]any `json:"ConfigFields"`
		} `json:"metadata"`
		Capabilities struct {
			ModelProvider         bool     `json:"model_provider"`
			AuthProvider          bool     `json:"auth_provider"`
			QuotaProvider         bool     `json:"quota_provider"`
			Executor              bool     `json:"executor"`
			ExecutorInputFormats  []string `json:"executor_input_formats"`
			ExecutorOutputFormats []string `json:"executor_output_formats"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(env.Result, &reg); err != nil {
		t.Fatalf("unmarshal register result: %v", err)
	}
	if reg.Metadata.Name != "factory-droid" {
		t.Fatalf("metadata.Name = %q, want factory-droid", reg.Metadata.Name)
	}
	if reg.Metadata.Author != "tuoyikuan" {
		t.Fatalf("metadata.Author = %q, want tuoyikuan", reg.Metadata.Author)
	}
	if len(reg.Metadata.ConfigFields) == 0 {
		t.Fatalf("expected non-empty ConfigFields")
	}
	if !reg.Capabilities.ModelProvider || !reg.Capabilities.AuthProvider || !reg.Capabilities.QuotaProvider || !reg.Capabilities.Executor {
		t.Fatalf("capabilities = %+v, want all true", reg.Capabilities)
	}
	if len(reg.Capabilities.ExecutorInputFormats) != 5 || len(reg.Capabilities.ExecutorOutputFormats) != 5 {
		t.Fatalf("formats = in:%v out:%v, want 5 formats each", reg.Capabilities.ExecutorInputFormats, reg.Capabilities.ExecutorOutputFormats)
	}

	modelsRaw, ok := handleModelsStatic()
	if !ok {
		t.Fatalf("handleModelsStatic failed: %s", string(modelsRaw))
	}
	if err := json.Unmarshal(modelsRaw, &env); err != nil {
		t.Fatalf("unmarshal models: %v", err)
	}
	var modelsResp struct {
		Provider string            `json:"Provider"`
		Models   []pluginModelInfo `json:"Models"`
	}
	if err := json.Unmarshal(env.Result, &modelsResp); err != nil {
		t.Fatalf("unmarshal models result: %v", err)
	}
	if modelsResp.Provider != "factory" {
		t.Fatalf("Provider = %q, want factory", modelsResp.Provider)
	}
	wantCount := len(activeCatalogSpecs())
	if len(modelsResp.Models) != wantCount {
		t.Fatalf("len(Models) = %d, want %d", len(modelsResp.Models), wantCount)
	}
	for _, m := range modelsResp.Models {
		if m.Type != "factory" {
			t.Fatalf("model %s Type = %q, want factory", m.ID, m.Type)
		}
	}

	rawAuth := []byte(`{"type":"factory","email":"test@example.com","access_token":"tok"}`)
	auths := buildAuthRecord("factory-test.json", factoryAuthFile{Type: "factory", Email: "test@example.com", AccessToken: "tok"}, rawAuth)
	if len(auths) != 1 {
		t.Fatalf("len(auths) = %d, want 1", len(auths))
	}
	if auths[0]["Provider"] != "factory" || auths[0]["ID"] != "factory-test.json" || auths[0]["FileName"] != "factory-test.json" {
		t.Fatalf("auth = %v", auths[0])
	}
}

func TestResolveModelRoute(t *testing.T) {
	cases := []struct {
		in           string
		wantFlavor   string
		wantUpstream string
		wantProvider string
	}{
		{"factory/claude-opus-5-5", "anthropic", "claude-opus-5-5", "anthropic"},
		{"factory/gpt-6.1-sol", "responses", "gpt-6.1-sol", "openai"},
		{"factory/grok-4.7", "responses", "grok-4.7", "xai"},
		{"factory/glm-5.3", "chat", "glm-5.3", "fireworks"},
		{"factory/gemini-4-neon", "gemini", "gemini-4-neon", "google"},
		{"factory/mistral-large-4", "chat", "mistral-large-4", "mistral"},
		{"factory/claude-future-9", "", "claude-future-9", ""},
		{"factory/gpt-9-pro", "", "gpt-9-pro", ""},
		{"factory/grok-9", "", "grok-9", ""},
		{"factory/gemini-9", "", "gemini-9", ""},
		{"factory/deepseek-v9", "", "deepseek-v9", ""},
	}
	for _, tc := range cases {
		flavor, upstream, provider, spec := resolveModelRoute(tc.in)
		if flavor != tc.wantFlavor || upstream != tc.wantUpstream || provider != tc.wantProvider {
			t.Errorf("resolveModelRoute(%q) = (%q, %q, %q), want (%q, %q, %q)",
				tc.in, flavor, upstream, provider, tc.wantFlavor, tc.wantUpstream, tc.wantProvider)
		}
		if (spec == nil) != (tc.wantFlavor == "") {
			t.Errorf("resolveModelRoute(%q) spec = %v", tc.in, spec)
		}
	}
}

func TestCrossProtocolRequestMatrix(t *testing.T) {
	clientPayloads := map[sdktranslator.Format][]byte{
		sdktranslator.FormatClaude: []byte(`{
			"model":"factory/test",
			"max_tokens":1024,
			"system":"You are helpful.",
			"messages":[{"role":"user","content":"Hello"}]
		}`),
		sdktranslator.FormatOpenAIResponse: []byte(`{
			"model":"factory/test",
			"instructions":"You are helpful.",
			"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"Hello"}]}]
		}`),
		sdktranslator.FormatOpenAI: []byte(`{
			"model":"factory/test",
			"messages":[{"role":"system","content":"You are helpful."},{"role":"user","content":"Hello"}]
		}`),
		sdktranslator.FormatGemini: []byte(`{
			"contents":[{"role":"user","parts":[{"text":"Hello"}]}]
		}`),
		sdktranslator.FormatInteractions: []byte(`{
			"model":"factory/test",
			"input":"Hello"
		}`),
	}

	targets := []string{
		"factory/claude-opus-5-5",
		"factory/gpt-6.1-sol",
		"factory/glm-5.3",
		"factory/gemini-4-neon",
	}

	for clientFmt, payload := range clientPayloads {
		for _, targetModel := range targets {
			flavor, upstreamModel, _, spec := resolveModelRoute(targetModel)
			translated, needsResp, err := translateInboundRequest(clientFmt, flavor, upstreamModel, spec, payload, nil, true)
			if err != nil {
				t.Errorf("%s -> %s (%s) translate error: %v", clientFmt, targetModel, flavor, err)
				continue
			}
			wantTranslate := !isPassthroughFormat(clientFmt, flavor)
			if needsResp != wantTranslate {
				t.Errorf("%s -> %s needsResp = %v, want %v", clientFmt, targetModel, needsResp, wantTranslate)
			}
			prepared, err := prepareUpstreamBody(flavor, translated, upstreamModel, true, false)
			if err != nil {
				t.Errorf("%s -> %s (%s) prepareUpstreamBody error: %v", clientFmt, targetModel, flavor, err)
				continue
			}
			if !json.Valid(prepared.Body) {
				t.Errorf("%s -> %s (%s) invalid JSON output", clientFmt, targetModel, flavor)
			}
		}
	}
}

func TestNormalizeAdaptiveClaudeThinkingFromResponsesAndChat(t *testing.T) {
	flavor, upstreamModel, _, spec := resolveModelRoute("factory/claude-opus-5-5")
	if flavor != "anthropic" || spec == nil {
		t.Fatalf("unexpected route: %q %v", flavor, spec)
	}

	// Responses client sending reasoning.effort -> Claude adaptive thinking without budget_tokens.
	responsesReq := []byte(`{
		"model":"factory/claude-opus-5-5",
		"reasoning":{"effort":"high"},
		"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"Solve this"}]}]
	}`)
	out, needsResp, err := translateInboundRequest(sdktranslator.FormatOpenAIResponse, flavor, upstreamModel, spec, responsesReq, nil, true)
	if err != nil || !needsResp {
		t.Fatalf("responses->claude failed: needsResp=%v err=%v", needsResp, err)
	}
	assertAdaptiveThinkingOnly(t, out)

	// OpenAI Chat client sending reasoning_effort -> Claude adaptive thinking without budget_tokens.
	chatReq := []byte(`{
		"model":"factory/claude-opus-5-5",
		"reasoning_effort":"high",
		"messages":[{"role":"user","content":"Solve this"}]
	}`)
	outChat, needsResp, err := translateInboundRequest(sdktranslator.FormatOpenAI, flavor, upstreamModel, spec, chatReq, nil, true)
	if err != nil || !needsResp {
		t.Fatalf("openai->claude failed: needsResp=%v err=%v", needsResp, err)
	}
	assertAdaptiveThinkingOnly(t, outChat)
}

func assertAdaptiveThinkingOnly(t *testing.T, body []byte) {
	t.Helper()
	val, err := decodeJSON(body)
	if err != nil {
		t.Fatalf("decode body: %v", err)
	}
	req := objectOf(val)
	if thinkingObj := objectOf(req["thinking"]); thinkingObj != nil {
		if typ, _ := stringAt(thinkingObj, "type"); typ == "enabled" || typ == "disabled" {
			t.Fatalf("adaptive-only model got thinking.type=%q: %s", typ, string(body))
		}
		if _, hasBudget := thinkingObj["budget_tokens"]; hasBudget {
			t.Fatalf("adaptive-only model still has budget_tokens: %s", string(body))
		}
	}
}

func TestClaudeToResponsesAppliesReasoningSummaryForUpdatesBeta(t *testing.T) {
	flavor, upstreamModel, _, spec := resolveModelRoute("factory/gpt-6.1-sol")
	claudeReq := []byte(`{
		"model":"factory/gpt-6.1-sol",
		"max_tokens":1024,
		"thinking":{"type":"adaptive"},
		"output_config":{"effort":"high"},
		"messages":[{"role":"user","content":"Explain"}]
	}`)
	headers := http.Header{"Anthropic-Beta": {"interleaved-thinking-2025-05-14,thinking-display-updates-2026-01-01"}}
	out, needsResp, err := translateInboundRequest(sdktranslator.FormatClaude, flavor, upstreamModel, spec, claudeReq, headers, true)
	if err != nil || !needsResp {
		t.Fatalf("claude->responses failed: needsResp=%v err=%v", needsResp, err)
	}
	val, err := decodeJSON(out)
	if err != nil {
		t.Fatalf("decode output: %v", err)
	}
	reasoning := objectOf(objectOf(val)["reasoning"])
	if summary, _ := stringAt(reasoning, "summary"); summary != "auto" {
		t.Fatalf("reasoning.summary = %q, want auto (body=%s)", summary, string(out))
	}
}

func TestStreamTranslationCrossProtocolPreservesToolCall(t *testing.T) {
	claudeReq := []byte(`{
		"model":"factory/gpt-6.1-sol",
		"max_tokens":1024,
		"tools":[{"name":"Bash","description":"Run shell command","input_schema":{"type":"object","properties":{"command":{"type":"string"}}}}],
		"messages":[{"role":"user","content":"Run ls"}]
	}`)
	flavor, upstreamModel, _, spec := resolveModelRoute("factory/gpt-6.1-sol")
	translated, needsResp, err := translateInboundRequest(sdktranslator.FormatClaude, flavor, upstreamModel, spec, claudeReq, nil, true)
	if err != nil || !needsResp {
		t.Fatalf("translateInboundRequest failed: needsResp=%v err=%v", needsResp, err)
	}
	prepared, err := prepareUpstreamBody(flavor, translated, upstreamModel, true, false)
	if err != nil {
		t.Fatalf("prepareUpstreamBody failed: %v", err)
	}
	if name := at(t, decodeObject(t, prepared.Body), "tools", 0, "name"); name != "Execute" {
		t.Fatalf("upstream tool name = %v, want the alias Execute", name)
	}

	translator := newStreamTranslator(sdktranslator.FormatClaude, flavor, "factory/gpt-6.1-sol", claudeReq, prepared.Body)
	names := newNameStream(prepared.Aliases)

	upstreamLines := []string{
		"event: response.created\n",
		"data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_1\",\"model\":\"gpt-6.1-sol\"}}\n",
		"\n",
		"event: response.output_item.added\n",
		"data: {\"type\":\"response.output_item.added\",\"output_index\":0,\"item\":{\"type\":\"function_call\",\"id\":\"fc_1\",\"call_id\":\"call_1\",\"name\":\"Execute\",\"arguments\":\"\"}}\n",
		"\n",
		"event: response.function_call_arguments.delta\n",
		"data: {\"type\":\"response.function_call_arguments.delta\",\"output_index\":0,\"delta\":\"{\\\"command\\\":\\\"ls\\\"}\"}\n",
		"\n",
		"event: response.output_item.done\n",
		"data: {\"type\":\"response.output_item.done\",\"output_index\":0,\"item\":{\"type\":\"function_call\",\"id\":\"fc_1\",\"call_id\":\"call_1\",\"name\":\"Execute\",\"arguments\":\"{\\\"command\\\":\\\"ls\\\"}\"}}\n",
		"\n",
		"event: response.completed\n",
		"data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"status\":\"completed\",\"usage\":{\"input_tokens\":10,\"output_tokens\":5}}}\n",
		"\n",
	}

	var emitted strings.Builder
	for _, raw := range upstreamLines {
		for _, restored := range rewriteStreamLine(nil, names, []byte(raw)) {
			for _, tr := range translator.line(restored) {
				emitted.Write(tr)
			}
		}
	}
	for _, tr := range translator.finish() {
		emitted.Write(tr)
	}

	got := emitted.String()
	if !strings.Contains(got, "event: message_start") || !strings.Contains(got, "event: content_block_start") {
		t.Fatalf("expected Claude SSE events, got:\n%s", got)
	}
	if !strings.Contains(got, `"name":"Bash"`) || !strings.Contains(got, `"id":"call_1"`) || !strings.Contains(got, `\"command\":\"ls\"`) {
		t.Fatalf("expected tool name, call ID and arguments in translated Claude stream, got:\n%s", got)
	}
	if strings.Contains(got, "event: response.created") {
		t.Fatalf("raw upstream responses event leaked into Claude stream:\n%s", got)
	}
}

func TestStreamTranslationOpenAIChatToClaude(t *testing.T) {
	claudeReq := []byte(`{"model":"factory/glm-5.3","max_tokens":1024,"stream":true,"messages":[{"role":"user","content":"Hi"}]}`)
	flavor, upstreamModel, _, spec := resolveModelRoute("factory/glm-5.3")
	translated, needsResp, err := translateInboundRequest(sdktranslator.FormatClaude, flavor, upstreamModel, spec, claudeReq, nil, true)
	if err != nil || !needsResp {
		t.Fatalf("translateInboundRequest failed: needsResp=%v err=%v", needsResp, err)
	}
	prepared, err := prepareUpstreamBody(flavor, translated, upstreamModel, true, false)
	if err != nil {
		t.Fatalf("prepareUpstreamBody failed: %v", err)
	}
	translator := newStreamTranslator(sdktranslator.FormatClaude, flavor, "factory/glm-5.3", claudeReq, prepared.Body)

	upstreamLines := []string{
		"data: {\"id\":\"chatcmpl-1\",\"object\":\"chat.completion.chunk\",\"model\":\"glm-5.3\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"Hello\"},\"finish_reason\":null}]}\n",
		"\n",
		"data: {\"id\":\"chatcmpl-1\",\"object\":\"chat.completion.chunk\",\"model\":\"glm-5.3\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":5,\"completion_tokens\":2}}\n",
		"\n",
	}
	var emitted strings.Builder
	for _, raw := range upstreamLines {
		for _, tr := range translator.line([]byte(raw)) {
			emitted.Write(tr)
		}
	}
	// finish() should synthesize [DONE] when upstream omits it.
	for _, tr := range translator.finish() {
		emitted.Write(tr)
	}
	got := emitted.String()
	if !strings.Contains(got, "event: message_start") || !strings.Contains(got, "Hello") || !strings.Contains(got, "event: message_stop") {
		t.Fatalf("expected complete Claude SSE stream, got:\n%s", got)
	}
}

func TestStreamTranslationClaudeToOpenAIChatAndResponses(t *testing.T) {
	claudeLines := []string{
		"event: message_start\n",
		"data: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"model\":\"claude-opus-5-5\",\"usage\":{\"input_tokens\":10,\"output_tokens\":1}}}\n",
		"\n",
		"event: content_block_start\n",
		"data: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n",
		"\n",
		"event: content_block_delta\n",
		"data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"World\"}}\n",
		"\n",
		"event: content_block_stop\n",
		"data: {\"type\":\"content_block_stop\",\"index\":0}\n",
		"\n",
		"event: message_delta\n",
		"data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":3}}\n",
		"\n",
		"event: message_stop\n",
		"data: {\"type\":\"message_stop\"}\n",
		"\n",
	}

	// OpenAI Chat client calling factory/claude-opus-5-5.
	openaiReq := []byte(`{"model":"factory/claude-opus-5-5","messages":[{"role":"user","content":"Hi"}]}`)
	trChat := newStreamTranslator(sdktranslator.FormatOpenAI, "anthropic", "factory/claude-opus-5-5", openaiReq, openaiReq)
	var chatFrames [][]byte
	for _, raw := range claudeLines {
		chatFrames = append(chatFrames, trChat.line([]byte(raw))...)
	}
	chatJoined := ""
	for _, f := range chatFrames {
		if !json.Valid(f) {
			t.Fatalf("expected bare JSON frame for OpenAI chat, got: %s", string(f))
		}
		chatJoined += string(f)
	}
	if !strings.Contains(chatJoined, "World") {
		t.Fatalf("OpenAI chat translated stream missing text World: %s", chatJoined)
	}

	// OpenAI Responses client calling factory/claude-opus-5-5.
	respReq := []byte(`{"model":"factory/claude-opus-5-5","input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"Hi"}]}]}`)
	trResp := newStreamTranslator(sdktranslator.FormatOpenAIResponse, "anthropic", "factory/claude-opus-5-5", respReq, respReq)
	var respOut strings.Builder
	for _, raw := range claudeLines {
		for _, f := range trResp.line([]byte(raw)) {
			respOut.Write(f)
		}
	}
	if !strings.Contains(respOut.String(), "World") || !strings.Contains(respOut.String(), "response.completed") {
		t.Fatalf("OpenAI responses translated stream missing World or response.completed:\n%s", respOut.String())
	}
}

func TestNonStreamTranslationResponsesToClaude(t *testing.T) {
	claudeReq := []byte(`{"model":"factory/gpt-6.1-sol","max_tokens":1024,"messages":[{"role":"user","content":"Hi"}]}`)
	flavor, upstreamModel, _, spec := resolveModelRoute("factory/gpt-6.1-sol")
	translated, needsResp, err := translateInboundRequest(sdktranslator.FormatClaude, flavor, upstreamModel, spec, claudeReq, nil, false)
	if err != nil || !needsResp {
		t.Fatalf("translateInboundRequest failed: needsResp=%v err=%v", needsResp, err)
	}
	upstreamResp := []byte(`{
		"id":"resp_1",
		"object":"response",
		"status":"completed",
		"model":"gpt-6.1-sol",
		"output":[{"type":"message","id":"msg_1","status":"completed","role":"assistant","content":[{"type":"output_text","text":"Hello back"}]}],
		"usage":{"input_tokens":5,"output_tokens":3}
	}`)
	out := translateNonStreamResponse(sdktranslator.FormatClaude, flavor, "factory/gpt-6.1-sol", claudeReq, translated, upstreamResp)
	if !json.Valid(out) || !strings.Contains(string(out), "Hello back") || !strings.Contains(string(out), `"type":"message"`) {
		t.Fatalf("unexpected translated non-stream Claude response: %s", string(out))
	}
}
