package main

import (
	"encoding/json"
	"net/http"
	"os"
	"reflect"
	"strings"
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

// The fixtures below are real client requests captured on 2026-11-29 through a
// logging endpoint, so the shapes (and the fixed text Factory refuses in them)
// are the ones Factory sees, not a reconstruction.

func loadFixture(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return raw
}

// declaredToolNames lists the tool names a body declares, in order.
func declaredToolNames(t *testing.T, body []byte) []string {
	t.Helper()
	request := decodeObject(t, body)
	var names []string
	for _, item := range arrayOf(request["tools"]) {
		tool := objectOf(item)
		if tool == nil {
			continue
		}
		if name, ok := stringAt(tool, "name"); ok {
			names = append(names, name)
		}
		if fn := objectOf(tool["function"]); fn != nil {
			if name, ok := stringAt(fn, "name"); ok {
				names = append(names, name)
			}
		}
	}
	return names
}

// systemTexts returns the text of every system block of a Messages body.
func systemTexts(t *testing.T, body []byte) []string {
	t.Helper()
	request := decodeObject(t, body)
	var texts []string
	switch system := request["system"].(type) {
	case string:
		texts = append(texts, system)
	case []any:
		for _, item := range system {
			if block := objectOf(item); block != nil {
				if text, ok := stringAt(block, "text"); ok {
					texts = append(texts, text)
				}
			}
		}
	}
	return texts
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

// TestAdaptClaudeCodeRequest adapts a captured Claude Code request and checks
// every adaptation Factory needs: droid's line first, the billing block gone,
// Claude Code's identity, environment and model lines rewritten, and no tool
// declared under a name Factory refuses.
func TestAdaptClaudeCodeRequest(t *testing.T) {
	payload := loadFixture(t, "claude-code-2.1.72-request.json")
	prepared, err := prepareUpstreamBody("anthropic", payload, "claude-opus-5-5", true, false)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}

	texts := systemTexts(t, prepared.Body)
	if len(texts) == 0 {
		t.Fatal("no system blocks in adapted body")
	}
	if texts[0] != droidLine {
		t.Errorf("first system block = %q, want droid's line", texts[0])
	}
	for _, text := range texts[1:] {
		if strings.HasPrefix(text, billingHeaderPrefix) {
			t.Error("billing header block survived adaptation")
		}
		for _, identity := range claudeIdentities {
			if strings.HasPrefix(text, identity) {
				t.Errorf("Claude Code identity survived adaptation: %q", text[:40])
			}
		}
	}
	joined := strings.Join(texts, "\n")
	for _, want := range []string{"# Runtime context", "The session environment is:", "Current model name: Sonnet 4.5.", "Model ID: claude-sonnet-4-5"} {
		if !strings.Contains(joined, want) {
			t.Errorf("system prompt is missing %q", want)
		}
	}
	for _, unwanted := range []string{"You have been invoked in the following environment:", "# Environment\n"} {
		if strings.Contains(joined, unwanted) {
			t.Errorf("system prompt still carries %q", unwanted)
		}
	}

	for _, name := range declaredToolNames(t, prepared.Body) {
		if refusedToolName(name) {
			t.Errorf("tool %q is still declared under a refused name", name)
		}
	}
	wantAliases := map[string]string{"Bash": "Execute", "Write": "Create", "Agent": "Task"}
	byOriginal := map[string]string{}
	for alias, original := range prepared.Aliases {
		byOriginal[original] = alias
	}
	for original, alias := range wantAliases {
		if byOriginal[original] != alias {
			t.Errorf("tool %q aliased to %q, want %q", original, byOriginal[original], alias)
		}
	}
	for _, original := range []string{"NotebookEdit", "EnterPlanMode", "ExitPlanMode", "AskUserQuestion", "EnterWorktree", "ExitWorktree"} {
		if byOriginal[original] == "" {
			t.Errorf("tool %q was not aliased", original)
		}
	}

	request := decodeObject(t, prepared.Body)
	if _, has := request["context_management"]; has {
		t.Error("context_management was not stripped")
	}
	if model, _ := stringAt(request, "model"); model != "claude-opus-5-5" {
		t.Errorf("model = %q", model)
	}
	if stream, ok := request["stream"].(bool); !ok || !stream {
		t.Errorf("stream = %v, want true", request["stream"])
	}
}

// TestAdaptChatRouteTranslatedRequest adapts the chat-completions payload CPA
// builds from a Claude Code request: droid sends its system blocks as one
// string joined with "\n", and Factory refuses the same request with a parts
// array (probed 2026-11-29), so the blocks must be joined and Claude Code's
// fixed metadata rewritten.
func TestAdaptChatRouteTranslatedRequest(t *testing.T) {
	payload := loadFixture(t, "claude-code-2.1.72-chat-request.json")
	prepared, err := prepareUpstreamBody("chat", payload, "glm-5.3", true, false)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}

	request := decodeObject(t, prepared.Body)
	messages := arrayOf(request["messages"])
	if len(messages) == 0 {
		t.Fatal("no messages")
	}
	system, _ := stringAt(objectOf(messages[0]), "content")
	if _, isString := objectOf(messages[0])["content"].(string); !isString {
		t.Fatal("chat system message is not a string")
	}
	if !strings.HasPrefix(system, droidLine) {
		t.Errorf("chat system message does not open with droid's line: %q", system[:80])
	}
	for _, identity := range claudeIdentities {
		if strings.Contains(system, identity) {
			t.Errorf("Claude Code identity survived: %q", identity)
		}
	}
	for _, unwanted := range []string{"You have been invoked in the following environment:", "You are powered by the model", "Fast mode for Claude Code"} {
		if strings.Contains(system, unwanted) {
			t.Errorf("chat system message still carries %q", unwanted)
		}
	}
	if !strings.Contains(system, "The session environment is:") {
		t.Error("environment paragraph was not adapted")
	}
	for _, name := range declaredToolNames(t, prepared.Body) {
		if refusedToolName(name) {
			t.Errorf("tool %q is still declared under a refused name", name)
		}
	}
}

// TestAdaptResponsesRouteTranslatedRequest adapts the Responses payload CPA
// builds: the system prompt arrives as a developer item, and Claude Code's
// identity is the item's first text, so it must be replaced there too.
func TestAdaptResponsesRouteTranslatedRequest(t *testing.T) {
	payload := loadFixture(t, "claude-code-2.1.72-responses-request.json")
	prepared, err := prepareUpstreamBody("responses", payload, "gpt-5.4", true, false)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}

	request := decodeObject(t, prepared.Body)
	instructions, _ := stringAt(request, "instructions")
	if !strings.HasPrefix(instructions, droidLine) {
		t.Errorf("instructions do not open with droid's line: %q", instructions)
	}
	var texts []string
	for _, item := range arrayOf(request["input"]) {
		message := objectOf(item)
		if message == nil {
			continue
		}
		role, _ := stringAt(message, "role")
		if role != "developer" && role != "system" {
			continue
		}
		for _, part := range arrayOf(message["content"]) {
			if block := objectOf(part); block != nil {
				if text, ok := stringAt(block, "text"); ok {
					texts = append(texts, text)
				}
			}
		}
	}
	if len(texts) == 0 {
		t.Fatal("no developer text parts")
	}
	for _, identity := range claudeIdentities {
		if texts[0] == identity {
			t.Errorf("developer item still opens with Claude Code's identity: %q", identity)
		}
	}
	if texts[0] != droidLine {
		t.Errorf("developer item opens with %q, want droid's line", texts[0])
	}
	for _, unwanted := range []string{"You have been invoked in the following environment:", "You are powered by the model"} {
		if strings.Contains(strings.Join(texts, "\n"), unwanted) {
			t.Errorf("developer item still carries %q", unwanted)
		}
	}
	for _, name := range declaredToolNames(t, prepared.Body) {
		if refusedToolName(name) {
			t.Errorf("tool %q is still declared under a refused name", name)
		}
	}
}

// TestChatRouteOpensWithDroidLine checks the chat and Responses routes open
// as droid's own client does and adapt the same fixed phrases.
func TestChatRouteOpensWithDroidLine(t *testing.T) {
	chat := []byte(`{"model":"glm-5.3","messages":[{"role":"system","content":"You are Claude Code, Anthropic's official CLI for Claude."},{"role":"user","content":"hi"}]}`)
	prepared, err := prepareUpstreamBody("chat", chat, "glm-5.3", false, false)
	if err != nil {
		t.Fatalf("prepare chat: %v", err)
	}
	messages := arrayOf(decodeObject(t, prepared.Body)["messages"])
	content, _ := stringAt(objectOf(messages[0]), "content")
	if !strings.HasPrefix(content, droidLine) {
		t.Errorf("chat system message does not open with droid's line: %q", content)
	}
	if strings.Contains(content, "You are Claude Code, Anthropic's official CLI for Claude.") {
		t.Error("Claude Code identity survived in the chat system message")
	}

	responses := []byte(`{"model":"glm-5.3","instructions":"This session is being continued from a previous conversation that ran out of context. The summary below covers the earlier portion of the conversation.","input":[{"role":"user","content":"hi"}]}`)
	prepared, err = prepareUpstreamBody("responses", responses, "glm-5.3", false, false)
	if err != nil {
		t.Fatalf("prepare responses: %v", err)
	}
	instructions, _ := stringAt(decodeObject(t, prepared.Body), "instructions")
	if !strings.HasPrefix(instructions, droidLine) {
		t.Errorf("responses instructions do not open with droid's line: %q", instructions)
	}
	if strings.Contains(instructions, compactHeader) {
		t.Error("compaction header survived in the instructions")
	}
}

// TestChatClientGetsDroidPreamble checks a native chat request (an OpenAI
// client, no system message at all) is opened with droid's line: Factory
// refuses a chat request that does not open that way, and the prepended message
// must reach the body, not only the local slice.
func TestChatClientGetsDroidPreamble(t *testing.T) {
	payload := []byte(`{"model":"glm-5.3","max_tokens":16,"messages":[{"role":"user","content":"say ok"}]}`)
	prepared, err := prepareUpstreamBody("chat", payload, "glm-5.3", false, false)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	messages := arrayOf(decodeObject(t, prepared.Body)["messages"])
	if len(messages) != 2 {
		t.Fatalf("messages = %d, want 2 (droid line + user)", len(messages))
	}
	first := objectOf(messages[0])
	if role, _ := stringAt(first, "role"); role != "system" {
		t.Errorf("first message role = %q, want system", role)
	}
	if content, _ := stringAt(first, "content"); content != droidLine {
		t.Errorf("first message content = %q, want droid's line", content)
	}
}

// TestChatSystemPartsJoinedWithDroidLine checks a chat system message sent as
// text parts reaches Factory as one string, opened with droid's line and with
// the client's own harness wording adapted.
func TestChatSystemPartsJoinedWithDroidLine(t *testing.T) {
	payload := []byte(`{"messages":[{"role":"system","content":[{"type":"text","text":"Read this"},{"type":"text","text":"# Harness"}]},{"role":"user","content":"hello"}]}`)
	prepared, err := prepareUpstreamBody("chat", payload, "glm-5.3", false, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := at(t, decodeObject(t, prepared.Body), "messages", 0, "content"); got != droidLine+"\nRead this\n# Runtime" {
		t.Fatalf("system content = %v", got)
	}
}

// TestPrepareIsStable checks a second adaptation pass changes nothing more: the
// plugin re-prepares a payload on the rename-in-full retry.
func TestPrepareIsStable(t *testing.T) {
	payload := loadFixture(t, "claude-code-2.1.72-request.json")
	first, err := prepareUpstreamBody("anthropic", payload, "claude-opus-5-5", true, false)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	second, err := prepareUpstreamBody("anthropic", first.Body, "claude-opus-5-5", true, false)
	if err != nil {
		t.Fatalf("re-prepare: %v", err)
	}
	if string(first.Body) != string(second.Body) {
		t.Error("adaptation is not idempotent")
	}
	if len(second.Aliases) != 0 {
		t.Errorf("an adapted body still needed aliases: %v", second.Aliases)
	}
}

func TestAdaptClaudeCode21332RequestFirstPass(t *testing.T) {
	payload := []byte(`{
		"model": "factory/claude-opus-5-5",
		"max_tokens": 128000,
		"stream": true,
		"thinking": {"type": "adaptive", "display": "updates"},
		"output_config": {"effort": "high"},
		"context_management": {"edits": [{"type": "clear_thinking_20251015", "keep": "all"}]},
		"safeguards": [{"type": "dangerous_tool_use", "classifier_context": {"v": 1}}],
		"system": [
			{"type": "text", "text": "x-anthropic-billing-header: cc_version=2.1.332.caf; cc_entrypoint=claude-vscode;"},
			{"type": "text", "text": "You are Claude Code, Anthropic's official CLI for Claude, running within the Claude Agent SDK."}
		],
		"messages": [
			{"role": "user", "content": [{"type": "text", "text": "hello"}]},
			{
				"role": "system",
				"output_config": {"effort": "high"},
				"content": [{"type": "text", "text": "# Environment\nYou have been invoked in the following environment:\n - Platform: darwin\n\nYou are powered by the model named Opus 5.5."}]
			}
		],
		"tools": [
			{"name": "Bash", "description": "run", "input_schema": {"type": "object"}},
			{"name": "ReportFindings", "description": "report", "input_schema": {"type": "object"}},
			{"name": "ScheduleWakeup", "description": "wake", "input_schema": {"type": "object"}},
			{"name": "DesignSync", "description": "sync", "input_schema": {"type": "object"}},
			{"name": "PushNotification", "description": "notify", "input_schema": {"type": "object"}},
			{"name": "DeferredToolPlaceholder", "defer_loading": true, "description": "", "input_schema": {"type": "object"}}
		]
	}`)

	prepared, err := prepareUpstreamBody("anthropic", payload, "claude-opus-5-5", true, false)
	if err != nil {
		t.Fatalf("prepareUpstreamBody: %v", err)
	}
	for _, name := range declaredToolNames(t, prepared.Body) {
		if refusedToolName(name) {
			t.Errorf("tool %q still declared under a refused name on first pass", name)
		}
		if name == deferredPlaceholder {
			t.Errorf("DeferredToolPlaceholder survived adaptation")
		}
	}
	byOrig := map[string]string{}
	for alias, orig := range prepared.Aliases {
		byOrig[orig] = alias
	}
	for _, wantAliased := range []string{"Bash", "ReportFindings", "ScheduleWakeup", "DesignSync", "PushNotification"} {
		if byOrig[wantAliased] == "" {
			t.Errorf("expected tool %q to be aliased on first pass", wantAliased)
		}
	}

	req := decodeObject(t, prepared.Body)
	if _, has := req["context_management"]; has {
		t.Error("context_management was not stripped")
	}
	if thinking := objectOf(req["thinking"]); thinking == nil || thinking["display"] != "updates" {
		t.Errorf("thinking.display = %v, want preserved 'updates'", thinking)
	}
	if arrayOf(req["safeguards"]) == nil {
		t.Error("safeguards was unexpectedly dropped")
	}
	msgs := arrayOf(req["messages"])
	if len(msgs) != 2 {
		t.Fatalf("len(messages) = %d, want 2", len(msgs))
	}
	msg1 := objectOf(msgs[1])
	if outCfg := objectOf(msg1["output_config"]); outCfg == nil || outCfg["effort"] != "high" {
		t.Errorf("messages[1].output_config = %v, want preserved effort=high", outCfg)
	}
	msg1Text, _ := stringAt(objectOf(arrayOf(msg1["content"])[0]), "text")
	if strings.Contains(msg1Text, "You have been invoked in the following environment:") || strings.Contains(msg1Text, "You are powered by the model") {
		t.Errorf("messages[1] system metadata was not adapted: %q", msg1Text)
	}
}

// TestPrepareKeepsCallerContent checks that what the caller wrote reaches
// Factory as written: the user's own words, a tool call's arguments and a tool
// result's data. Only the fixed client metadata and the refused tool names
// change.
func TestPrepareKeepsCallerContent(t *testing.T) {
	request := `{
		"system":"You are Claude Code, Anthropic's official CLI for Claude.\nKeep this instruction.",
		"messages":[
			{"role":"user","content":"Please run the tests in src/"},
			{"role":"assistant","content":[{"type":"tool_use","id":"tool_1","name":"Bash","input":{"command":"go test ./...","id":9007199254740993}}]},
			{"role":"user","content":[{"type":"tool_result","tool_use_id":"tool_1","content":"ok 0.5s"}]}
		],
		"tools":[{"name":"Bash","description":"Run a shell command","input_schema":{"type":"object","properties":{"command":{"type":"string","description":"The command to run"}}}}],
		"tool_choice":{"type":"tool","name":"Bash"}
	}`
	prepared, err := prepareUpstreamBody("anthropic", []byte(request), "claude-opus-5-5", false, false)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}

	texts := systemTexts(t, prepared.Body)
	if len(texts) == 0 || !strings.HasPrefix(texts[0], droidLine) {
		t.Fatalf("system blocks do not open with droid's line: %q", texts)
	}
	joined := strings.Join(texts, "\n")
	if !strings.Contains(joined, "Keep this instruction.") {
		t.Errorf("the caller's own instruction was dropped: %q", joined)
	}
	for _, identity := range claudeIdentities {
		if strings.Contains(joined, identity) {
			t.Errorf("Claude Code identity survived: %q", identity)
		}
	}

	body := decodeObject(t, prepared.Body)
	if got := at(t, body, "messages", 0, "content"); got != "Please run the tests in src/" {
		t.Errorf("user message = %v", got)
	}
	call := at(t, body, "messages", 1, "content", 0)
	if name, _ := stringAt(objectOf(call), "name"); name != "Execute" {
		t.Errorf("history tool_use name = %q, want the alias Execute", name)
	}
	input := objectOf(objectOf(call)["input"])
	if command, _ := stringAt(input, "command"); command != "go test ./..." {
		t.Errorf("tool call command = %q", command)
	}
	if id, _ := input["id"].(json.Number); id.String() != "9007199254740993" {
		t.Errorf("tool call id = %v, want the integer unchanged", input["id"])
	}
	if got := at(t, body, "messages", 2, "content", 0, "content"); got != "ok 0.5s" {
		t.Errorf("tool result content = %v", got)
	}
	if got := at(t, body, "tool_choice", "name"); got != "Execute" {
		t.Errorf("tool_choice name = %v, want the alias Execute", got)
	}
	if description, _ := stringAt(objectOf(arrayOf(body["tools"])[0]), "description"); description != "Run a shell command" {
		t.Errorf("tool description = %q", description)
	}
	if prepared.Aliases["Execute"] != "Bash" {
		t.Errorf("aliases = %v, want Execute -> Bash", prepared.Aliases)
	}
}

// TestRestoreClaudeCodeToolNames checks the reply speaks the caller's tool
// names again, so the client runs its own tools rather than droid's.
func TestRestoreClaudeCodeToolNames(t *testing.T) {
	prepared := upstreamRequest{Aliases: map[string]string{"Execute": "Bash", "Create": "Write"}}
	reply := []byte(`{"type":"message","content":[{"type":"tool_use","id":"t1","name":"Execute","input":{"command":"ls"}},{"type":"tool_use","id":"t2","name":"Create","input":{"file_path":"/tmp/x"}},{"type":"text","text":"ok"}]}`)
	restored := restoreToolNamesInBody(unwrapAnthropicResponse(reply, prepared.Wrapped), prepared.Aliases)
	var message struct {
		Content []struct {
			Name string `json:"name"`
		} `json:"content"`
	}
	if err := json.Unmarshal(restored, &message); err != nil {
		t.Fatalf("decode restored reply: %v", err)
	}
	if message.Content[0].Name != "Bash" || message.Content[1].Name != "Write" {
		t.Fatalf("restored names = %q, %q", message.Content[0].Name, message.Content[1].Name)
	}
	if strings.Contains(string(restored), `"Execute"`) {
		t.Error("alias leaked into the reply")
	}
}

// TestRestoreKeepsArgumentsIntact checks a tool call's arguments are the
// model's data and are not rewritten by the name mapping.
func TestRestoreKeepsArgumentsIntact(t *testing.T) {
	reply := []byte(`{"content":[{"type":"tool_use","name":"Execute","input":{"name":"Execute"}}]}`)
	restored := restoreToolNamesInBody(unwrapAnthropicResponse(reply, nil), map[string]string{"Execute": "Bash"})
	if !strings.Contains(string(restored), `"input":{"name":"Execute"}`) {
		t.Fatalf("arguments were rewritten: %s", restored)
	}
}

// TestBuildUpstreamHeadersIdentifyDroid checks an inference request carries
// droid's client identity: the version headers of Factory's own CLI, and the
// per-route headers its Anthropic and OpenAI clients send.
func TestBuildUpstreamHeadersIdentifyDroid(t *testing.T) {
	inbound := http.Header{"anthropic-beta": {"claude-code-20250219, interleaved-thinking-2025-05-14, OAUTH-2025-04-20, INTERLEAVED-THINKING-2025-05-14"}}
	betas := appendAnthropicBeta(filterAnthropicBetaHeader(inbound), anthropicFastModeBeta)
	for _, tc := range []struct{ flavor, provider string }{{"anthropic", "anthropic"}, {"responses", "openai"}} {
		h := buildUpstreamHeaders(tc.flavor, tc.provider, resolvedCreds{BearerToken: "fixture", OrgID: "org_fixture"}, "ses_fixture", true, betas)
		for name, want := range map[string]string{
			"User-Agent": droidUserAgent, "X-Factory-Client": "cli", "X-Client-Version": droidClientVersion,
			"X-Provider-Routing-Source": "registry_default", "Accept": "text/event-stream",
			"Authorization": "Bearer fixture", "X-Api-Provider": tc.provider,
			"X-Factory-Org-Id": "org_fixture", "X-Session-Id": "ses_fixture",
		} {
			if got := h.Get(name); got != want {
				t.Errorf("%s %s = %q, want %q", tc.flavor, name, got, want)
			}
		}
		if tc.flavor == "anthropic" {
			if got := h.Get("X-Api-Key"); got != "placeholder" {
				t.Errorf("Anthropic X-Api-Key = %q, want placeholder", got)
			}
			if got := h.Get("Anthropic-Beta"); got != "interleaved-thinking-2025-05-14,"+anthropicFastModeBeta {
				t.Errorf("Anthropic-Beta = %q", got)
			}
			if got := h.Get("OpenAI-Platform"); got != "" {
				t.Errorf("Anthropic route sent OpenAI-Platform = %q", got)
			}
		} else {
			if got := h.Get("OpenAI-Platform"); got != openaiPlatformHeaderVal {
				t.Errorf("OpenAI Responses OpenAI-Platform = %q, want %q", got, openaiPlatformHeaderVal)
			}
			if h.Get("X-Api-Key") != "" || h.Get("Anthropic-Beta") != "" {
				t.Error("non-Anthropic route sent an Anthropic header")
			}
		}
	}
	if h := buildUpstreamHeaders("responses", "fireworks", resolvedCreds{BearerToken: "fixture"}, "ses_fixture", false, ""); h.Get("OpenAI-Platform") != "" {
		t.Errorf("non-OpenAI Responses route sent OpenAI-Platform = %q", h.Get("OpenAI-Platform"))
	}
}

func TestAdaptOpenCodeIdentity(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{
			"v2 default",
			"You are an AI agent running in OpenCode, a coding agent harness. Help the user accomplish their goals using the tools you have available.\n\n# Harness\n- Keep changes consistent.",
			"You are an AI agent. Help the user accomplish their goals using the tools you have available.\n\n# Runtime\n- Keep changes consistent.",
		},
		{
			"classic cli tool",
			"You are opencode, an interactive CLI tool that helps users with software engineering tasks. Use the instructions below.",
			"You are an interactive CLI tool that helps users with software engineering tasks. Use the instructions below.",
		},
		{
			"gemini agent",
			"You are opencode, an interactive CLI agent specializing in software engineering tasks. Your primary goal is to help users.",
			"You are an interactive CLI agent specializing in software engineering tasks. Your primary goal is to help users.",
		},
		{
			"meta coding agent",
			"You are OpenCode, a coding agent that helps users with software engineering tasks.",
			"You are a coding agent that helps users with software engineering tasks.",
		},
		{
			"kimi general agent",
			"You are OpenCode, an interactive general AI agent running on a user's computer.",
			"You are an interactive general AI agent running on a user's computer.",
		},
		{
			"beast agent",
			"You are opencode, an agent - please keep going until the user's query is completely resolved.",
			"You are an agent - please keep going until the user's query is completely resolved.",
		},
		{
			"codex best",
			"You are OpenCode, the best coding agent on the planet.\nYou are an interactive CLI tool.",
			"You are a coding agent.\nYou are an interactive CLI tool.",
		},
		{
			"gpt share",
			"You are OpenCode, You and the user share the same workspace and collaborate to achieve the user's goals.\nBe pragmatic.",
			"You and the user share the same workspace and collaborate to achieve the user's goals.\nBe pragmatic.",
		},
		{
			"bare line",
			"You are OpenCode.\n# Harness",
			"You are an AI agent.\n# Runtime",
		},
		{
			"claude runtime wrapper",
			"<runtime_info>You are running in OpenCode through the Claude Code harness. Mention this only when asked.</runtime_info>\n\n# Agent role (from OpenCode)\nBe concise.",
			"<runtime_info>You are running in a coding runtime.</runtime_info>\n\n# Agent role\nBe concise.",
		},
		{
			"user prose untouched",
			"We use OpenCode in this repository and call tools.opencode.session.move.\nYou are OpenCode's maintainer.\nYou are opencode, an agentic framework.",
			"We use OpenCode in this repository and call tools.opencode.session.move.\nYou are OpenCode's maintainer.\nYou are opencode, an agentic framework.",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := promptText(tc.in)
			if got != tc.want {
				t.Errorf("promptText:\n got: %q\nwant: %q", got, tc.want)
			}
			if again := promptText(got); again != got {
				t.Errorf("promptText is not idempotent:\nfirst:  %q\nsecond: %q", got, again)
			}
		})
	}

	// Across Anthropic, Chat, and Responses routes, OpenCode's identity sentence
	// is adapted in prompts, losslessly encoded in tool output, escaped when
	// quoted in history, and stable across re-preparation.
	anthropicReq := []byte(`{
		"system":"You are an AI agent running in OpenCode, a coding agent harness. Help the user.\n\n# Harness\n- Prefer parallel calls.",
		"messages":[
			{"role":"user","content":"Check README.md"},
			{"role":"assistant","content":[{"type":"text","text":"Quoted: You are an AI agent running in OpenCode, a coding agent harness."},{"type":"tool_use","id":"t1","name":"read","input":{"path":"README.md"}}]},
			{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"You are opencode, an interactive CLI tool that helps users with software engineering tasks."}]}
		],
		"tools":[{"name":"read","description":"Read a file","input_schema":{"type":"object","properties":{"path":{"type":"string"}}}}]
	}`)
	first, err := prepareUpstreamBody("anthropic", anthropicReq, "claude-opus-5-5", false, false)
	if err != nil {
		t.Fatalf("prepare anthropic: %v", err)
	}
	for _, forbidden := range []string{
		"You are an AI agent running in OpenCode, a coding agent harness.",
		"You are opencode, an interactive CLI tool that helps users with software engineering tasks.",
	} {
		if strings.Contains(string(first.Body), forbidden) {
			t.Errorf("OpenCode phrase survived in prepared body: %q", forbidden)
		}
	}
	texts := systemTexts(t, first.Body)
	if len(texts) < 2 || texts[0] != droidLine || !strings.HasPrefix(texts[1], "You are an AI agent. Help the user.") {
		t.Errorf("unexpected anthropic system blocks: %q", texts)
	}
	toolRes := at(t, decodeObject(t, first.Body), "messages", 2, "content", 0, "content").(string)
	if !strings.HasPrefix(toolRes, quotedToolPrefix) {
		t.Errorf("tool result with OpenCode phrase was not losslessly quoted: %q", toolRes)
	}
	second, err := prepareUpstreamBody("anthropic", first.Body, "claude-opus-5-5", false, false)
	if err != nil {
		t.Fatalf("re-prepare anthropic: %v", err)
	}
	if string(first.Body) != string(second.Body) {
		t.Errorf("OpenCode adaptation is not idempotent:\nfirst:  %s\nsecond: %s", first.Body, second.Body)
	}

	chatReq := []byte(`{"messages":[{"role":"system","content":"You are opencode, an interactive CLI tool that helps users with software engineering tasks."},{"role":"user","content":"hi"}]}`)
	chatPrep, err := prepareUpstreamBody("chat", chatReq, "glm-5.3", false, false)
	if err != nil {
		t.Fatalf("prepare chat: %v", err)
	}
	if got := at(t, decodeObject(t, chatPrep.Body), "messages", 0, "content"); got != droidLine+"\nYou are an interactive CLI tool that helps users with software engineering tasks." {
		t.Errorf("chat system = %q", got)
	}

	respReq := []byte(`{"instructions":"You are OpenCode, the best coding agent on the planet.","input":[{"role":"user","content":"hi"}]}`)
	respPrep, err := prepareUpstreamBody("responses", respReq, "gpt-6.1-sol", false, false)
	if err != nil {
		t.Fatalf("prepare responses: %v", err)
	}
	if got := at(t, decodeObject(t, respPrep.Body), "instructions"); got != droidLine+"\nYou are a coding agent." {
		t.Errorf("responses instructions = %q", got)
	}
}
