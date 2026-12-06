package main

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
)

func decodeObject(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	value, err := decodeJSON(raw)
	if err != nil || objectOf(value) == nil {
		t.Fatalf("expected JSON object: %s (%v)", raw, err)
	}
	return objectOf(value)
}

func TestExecutorRejectsUnknownModelBeforeUpstream(t *testing.T) {
	req := []byte(`{"Model":"factory/gpt-unregistered-fixture"}`)
	for _, method := range []string{"executor.execute", "executor.execute_stream"} {
		raw, ok := dispatchMethod(method, req)
		var env rpcEnvelope
		if err := json.Unmarshal(raw, &env); err != nil || ok || env.Error == nil || env.Error.Code != "model_not_found" || env.Error.HTTPStatus != http.StatusNotFound {
			t.Fatalf("%s: %s", method, raw)
		}
	}
}

func TestDeviceOAuthEntryRequiresConfiguration(t *testing.T) {
	applyPluginConfigYAML(nil)
	t.Cleanup(func() { applyPluginConfigYAML(nil) })
	raw, ok := handleAuthIdentifier()
	var env rpcEnvelope
	if err := json.Unmarshal(raw, &env); err != nil || !ok {
		t.Fatalf("auth.identifier: %s (%v)", raw, err)
	}
	entry := decodeObject(t, env.Result)
	if entry["identifier"] != nil || entry["entries"] != nil || !reflect.DeepEqual(entry["credential_providers"], []any{providerID}) {
		t.Fatalf("unconfigured auth advertises an OAuth entry or lost credential ownership: %s", env.Result)
	}
	for _, method := range []string{"auth.login.start", "auth.login.poll"} {
		raw, ok := dispatchMethod(method, []byte(`{}`))
		var env rpcEnvelope
		if err := json.Unmarshal(raw, &env); err != nil || ok || env.Error == nil || env.Error.Code != "oauth_not_configured" {
			t.Fatalf("%s: %s", method, raw)
		}
	}
	applyPluginConfigYAML([]byte("oauth_client_id: client_fixture\n"))
	raw, ok = handleAuthIdentifier()
	if err := json.Unmarshal(raw, &env); err != nil || !ok {
		t.Fatalf("auth.identifier with config: %s (%v)", raw, err)
	}
	entry = decodeObject(t, env.Result)
	if entry["identifier"] != providerID || at(t, entry, "entries", 0, "identifier") != providerID {
		t.Fatalf("missing configured OAuth entry: %s", env.Result)
	}
}

func TestPreparePreservesCallerContent(t *testing.T) {
	cases := []struct {
		flavor, model, request, expected string
	}{
		{"anthropic", "claude-opus-5-5", `{
			"system":"You are an AI agent running in OpenCode, a coding agent harness.\n# Harness",
			"messages":[
				{"role":"user","content":"Read with Bash. <system-reminder>Keep this</system-reminder>"},
				{"role":"assistant","content":[{"type":"tool_use","id":"tool_1","name":"Bash","input":{"command":"# Harness","id":9007199254740993}}]},
				{"role":"user","content":[{"type":"tool_result","tool_use_id":"tool_1","content":"You are an AI agent running in OpenCode, a coding agent harness."}]}
			],
			"tools":[{"name":"Bash","description":"Run the harness command","input_schema":{"type":"object","properties":{"command":{"type":"string","description":"Harness instructions"}}}}],
			"tool_choice":{"type":"tool","name":"Bash"}
		}`, `{"model":"claude-opus-5-5","max_tokens":8192,"stream":false}`},
		{"responses", "gpt-6.1-sol", `{
			"instructions":"You are running as a coding agent in the Codex CLI on a user's computer.",
			"input":[
				{"role":"developer","content":"# Harness"},
				{"type":"function_call","id":"fc_1","call_id":"call_1","name":"exec_command","arguments":"{\"command\":\"Keep this\"}"},
				{"type":"function_call_output","call_id":"call_1","output":"# Harness"}
			],
			"tools":[{"type":"function","name":"exec_command","description":"Run a harness command"}]
		}`, `{"model":"gpt-6.1-sol","store":false,"stream":false}`},
		{"chat", "glm-5.3", `{
			"messages":[
				{"role":"system","content":"You are OpenCode.\n# Harness"},
				{"role":"assistant","tool_calls":[{"id":"call_2","type":"function","function":{"name":"read","arguments":"{\"path\":\"# Harness\"}"}}]},
				{"role":"tool","tool_call_id":"call_2","content":"# Harness"}
			],
			"tools":[{"type":"function","function":{"name":"read","description":"Read from the harness"}}]
		}`, `{"model":"glm-5.3","stream":false}`},
		{"gemini", "gemini-4-neon", `{
			"systemInstruction":{"parts":[{"text":"You are OpenCode."},{"text":"# Harness"}]},
			"contents":[
				{"role":"model","parts":[{"functionCall":{"name":"read","id":"call_3","args":{"path":"# Harness"}}}]},
				{"role":"user","parts":[{"functionResponse":{"name":"read","id":"call_3","response":{"result":"# Harness"}}}]}
			],
			"tools":[{"functionDeclarations":[{"name":"read","description":"Read from the harness"}]}]
		}`, `{"model":"gemini-4-neon"}`},
	}
	for _, tc := range cases {
		t.Run(tc.flavor, func(t *testing.T) {
			prepared, err := prepareUpstreamBody(tc.flavor, []byte(tc.request), tc.model, false)
			if err != nil {
				t.Fatal(err)
			}
			want := decodeObject(t, []byte(tc.request))
			for k, v := range decodeObject(t, []byte(tc.expected)) {
				want[k] = v
			}
			if got := decodeObject(t, prepared.Body); !reflect.DeepEqual(got, want) {
				t.Fatalf("caller payload was changed beyond wire fields: %s", prepared.Body)
			}
		})
	}
}

func TestPrepareDoesNotInsertPrompt(t *testing.T) {
	for _, tc := range []struct{ flavor, model, key string }{
		{"anthropic", "claude-opus-5-5", "system"},
		{"responses", "gpt-6.1-sol", "instructions"},
		{"chat", "glm-5.3", "messages"},
		{"gemini", "gemini-4-neon", "systemInstruction"},
	} {
		prepared, err := prepareUpstreamBody(tc.flavor, []byte(`{}`), tc.model, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, present := decodeObject(t, prepared.Body)[tc.key]; present {
			t.Errorf("%s added %q: %s", tc.flavor, tc.key, prepared.Body)
		}
	}
}

func TestChatSystemPartsWireShape(t *testing.T) {
	payload := []byte(`{"messages":[{"role":"system","content":[{"type":"text","text":"Read this"},{"type":"text","text":"# Harness"}]},{"role":"user","content":"hello"}]}`)
	prepared, err := prepareUpstreamBody("chat", payload, "glm-5.3", false)
	if err != nil {
		t.Fatal(err)
	}
	got := at(t, decodeObject(t, prepared.Body), "messages", 0, "content")
	if got != "Read this\n# Harness" {
		t.Fatalf("system content = %v", got)
	}
}

func TestBuildUpstreamHeadersIdentifyPlugin(t *testing.T) {
	inbound := http.Header{"anthropic-beta": {"claude-code-20250219, interleaved-thinking-2025-05-14, OAUTH-2025-04-20, INTERLEAVED-THINKING-2025-05-14"}}
	betas := appendAnthropicBeta(filterAnthropicBetaHeader(inbound), anthropicFastModeBeta)
	for _, tc := range []struct{ flavor, provider string }{{"anthropic", "anthropic"}, {"responses", "openai"}} {
		h := buildUpstreamHeaders(tc.flavor, tc.provider, resolvedCreds{BearerToken: "fixture", OrgID: "org_fixture"}, "ses_fixture", true, betas)
		for name, want := range map[string]string{
			"User-Agent": "factory-droid-plugin/" + pluginVersion, "Accept": "text/event-stream",
			"Authorization": "Bearer fixture", "X-Api-Provider": tc.provider,
			"X-Factory-Org-Id": "org_fixture", "X-Session-Id": "ses_fixture",
		} {
			if got := h.Get(name); got != want {
				t.Errorf("%s %s = %q, want %q", tc.flavor, name, got, want)
			}
		}
		for _, name := range []string{"X-Factory-Client", "X-Client-Version", "X-Provider-Routing-Source", "X-Api-Key", "OpenAI-Platform"} {
			if got := h.Get(name); got != "" {
				t.Errorf("%s sent %s = %q", tc.flavor, name, got)
			}
		}
		if tc.flavor == "anthropic" {
			if got := h.Get("Anthropic-Beta"); got != "interleaved-thinking-2025-05-14,"+anthropicFastModeBeta {
				t.Errorf("Anthropic-Beta = %q", got)
			}
		} else if h.Get("Anthropic-Beta") != "" {
			t.Error("non-Anthropic route sent Anthropic-Beta")
		}
	}
}
