package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// aliasBody runs the request aliasing over a raw body and returns the encoded
// result with the aliases to restore in the reply.
func aliasBody(t *testing.T, raw string, every bool) (string, map[string]string) {
	t.Helper()
	request := decodeObject(t, []byte(raw))
	aliases := aliasToolNamesInRequest(request, every)
	out, err := encodeJSON(request)
	if err != nil {
		t.Fatalf("encodeJSON: %v", err)
	}
	return string(out), aliases
}

// toolNameAt walks a decoded body and returns the name of the nth tool.
func toolNameAt(t *testing.T, raw string, index int) string {
	t.Helper()
	tools := arrayOf(decodeObject(t, []byte(raw))["tools"])
	if index >= len(tools) {
		t.Fatalf("tool %d missing from %s", index, raw)
	}
	name, _ := stringAt(objectOf(tools[index]), "name")
	return name
}

func TestRefusedToolName(t *testing.T) {
	cases := []struct {
		name string
		want bool
	}{
		{"Bash", true},
		{"bash", true},
		{"BASH", false}, // matched case-sensitively
		{"_read", true},
		{"__read", true},
		{"___Bash", true},
		{"omp_read", false},
		{"advisor", true},
		{"ADVISOR", false}, // taken, not refused
		{"TaskCreate", true},
		{"read_file", true},
		{"StrReplace", true},
		{"ReportFindings", true},
		{"ScheduleWakeup", true},
		{"DesignSync", true},
		{"PushNotification", true},
		{"_", false},
		{"", false},
		{"MyTool", false},
	}
	for _, c := range cases {
		if got := refusedToolName(c.name); got != c.want {
			t.Errorf("refusedToolName(%q) = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestSaltShape(t *testing.T) {
	if toolNameSaltSeed == "" {
		t.Fatal("no process salt")
	}
	// The suffix is fixed for the process, so a conversation reads one name.
	if a, b := saltedName("TaskCreate"), saltedName("TaskCreate"); a != b {
		t.Errorf("saltedName is not stable: %q vs %q", a, b)
	}
	// The suffix is FNV-1a of the salt and the name, as four hex digits.
	alias := saltedName("TaskCreate")
	parts := strings.SplitN(alias, "_", 2)
	if len(parts) != 2 || len(parts[1]) != 4 {
		t.Fatalf("saltedName(%q) = %q, want a four-digit suffix", "TaskCreate", alias)
	}
	for _, c := range parts[1] {
		if !strings.ContainsRune("0123456789abcdef", c) {
			t.Errorf("saltedName(%q) = %q, want a hex suffix", "TaskCreate", alias)
		}
	}
}

// TestSaltedNameHidesPrefix checks the property the salt exists for: an alias
// never begins with the declared name nor with a refused one, since Factory
// matches some names as a prefix (advisor was refused like advisor_tool).
func TestSaltedNameHidesPrefix(t *testing.T) {
	for _, name := range []string{"advisor", "Bash", "TaskCreate", "read_file", "StrReplace", "MyTool"} {
		alias := saltedName(name)
		if strings.HasPrefix(alias, name) {
			t.Errorf("saltedName(%q) = %q begins with the declared name", name, alias)
		}
		if beginsRefusedName(alias) {
			t.Errorf("saltedName(%q) = %q begins with a refused name", name, alias)
		}
	}
	// A name with no small letters goes in title case.
	alias := saltedName("ADVISOR")
	if !strings.HasPrefix(alias, "Advisor_") {
		t.Errorf("saltedName(%q) = %q, want the title-case form", "ADVISOR", alias)
	}
	if strings.HasPrefix(alias, "ADVISOR") {
		t.Errorf("saltedName(%q) = %q begins with the declared name", "ADVISOR", alias)
	}
}

func TestAliasToolNamesNothingToRename(t *testing.T) {
	out, aliases := aliasBody(t, `{"tools":[{"name":"MyTool","input_schema":{"type":"object"}}],"messages":[]}`, false)
	if len(aliases) != 0 {
		t.Errorf("aliases = %v, want none", aliases)
	}
	if got := toolNameAt(t, out, 0); got != "MyTool" {
		t.Errorf("declared name = %q, want MyTool", got)
	}
}

func TestAliasToolNamesDroidNames(t *testing.T) {
	cases := []struct{ declared, want, original string }{
		{"Bash", "Execute", "Bash"},
		{"bash_tool", "Execute", "bash_tool"},
		{"Write", "Create", "Write"},
		{"agent", "Task", "agent"},
		{"_read", "Read", "_read"}, // a refused name behind underscores
		{"web_search", "WebSearch", "web_search"},
		{"read_file", "Read", "read_file"},
	}
	for _, c := range cases {
		out, aliases := aliasBody(t, fmt.Sprintf(`{"tools":[{"name":%q,"input_schema":{"type":"object"}}]}`, c.declared), false)
		if got := toolNameAt(t, out, 0); got != c.want {
			t.Errorf("declared %q went out as %q, want %q", c.declared, got, c.want)
		}
		if aliases[c.want] != c.original {
			t.Errorf("declared %q: aliases = %v, want %q -> %q", c.declared, aliases, c.want, c.original)
		}
	}
}

func TestAliasToolNamesSaltedWhenDroidNameTaken(t *testing.T) {
	out, aliases := aliasBody(t, `{"tools":[{"name":"Bash"},{"name":"Execute"}]}`, false)
	salted := saltedName("Bash")
	if got := toolNameAt(t, out, 0); got != salted {
		t.Errorf("Bash went out as %q, want the salted %q", got, salted)
	}
	if aliases[salted] != "Bash" {
		t.Errorf("aliases = %v, want %q -> Bash", aliases, salted)
	}
	if got := toolNameAt(t, out, 1); got != "Execute" {
		t.Errorf("the taken name Execute was renamed to %q", got)
	}
}

// TestAliasToolNamesGrowth checks the loop that grows an alias with underscores
// while the request already declares it.
func TestAliasToolNamesGrowth(t *testing.T) {
	salted := saltedName("TaskCreate")
	out, aliases := aliasBody(t, fmt.Sprintf(`{"tools":[{"name":"TaskCreate"},{"name":%q}]}`, salted), false)
	alias := salted + "_"
	if got := toolNameAt(t, out, 0); got != alias {
		t.Errorf("TaskCreate went out as %q, want %q", got, alias)
	}
	if aliases[alias] != "TaskCreate" {
		t.Errorf("aliases = %v, want %q -> TaskCreate", aliases, alias)
	}
	if got := toolNameAt(t, out, 1); got != salted {
		t.Errorf("the declared name %q was renamed to %q", salted, got)
	}
}

func TestAliasToolNamesEvery(t *testing.T) {
	out, aliases := aliasBody(t, `{"tools":[{"name":"MyTool"},{"name":"Read"},{"name":"Bash"}]}`, true)
	if got := toolNameAt(t, out, 0); got != saltedName("MyTool") {
		t.Errorf("MyTool went out as %q, want a salted name", got)
	}
	if got := toolNameAt(t, out, 1); got != "Read" {
		t.Errorf("Read went out as %q, want it kept", got)
	}
	if got := toolNameAt(t, out, 2); got != "Execute" {
		t.Errorf("Bash went out as %q, want Execute", got)
	}
	if aliases[saltedName("MyTool")] != "MyTool" {
		t.Errorf("aliases = %v, want MyTool restored", aliases)
	}
}

func TestAliasToolNamesMentions(t *testing.T) {
	out, aliases := aliasBody(t, `{
		"tools":[{"name":"Bash","description":"d","input_schema":{"type":"object"}}],
		"tool_choice":{"type":"tool","name":"Bash"},
		"messages":[
			{"role":"user","content":[{"type":"text","text":"hi"}]},
			{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"ls"}}]},
			{"role":"assistant","tool_calls":[{"id":"c1","type":"function","function":{"name":"Bash","arguments":"{}"}}]}
		],
		"input":[{"type":"function_call","name":"Bash","arguments":"{}"}],
		"contents":[{"role":"user","parts":[{"functionCall":{"name":"Bash","args":{}}},{"functionResponse":{"name":"Bash","response":{}}}]}],
		"toolConfig":{"functionCallingConfig":{"allowedFunctionNames":["Bash"]}}
	}`, false)
	if aliases["Execute"] != "Bash" {
		t.Fatalf("aliases = %v, want Execute -> Bash", aliases)
	}
	body := decodeObject(t, []byte(out))
	if name, _ := stringAt(objectOf(body["tool_choice"]), "name"); name != "Execute" {
		t.Errorf("tool_choice name = %q, want Execute", name)
	}
	messages := arrayOf(body["messages"])
	if name, _ := stringAt(objectOf(arrayOf(objectOf(messages[1])["content"])[0]), "name"); name != "Execute" {
		t.Errorf("history tool_use name = %q, want Execute", name)
	}
	call := objectOf(arrayOf(objectOf(messages[2])["tool_calls"])[0])
	if name, _ := stringAt(objectOf(call["function"]), "name"); name != "Execute" {
		t.Errorf("history tool_calls name = %q, want Execute", name)
	}
	if name, _ := stringAt(objectOf(arrayOf(body["input"])[0]), "name"); name != "Execute" {
		t.Errorf("input function_call name = %q, want Execute", name)
	}
	parts := arrayOf(objectOf(arrayOf(body["contents"])[0])["parts"])
	if name, _ := stringAt(objectOf(objectOf(parts[0])["functionCall"]), "name"); name != "Execute" {
		t.Errorf("functionCall name = %q, want Execute", name)
	}
	if name, _ := stringAt(objectOf(objectOf(parts[1])["functionResponse"]), "name"); name != "Execute" {
		t.Errorf("functionResponse name = %q, want Execute", name)
	}
	allowed := arrayOf(objectOf(objectOf(body["toolConfig"])["functionCallingConfig"])["allowedFunctionNames"])
	if name, _ := allowed[0].(string); name != "Execute" {
		t.Errorf("allowedFunctionNames = %v, want Execute", allowed)
	}
	if !strings.Contains(out, `"input":{"command":"ls"}`) {
		t.Errorf("a call's own input was rewritten: %s", out)
	}
}

func TestAliasToolNamesGeminiFunctionDeclarations(t *testing.T) {
	out, aliases := aliasBody(t, `{"tools":[{"functionDeclarations":[{"name":"run_shell"},{"name":"MyTool"}]}],"messages":[]}`, false)
	if aliases["Execute"] != "run_shell" {
		t.Errorf("aliases = %v, want Execute -> run_shell", aliases)
	}
	if !strings.Contains(out, `"name":"MyTool"`) {
		t.Errorf("MyTool was renamed: %s", out)
	}
}

func TestToolSetOf(t *testing.T) {
	cases := []struct{ raw, want string }{
		{`{"tools":[{"name":"Bash"},{"name":"Read"}]}`, "Bash\nRead"},
		{`{"tools":[{"type":"function","function":{"name":"shell"}}]}`, "shell"},
		{`{"tools":[{"functionDeclarations":[{"name":"one"},{"name":"two"}]}]}`, "one\ntwo"},
		{`{"messages":[]}`, ""},
		{`{}`, ""},
		{`not json`, ""},
		{`[]`, ""},
	}
	for _, c := range cases {
		if got := toolSetOf([]byte(c.raw)); got != c.want {
			t.Errorf("toolSetOf(%s) = %q, want %q", c.raw, got, c.want)
		}
	}
}

func TestRenameJSONNames(t *testing.T) {
	aliases := map[string]string{"Execute": "Bash", "TASKCREATE_3f9a": "TaskCreate"}
	value, err := decodeJSON([]byte(`{
		"content":[
			{"type":"tool_use","name":"Execute","input":{"name":"Execute"}},
			{"type":"tool_use","name":"TASKCREATE_3f9a","arguments":{"name":"Execute"},"args":{"name":"Execute"}},
			{"type":"text","text":"Execute"}
		]
	}`))
	if err != nil {
		t.Fatalf("decodeJSON: %v", err)
	}
	if !renameJSONNames(value, aliases) {
		t.Fatal("renameJSONNames reported no change")
	}
	content := arrayOf(objectOf(value)["content"])
	if name, _ := stringAt(objectOf(content[0]), "name"); name != "Bash" {
		t.Errorf("tool_use name = %q, want Bash", name)
	}
	// A call's arguments are the model's data: not descended into.
	if name, _ := stringAt(objectOf(objectOf(content[0])["input"]), "name"); name != "Execute" {
		t.Errorf("input.name = %q, want it untouched", name)
	}
	if name, _ := stringAt(objectOf(objectOf(content[1])["arguments"]), "name"); name != "Execute" {
		t.Errorf("arguments.name = %q, want it untouched", name)
	}
	if name, _ := stringAt(objectOf(objectOf(content[1])["args"]), "name"); name != "Execute" {
		t.Errorf("args.name = %q, want it untouched", name)
	}
	// Text that happens to hold an alias is not a name field.
	if text, _ := stringAt(objectOf(content[2]), "text"); text != "Execute" {
		t.Errorf("text = %q, want it untouched", text)
	}
	if renameJSONNames(value, nil) {
		t.Error("renameJSONNames with no aliases reported a change")
	}
}

// TestAliasNumbersPreserved guards the UseNumber path the JS keeps a tool's
// large integers on.
func TestAliasNumbersPreserved(t *testing.T) {
	out, _ := aliasBody(t, `{"tools":[{"name":"Bash","input_schema":{"type":"object","properties":{"n":{"default":9007199254740993}}}}]}`, false)
	if !strings.Contains(out, "9007199254740993") {
		t.Errorf("large integer changed: %s", out)
	}
	var probe any
	if err := json.Unmarshal([]byte(out), &probe); err != nil {
		t.Fatalf("output is not JSON: %v", err)
	}
}

// TestRefusedToolNamesRemeasured covers the names re-measured as refused on
// 2026-11-29, which magpie's list had dropped: droid has no tool for any of
// them, so each goes out salted, under a name that begins with neither the
// declared name nor a refused one.
func TestRefusedToolNamesRemeasured(t *testing.T) {
	names := []string{
		"NotebookEdit", "EnterPlanMode", "ExitPlanMode",
		"AskUserQuestion", "EnterWorktree", "ExitWorktree",
	}
	for _, name := range names {
		if !refusedToolName(name) {
			t.Errorf("refusedToolName(%q) = false, want true", name)
		}
		if alias, ok := droidNames[name]; ok {
			t.Errorf("droidNames[%q] = %q, want none", name, alias)
		}
		out, aliases := aliasBody(t, fmt.Sprintf(`{"tools":[{"name":%q}],"tool_choice":{"type":"tool","name":%q}}`, name, name), false)
		alias := saltedName(name)
		if got := toolNameAt(t, out, 0); got != alias {
			t.Errorf("%q went out as %q, want the salted %q", name, got, alias)
		}
		if aliases[alias] != name {
			t.Errorf("%q: aliases = %v, want %q -> %q", name, aliases, alias, name)
		}
		if choice, _ := stringAt(objectOf(decodeObject(t, []byte(out))["tool_choice"]), "name"); choice != alias {
			t.Errorf("%q: tool_choice name = %q, want %q", name, choice, alias)
		}
		if strings.HasPrefix(alias, name) || beginsRefusedName(alias) {
			t.Errorf("saltedName(%q) = %q begins with a declared or refused name", name, alias)
		}
	}
}

// TestStreamRestoresNamesAndUnwrapsArguments replays a captured-shaped
// Anthropic stream: a wrapped tool named by an alias goes back to the caller
// under its own name, with its arguments unwrapped into one delta before the
// block's stop.
func TestStreamRestoresNamesAndUnwrapsArguments(t *testing.T) {
	lines := []string{
		"event: message_start\n",
		`data: {"type":"message_start","message":{"id":"msg_1"}}` + "\n",
		"\n",
		"event: content_block_start\n",
		`data: {"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_1","name":"BASH_ab12","input":{}}}` + "\n",
		"\n",
		"event: content_block_delta\n",
		`data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"arguments\":{\"comm"}}` + "\n",
		"\n",
		"event: content_block_delta\n",
		`data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"and\":\"ls -la\"}}"}}` + "\n",
		"\n",
		"event: content_block_stop\n",
		`data: {"type":"content_block_stop","index":1}` + "\n",
		"\n",
		"event: message_stop\n",
		`data: {"type":"message_stop"}` + "\n",
		"\n",
	}
	schema := newSchemaStream(map[string]bool{"BASH_ab12": true})
	names := newNameStream(map[string]string{"BASH_ab12": "Bash"})
	var out strings.Builder
	for _, line := range lines {
		for _, emitted := range rewriteStreamLine(schema, names, []byte(line)) {
			out.Write(emitted)
		}
	}
	got := out.String()
	if !strings.Contains(got, `"name":"Bash"`) || strings.Contains(got, "BASH_ab12") {
		t.Errorf("stream did not restore the caller's tool name:\n%s", got)
	}
	if !strings.Contains(got, `"partial_json":"{\"command\":\"ls -la\"}"`) {
		t.Errorf("unwrapped arguments missing from:\n%s", got)
	}
	if !strings.Contains(got, `data: {"type":"content_block_stop","index":1}`) {
		t.Errorf("stop line missing from:\n%s", got)
	}
	if !strings.HasSuffix(got, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n") {
		t.Errorf("stream tail changed:\n%s", got)
	}
}

// TestStreamInitialInputUnwrapped covers a start block that already carries the
// whole wrapped input, with no deltas at all.
func TestStreamInitialInputUnwrapped(t *testing.T) {
	schema := newSchemaStream(map[string]bool{"Tool_x": true})
	var out strings.Builder
	for _, line := range []string{
		`data: {"type":"content_block_start","index":0,"content_block":{"type":"tool_use","name":"Tool_x","input":{"arguments":{"a":1}}}}` + "\n",
		`data: {"type":"content_block_stop","index":0}` + "\n",
	} {
		for _, emitted := range rewriteStreamLine(schema, nil, []byte(line)) {
			out.Write(emitted)
		}
	}
	if !strings.Contains(out.String(), `"partial_json":"{\"a\":1}"`) {
		t.Errorf("unwrapped delta missing from:\n%s", out.String())
	}
	if !strings.Contains(out.String(), `{"type":"content_block_stop","index":0}`) {
		t.Errorf("stop line missing from:\n%s", out.String())
	}
}

// TestStreamWrappedArgumentsHandedOn checks that arguments which do not arrive
// in the expected envelope are still handed on instead of dropped.
func TestStreamWrappedArgumentsHandedOn(t *testing.T) {
	cases := []struct {
		name     string
		partials []string
		want     string
	}{
		// The model sent its arguments unwrapped after all.
		{"unwrapped", []string{`{"a":`, `1}`}, `"partial_json":"{\"a\":1}"`},
		// Not JSON at all: the text itself is what the caller concatenates.
		{"broken", []string{`{"a"`, `:`}, `"partial_json":"{\"a\":"`},
	}
	for _, c := range cases {
		schema := newSchemaStream(map[string]bool{"Tool_x": true})
		var out strings.Builder
		lines := []string{`data: {"type":"content_block_start","index":0,"content_block":{"type":"tool_use","name":"Tool_x","input":{}}}` + "\n"}
		for _, partial := range c.partials {
			lines = append(lines, fmt.Sprintf(`data: {"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":%q}}`, partial)+"\n")
		}
		lines = append(lines, `data: {"type":"content_block_stop","index":0}`+"\n")
		for _, line := range lines {
			for _, emitted := range rewriteStreamLine(schema, nil, []byte(line)) {
				out.Write(emitted)
			}
		}
		if !strings.Contains(out.String(), c.want) {
			t.Errorf("%s: arguments lost from stream:\n%s", c.name, out.String())
		}
		if !strings.Contains(out.String(), `{"type":"content_block_stop","index":0}`) {
			t.Errorf("%s: stop line missing:\n%s", c.name, out.String())
		}
	}
}

// TestStreamPendingClearedOnUpstreamEnd checks an unfinished block and an
// upstream error drop the held arguments rather than unwrapping them later.
func TestStreamPendingClearedOnUpstreamEnd(t *testing.T) {
	for _, tc := range []struct{ name, line string }{
		{"message_stop", `data: {"type":"message_stop"}` + "\n"},
		{"error", `data: {"type":"error","error":{"type":"overloaded_error"}}` + "\n"},
	} {
		schema := newSchemaStream(map[string]bool{"Tool_x": true})
		schema.line([]byte(`data: {"type":"content_block_start","index":0,"content_block":{"type":"tool_use","name":"Tool_x","input":{}}}` + "\n"))
		if emitted := schema.line([]byte(tc.line)); len(emitted) != 1 || string(emitted[0]) != tc.line {
			t.Errorf("%s: line became %q, want it unchanged", tc.name, emitted)
		}
		if len(schema.pending) != 0 {
			t.Errorf("%s: pending left after the upstream ended the message", tc.name)
		}
	}
}

// TestNameStreamRestoresOpenAINames checks a chat delta and a Responses output
// item speak the caller's tool name again.
func TestNameStreamRestoresOpenAINames(t *testing.T) {
	names := newNameStream(map[string]string{"BASH_ab12": "Bash"})
	for _, line := range []string{
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"","name":"BASH_ab12"}}]},"index":0}]}` + "\n",
		`data: {"type":"response.output_item.added","item":{"type":"function_call","name":"BASH_ab12","arguments":""}}` + "\n",
	} {
		emitted := names.line([]byte(line))
		if len(emitted) != 1 || !strings.Contains(string(emitted[0]), `"name":"Bash"`) {
			t.Errorf("line %q became %q, want the caller's name", line, emitted)
		}
	}
}

func TestNameStreamPassthrough(t *testing.T) {
	names := newNameStream(map[string]string{"BASH_ab12": "Bash"})
	for _, line := range []string{
		": keep-alive\n",
		"\n",
		"event: ping\n",
		"data: [DONE]\n",
		"data: \n",
		"data: not json\n",
		`data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"BASH_ab12"}}` + "\n",
		"data: {}\r\n",
	} {
		emitted := names.line([]byte(line))
		if len(emitted) != 1 || string(emitted[0]) != line {
			t.Errorf("line %q became %q, want it unchanged", line, emitted)
		}
	}
}

func TestStreamRewritersNil(t *testing.T) {
	line := []byte("data: {}\n")
	var names *nameStream
	if emitted := names.line(line); len(emitted) != 1 || string(emitted[0]) != string(line) {
		t.Errorf("nil name stream changed a line: %q", emitted)
	}
	var schema *schemaStream
	if emitted := schema.line(line); len(emitted) != 1 || string(emitted[0]) != string(line) {
		t.Errorf("nil schema stream changed a line: %q", emitted)
	}
	if emitted := rewriteStreamLine(nil, nil, line); len(emitted) != 1 || string(emitted[0]) != string(line) {
		t.Errorf("nil rewriters changed a line: %q", emitted)
	}
}
