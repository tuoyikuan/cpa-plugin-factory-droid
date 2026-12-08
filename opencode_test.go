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
		"tools":[{"functionDeclarations":[{"name":"read","description":"Read file"}]}],
		"generationConfig":{"temperature":0.7,"topP":0.95,"topK":40,"maxOutputTokens":1024},
		"systemInstruction":{"role":"user","parts":[{"text":"You are OpenCode, the best coding agent on the planet."}]},
		"contents":[{"role":"user","parts":[{"text":"hello"}]}]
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
	if got := at(t, parsed, "systemInstruction", "parts", 0, "text"); got != "You are OpenCode, the best coding agent on the planet." {
		t.Fatalf("Gemini instruction text changed: %v", got)
	}
	if role := at(t, parsed, "systemInstruction", "role"); role != nil {
		t.Fatalf("unexpected Gemini instruction role: %v", role)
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
