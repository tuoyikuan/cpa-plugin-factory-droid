package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestOpenCodeSessionAffinityAndPromptCacheKey(t *testing.T) {
	s1 := conversationSessionID([]byte(`{"messages":[{"role":"user","content":"hi"}]}`), http.Header{
		"X-Opencode-Session": {"ses_abc123"},
	})
	if s1 != "ses_abc123" {
		t.Fatalf("x-opencode-session = %q, want ses_abc123", s1)
	}

	p1 := []byte(`{"prompt_cache_key":"oc-thread-42","input":[{"role":"user","content":"turn 1"}]}`)
	p2 := []byte(`{"prompt_cache_key":"oc-thread-42","input":[{"role":"user","content":"turn 1"},{"role":"assistant","content":"ok"},{"role":"user","content":"turn 2"}]}`)
	k1 := conversationSessionID(p1, nil)
	k2 := conversationSessionID(p2, nil)
	if k1 == "" || k1 != k2 {
		t.Fatalf("expected identical derived session id for same prompt_cache_key: %q vs %q", k1, k2)
	}
}

func TestGeminiOrderedBodyAndNoSampling(t *testing.T) {
	raw := []byte(`{
		"tools":[{"functionDeclarations":[{"name":"read","description":"Read file from the harness"}]}],
		"toolConfig":{"functionCallingConfig":{"mode":"ANY","allowedFunctionNames":["read"]}},
		"generationConfig":{"temperature":0.7,"topP":0.95,"topK":40,"maxOutputTokens":1024},
		"systemInstruction":{"role":"user","parts":[{"text":"You are OpenCode, the best coding agent on the planet."}]},
		"contents":[
			{"role":"user","parts":[{"text":"hello"}]},
			{"role":"model","parts":[{"functionCall":{"name":"read","args":{"path":"README.md"}}}]},
			{"role":"user","parts":[{"functionResponse":{"name":"read","response":{"output":"You are opencode, an interactive CLI tool that helps users with software engineering tasks."}}}]}
		]
	}`)

	prepared, err := prepareUpstreamBody("gemini", raw, "gemini-4-neon", true, false)
	if err != nil {
		t.Fatalf("prepareUpstreamBody(gemini) failed: %v", err)
	}
	bodyStr := string(prepared.Body)
	if !strings.HasPrefix(bodyStr, `{"model":"gemini-4-neon","contents":`) {
		t.Fatalf("expected model first then contents in Gemini body, got: %.120s", bodyStr)
	}
	var parsed map[string]any
	if err := json.Unmarshal(prepared.Body, &parsed); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	gc := objectOf(parsed["generationConfig"])
	for _, forbidden := range []string{"temperature", "topP", "topK"} {
		if _, exists := gc[forbidden]; exists {
			t.Fatalf("gemini-4-neon must strip %s from generationConfig: %v", forbidden, gc)
		}
	}
	if gc["maxOutputTokens"] == nil {
		t.Fatalf("expected maxOutputTokens preserved: %v", gc)
	}
	if got := at(t, parsed, "systemInstruction", "parts", 0, "text"); got != droidLine {
		t.Fatalf("Gemini instruction opening = %v, want droid's line", got)
	}
	if got := at(t, parsed, "systemInstruction", "parts", 1, "text"); got != "You are a coding agent." {
		t.Fatalf("Gemini instruction text = %v, want adapted identity", got)
	}
	if role := at(t, parsed, "systemInstruction", "role"); role != nil {
		t.Fatalf("unexpected Gemini instruction role: %v", role)
	}
	if got := at(t, parsed, "tools", 0, "functionDeclarations", 0, "name"); got != "Read" {
		t.Fatalf("Gemini tool name = %v, want Read", got)
	}
	if got := at(t, parsed, "tools", 0, "functionDeclarations", 0, "description"); got != "Read file from the runtime" {
		t.Fatalf("Gemini tool description = %v", got)
	}
	if got := at(t, parsed, "toolConfig", "functionCallingConfig", "allowedFunctionNames", 0); got != "Read" {
		t.Fatalf("Gemini allowedFunctionNames = %v, want Read", got)
	}
	if got := at(t, parsed, "contents", 1, "parts", 0, "functionCall", "name"); got != "Read" {
		t.Fatalf("Gemini history functionCall name = %v, want Read", got)
	}
	if got := at(t, parsed, "contents", 2, "parts", 0, "functionResponse", "name"); got != "Read" {
		t.Fatalf("Gemini history functionResponse name = %v, want Read", got)
	}
	fnOut, _ := at(t, parsed, "contents", 2, "parts", 0, "functionResponse", "response", "output").(string)
	if !strings.HasPrefix(fnOut, quotedToolPrefix) || strings.Contains(fnOut, "You are opencode, an interactive CLI tool") {
		t.Fatalf("Gemini functionResponse was not losslessly quoted: %q", fnOut)
	}
	if prepared.Aliases["Read"] != "read" {
		t.Fatalf("Gemini aliases = %v, want Read -> read", prepared.Aliases)
	}

	// Re-preparing an adapted Gemini body is idempotent.
	second, err := prepareUpstreamBody("gemini", prepared.Body, "gemini-4-neon", true, false)
	if err != nil {
		t.Fatalf("re-prepare(gemini) failed: %v", err)
	}
	if string(second.Body) != bodyStr {
		t.Fatalf("Gemini adaptation is not idempotent:\nfirst:  %s\nsecond: %s", bodyStr, second.Body)
	}

	// Non-stream and SSE replies restore the caller's Gemini functionCall name
	// without rewriting its arguments.
	reply := []byte(`{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"name":"Read","args":{"name":"Read"}}}]}}]}`)
	restored := restoreToolNamesInBody(reply, prepared.Aliases)
	if !strings.Contains(string(restored), `"functionCall":{"args":{"name":"Read"},"name":"read"}`) {
		t.Fatalf("Gemini reply restoration failed: %s", restored)
	}
	streamLine := []byte("data: " + string(reply) + "\n")
	emitted := newNameStream(prepared.Aliases).line(streamLine)
	if len(emitted) != 1 || !strings.Contains(string(emitted[0]), `"name":"read"`) || !strings.Contains(string(emitted[0]), `"args":{"name":"Read"}`) {
		t.Fatalf("Gemini stream restoration failed: %q", emitted)
	}
}

func TestFastModeAndOpenAISamplingStrip(t *testing.T) {
	// Anthropic Fast Mode model sets speed="fast" and FastBeta=true.
	anth, err := prepareUpstreamBody("anthropic", []byte(`{"messages":[{"role":"user","content":"hi"}]}`), "claude-opus-5-5-fast", true, false)
	if err != nil {
		t.Fatalf("anthropic fast prepare: %v", err)
	}
	if !anth.FastBeta {
		t.Fatal("expected FastBeta=true for claude-opus-5-5-fast")
	}
	if !strings.Contains(string(anth.Body), `"speed":"fast"`) {
		t.Fatalf("expected speed:fast in body: %s", string(anth.Body))
	}

	// OpenAI Responses Fast Mode sets service_tier="priority" and strips temperature/top_p.
	resp, err := prepareUpstreamBody("responses", []byte(`{"temperature":0.5,"top_p":0.9,"input":[{"role":"user","content":"hi"}]}`), "gpt-6.2-sol-fast", true, false)
	if err != nil {
		t.Fatalf("responses fast prepare: %v", err)
	}
	s := string(resp.Body)
	if !strings.Contains(s, `"service_tier":"priority"`) {
		t.Fatalf("expected service_tier:priority in body: %s", s)
	}
	if strings.Contains(s, `"temperature"`) || strings.Contains(s, `"top_p"`) {
		t.Fatalf("expected temperature and top_p stripped on OpenAI Responses: %s", s)
	}
}
