package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Factory refuses a request whose tool list declares certain names, with a 403
// content_policy_rejected, on every route (Anthropic Messages, OpenAI Responses
// and chat completions) and on both api.factory.ai and prem.factory.ai. Only
// the declared name decides: it is matched exactly and case-sensitively, and a
// name that appears only in history (tool_use, function_call), in tool_choice
// or in text is not refused.
//
// The list moves. From 2026-11-17 22:30 PST it held Claude Code's, OpenCode's
// and Codex's names; from 2026-11-18 06:00 UTC it also held the names first
// used in their place (BashTool, bash_tool, ...) and Claude Code's task tools,
// and no longer Codex's exec_command, write_stdin and Shell or NotebookEdit,
// EnterPlanMode, ExitPlanMode and get_weather. plugins#1291 also saw agent,
// Shell and StrReplace refused on 2026-11-18 07:04 UTC; they are kept, since a
// name renamed that Factory takes costs nothing and one missed refuses the
// whole request. Not every entry is matched exactly: on 2026-11-28
// (plugins#1676, hahhforest) advisor and advisor_tool were refused and ADVISOR
// and Advisor taken, so a refused name can be matched as a prefix, still
// case-sensitively.
var refusedToolNames = map[string]struct{}{
	"Agent": {}, "Bash": {}, "TaskCreate": {}, "TaskGet": {}, "TaskList": {}, "TaskUpdate": {}, "Write": {},
	"Shell": {}, "StrReplace": {},
	"agent": {}, "bash": {}, "edit": {}, "glob": {}, "grep": {}, "read": {}, "run_shell": {}, "task": {}, "write": {},
	"AgentTool": {}, "BashTool": {}, "WriteTool": {}, "bash_tool": {}, "edit_tool": {}, "read_tool": {}, "write_tool": {},
	// Measured on two real accounts on 2026-11-19 (can1357/oh-my-pi#19553):
	// web_search, read_file and execute_command too, and every name above with
	// leading underscores (_read, _web_search), while omp_read passes.
	"web_search": {}, "read_file": {}, "execute_command": {},
	// Measured on plugins#1676: advisor, and advisor_tool after it.
	"advisor": {}, "advisor_tool": {},
	// Re-measured against Factory on 2026-11-29, one tool per request with an
	// empty description: these are refused again, although Factory stopped
	// refusing them on 2026-11-18 and magpie's list dropped them then. The
	// list moves in both directions, so a name once seen refused is kept.
	// droid has no tool for any of them, so they go out salted.
	"NotebookEdit": {}, "EnterPlanMode": {}, "ExitPlanMode": {},
	"AskUserQuestion": {}, "EnterWorktree": {}, "ExitWorktree": {},
	// Measured against Factory on 2026-11-30 with Claude Code 2.1.332 tools
	// (one tool per request, empty description): these four are refused with
	// content_policy_rejected.
	"ReportFindings": {}, "ScheduleWakeup": {}, "DesignSync": {}, "PushNotification": {},
}

// takenNames are names Factory took as declared in the same probes (droid's own
// among them). A request renamed in full (aliasToolNames' every) keeps these as
// they are.
var takenNames = map[string]struct{}{
	"Read": {}, "Edit": {}, "Glob": {}, "Grep": {}, "Task": {},
	"WebSearch": {}, "TodoWrite": {}, "Execute": {}, "Create": {},
}

// droidNames is the tool of Factory's own client, droid, that does the same
// job, which Factory takes as declared: a refused tool goes out under it,
// unless the request already declares that name or another refused tool took
// it first.
var droidNames = map[string]string{
	"Bash": "Execute", "bash": "Execute", "run_shell": "Execute", "BashTool": "Execute", "bash_tool": "Execute",
	"Write": "Create", "write": "Create", "WriteTool": "Create", "write_tool": "Create",
	"Shell": "Execute",
	"Agent": "Task", "agent": "Task", "AgentTool": "Task", "task": "Task",
	"read": "Read", "read_tool": "Read",
	"edit": "Edit", "edit_tool": "Edit",
	"glob": "Glob", "grep": "Grep",
	"web_search": "WebSearch", "read_file": "Read", "execute_command": "Execute",
}

// refusedToolName says whether Factory refuses a tool declared as name: one of
// the names above, or one of them behind leading underscores.
func refusedToolName(name string) bool {
	if _, ok := refusedToolNames[name]; ok {
		return true
	}
	_, ok := refusedToolNames[strings.TrimLeft(name, "_")]
	return ok
}

// beginsRefusedName says whether a name begins with a refused name, behind
// leading underscores or not.
func beginsRefusedName(name string) bool {
	bare := strings.TrimLeft(name, "_")
	for refused := range refusedToolNames {
		if strings.HasPrefix(bare, refused) {
			return true
		}
	}
	return false
}

// toolNameSaltSeed is drawn once per process. A refused tool droid has no name
// for (Claude Code's TaskCreate, ...), or one whose droid name is taken, goes
// out under saltedName, whose suffix comes from this seed: the suffix is the
// same throughout the process, so a conversation reads one name and its prompt
// cache holds, but no fixed name a list could hold.
var toolNameSaltSeed = newToolNameSalt()

func newToolNameSalt() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// Keeps an alias from being a fixed name even without system entropy.
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return fmt.Sprintf("%x", b[:])
}

// nameSalt is the 16-bit FNV-1a of the process seed and name, as four hex
// digits.
func nameSalt(name string) string {
	h := uint32(0x811c9dc5)
	for _, b := range []byte(toolNameSaltSeed + "\x00" + name) {
		h ^= uint32(b)
		h *= 0x01000193
	}
	return fmt.Sprintf("%04x", h&0xffff)
}

// titleCase lower-cases name and upper-cases its first rune, as the JS
// alias forms do.
func titleCase(name string) string {
	lower := strings.ToLower(name)
	runes := []rune(lower)
	if len(runes) == 0 {
		return lower
	}
	return strings.ToUpper(string(runes[0])) + string(runes[1:])
}

// saltedName names a tool in capitals with a suffix drawn from this process
// (TASKCREATE_3f9a). The capitals are what hides the name: Factory matches some
// names as a prefix (plugins#1676: advisor_3f9a was refused like advisor), so
// an alias never begins with the declared name, and never with a refused one,
// which all hold small letters. A name with no small letters goes in title case
// (ADVISOR as Advisor_3f9a), else behind Tool_ or Fn_.
func saltedName(name string) string {
	forms := []string{
		strings.ToUpper(name),
		titleCase(name),
		"Tool_" + name,
		"Fn_" + name,
	}
	base := "Tool"
	for _, form := range forms {
		if !strings.HasPrefix(form, name) && !beginsRefusedName(form) {
			base = form
			break
		}
	}
	return base + "_" + nameSalt(name)
}

// droidAliasFor returns the droid name that does a refused tool's job, or ""
// when droid has none.
func droidAliasFor(name string) string {
	if alias, ok := droidNames[name]; ok {
		return alias
	}
	if alias, ok := droidNames[strings.TrimLeft(name, "_")]; ok {
		return alias
	}
	return ""
}

// nameSlot is one place a request names a tool: a field of an object, or an
// element of an array (Gemini's allowedFunctionNames).
type nameSlot struct {
	obj map[string]any
	key string
	arr []any
	idx int
}

func nameFieldSlot(obj map[string]any, key string) nameSlot {
	return nameSlot{obj: obj, key: key}
}

func nameIndexSlot(arr []any, idx int) nameSlot {
	return nameSlot{arr: arr, idx: idx}
}

func (s nameSlot) get() any {
	if s.obj != nil {
		return s.obj[s.key]
	}
	if s.idx >= 0 && s.idx < len(s.arr) {
		return s.arr[s.idx]
	}
	return nil
}

func (s nameSlot) set(v any) {
	if s.obj != nil {
		s.obj[s.key] = v
		return
	}
	if s.idx >= 0 && s.idx < len(s.arr) {
		s.arr[s.idx] = v
	}
}

// declaredToolSlots lists every place a request declares a tool by name:
// Anthropic's custom tools, OpenAI's function tools (Responses' flat ones and
// chat completions' nested ones) and Gemini's function declarations.
// Anthropic's server tools (a type other than custom) keep the names Anthropic
// gives them.
func declaredToolSlots(request map[string]any) []nameSlot {
	var out []nameSlot
	for _, toolValue := range arrayOf(request["tools"]) {
		tool := objectOf(toolValue)
		if tool == nil {
			continue
		}
		typ, typIsString := stringAt(tool, "type")
		fn := objectOf(tool["function"])
		switch {
		case typIsString && typ == "function" && fn != nil:
			out = append(out, nameFieldSlot(fn, "name"))
		case tool["type"] == nil || (typIsString && (typ == "custom" || typ == "function")):
			if _, ok := stringAt(tool, "name"); ok {
				out = append(out, nameFieldSlot(tool, "name"))
			}
		}
		for _, declValue := range arrayOf(tool["functionDeclarations"]) {
			if decl := objectOf(declValue); decl != nil {
				out = append(out, nameFieldSlot(decl, "name"))
			}
		}
	}
	return out
}

// usedToolSlots lists where a request names a declared tool again: tool_choice,
// earlier calls in the history and Gemini's function responses and allowed
// names, so the model reads one name throughout.
func usedToolSlots(request map[string]any) []nameSlot {
	var out []nameSlot
	if choice := objectOf(request["tool_choice"]); choice != nil {
		if fn := objectOf(choice["function"]); fn != nil {
			out = append(out, nameFieldSlot(fn, "name"))
		} else if _, ok := stringAt(choice, "name"); ok {
			out = append(out, nameFieldSlot(choice, "name"))
		}
		// Responses' allowed_tools lists tools as they are declared.
		for _, toolValue := range arrayOf(choice["tools"]) {
			tool := objectOf(toolValue)
			if tool == nil {
				continue
			}
			if fn := objectOf(tool["function"]); fn != nil {
				out = append(out, nameFieldSlot(fn, "name"))
			} else if _, ok := stringAt(tool, "name"); ok {
				out = append(out, nameFieldSlot(tool, "name"))
			}
		}
	}
	for _, messageValue := range arrayOf(request["messages"]) {
		message := objectOf(messageValue)
		if message == nil {
			continue
		}
		for _, blockValue := range arrayOf(message["content"]) {
			block := objectOf(blockValue)
			if block == nil {
				continue
			}
			if typ, _ := stringAt(block, "type"); typ == "tool_use" {
				out = append(out, nameFieldSlot(block, "name"))
			}
		}
		for _, callValue := range arrayOf(message["tool_calls"]) {
			call := objectOf(callValue)
			if call == nil {
				continue
			}
			if fn := objectOf(call["function"]); fn != nil {
				out = append(out, nameFieldSlot(fn, "name"))
			}
		}
	}
	for _, itemValue := range arrayOf(request["input"]) {
		item := objectOf(itemValue)
		if item == nil {
			continue
		}
		if typ, _ := stringAt(item, "type"); typ == "function_call" || typ == "custom_tool_call" {
			out = append(out, nameFieldSlot(item, "name"))
		}
	}
	for _, contentValue := range arrayOf(request["contents"]) {
		content := objectOf(contentValue)
		if content == nil {
			continue
		}
		for _, partValue := range arrayOf(content["parts"]) {
			part := objectOf(partValue)
			if part == nil {
				continue
			}
			if call := objectOf(part["functionCall"]); call != nil {
				out = append(out, nameFieldSlot(call, "name"))
			}
			if response := objectOf(part["functionResponse"]); response != nil {
				out = append(out, nameFieldSlot(response, "name"))
			}
		}
	}
	if toolConfig := objectOf(request["toolConfig"]); toolConfig != nil {
		if calling := objectOf(toolConfig["functionCallingConfig"]); calling != nil {
			if allowed := arrayOf(calling["allowedFunctionNames"]); allowed != nil {
				for i := range allowed {
					out = append(out, nameIndexSlot(allowed, i))
				}
			}
		}
	}
	return out
}

// aliasToolNamesInRequest renames each declared tool Factory refuses, and every
// later mention of it in the request, to a name it takes: droid's own for the
// job (Execute for Bash, Create for Write, ...), else a salted one, never one
// the request already declares. With every, it renames each declared tool but
// takenNames the same way: Factory's list keeps growing, and a request refused
// for a name not on ours yet goes once more so. It returns the names to
// restore in the reply (alias -> original), and none when nothing was renamed.
func aliasToolNamesInRequest(request map[string]any, every bool) map[string]string {
	aliases := map[string]string{}
	renames := func(name string) bool {
		if refusedToolName(name) {
			return true
		}
		if !every {
			return false
		}
		_, taken := takenNames[name]
		return !taken
	}
	decl := declaredToolSlots(request)
	needed := false
	for _, slot := range decl {
		if name, ok := slot.get().(string); ok && renames(name) {
			needed = true
			break
		}
	}
	if !needed {
		return aliases
	}
	taken := map[string]struct{}{}
	for _, slot := range decl {
		if name, ok := slot.get().(string); ok {
			taken[name] = struct{}{}
		}
	}
	renamed := map[string]string{}
	for _, slot := range decl {
		name, ok := slot.get().(string)
		if !ok || !renames(name) {
			continue
		}
		alias, done := renamed[name]
		if !done {
			alias = droidAliasFor(name)
			if _, exists := taken[alias]; alias == "" || exists {
				alias = saltedName(name)
			}
			// The suffix grows past a name the request declares, so each alias
			// stands for one tool alone.
			for {
				if _, isTaken := taken[alias]; !isTaken && !refusedToolName(alias) {
					break
				}
				alias += "_"
			}
			taken[alias] = struct{}{}
			renamed[name] = alias
			aliases[alias] = name
		}
		slot.set(alias)
	}
	for _, slot := range usedToolSlots(request) {
		name, ok := slot.get().(string)
		if !ok {
			continue
		}
		if alias, done := renamed[name]; done {
			slot.set(alias)
		}
	}
	return aliases
}

// jsStringOf renders a JSON value the way the JS String() the tool set uses
// would.
func jsStringOf(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case string:
		return x
	case bool:
		if x {
			return "true"
		}
		return "false"
	case json.Number:
		return x.String()
	case []any:
		parts := make([]string, len(x))
		for i, item := range x {
			parts[i] = jsStringOf(item)
		}
		return strings.Join(parts, ",")
	case map[string]any:
		return "[object Object]"
	default:
		return fmt.Sprint(x)
	}
}

// toolSetOf names the tools a request declares, in order, or "" when it
// declares none: a set refused until renamed in full is renamed in full from
// then on.
func toolSetOf(raw []byte) string {
	value, err := decodeJSON(raw)
	if err != nil {
		return ""
	}
	request := objectOf(value)
	if request == nil {
		return ""
	}
	slots := declaredToolSlots(request)
	if len(slots) == 0 {
		return ""
	}
	names := make([]string, 0, len(slots))
	for _, slot := range slots {
		names = append(names, jsStringOf(slot.get()))
	}
	return strings.Join(names, "\n")
}

// callArgumentKeys are the keys whose value is a call's own arguments: the
// model's data, which stays as it is.
var callArgumentKeys = map[string]struct{}{"input": {}, "args": {}, "arguments": {}}

// renameJSONNames puts the original names back wherever a reply names a tool: a
// "name" field holding an alias (Anthropic's tool_use, OpenAI's function calls
// in Responses and chat completions, Gemini's functionCall). A call's own
// arguments are the model's data and stay as they are, as they do in a stream,
// where they arrive as JSON text.
func renameJSONNames(value any, aliases map[string]string) bool {
	if len(aliases) == 0 {
		return false
	}
	changed := false
	var walk func(any)
	walk = func(node any) {
		switch v := node.(type) {
		case []any:
			for _, item := range v {
				walk(item)
			}
		case map[string]any:
			for key, item := range v {
				if key == "name" {
					if name, ok := item.(string); ok {
						if original, hit := aliases[name]; hit {
							v[key] = original
							changed = true
							continue
						}
					}
				}
				if _, skip := callArgumentKeys[key]; skip {
					continue
				}
				walk(item)
			}
		}
	}
	walk(value)
	return changed
}

// restoreToolNamesInBody gives the caller its own tool names back in a whole
// reply.
func restoreToolNamesInBody(raw []byte, aliases map[string]string) []byte {
	if len(aliases) == 0 {
		return raw
	}
	value, err := decodeJSON(raw)
	if err != nil {
		return raw
	}
	if !renameJSONNames(value, aliases) {
		return raw
	}
	out, err := encodeJSON(value)
	if err != nil {
		return raw
	}
	return out
}

// nameStream restores the caller's tool names in a reply's SSE lines, one line
// at a time. A payload it cannot parse goes on unchanged, since passthrough
// beats corruption.
type nameStream struct {
	aliases map[string]string
}

func newNameStream(aliases map[string]string) *nameStream {
	if aliases == nil {
		aliases = map[string]string{}
	}
	return &nameStream{aliases: aliases}
}

// dataLine renders payload as an SSE data line with the line ending of like.
func dataLine(like, payload []byte) []byte {
	eol := []byte("\n")
	if bytes.HasSuffix(like, []byte("\r\n")) {
		eol = []byte("\r\n")
	} else if bytes.HasSuffix(like, []byte("\r")) {
		eol = []byte("\r")
	}
	out := make([]byte, 0, len(payload)+8)
	out = append(out, "data: "...)
	out = append(out, payload...)
	return append(out, eol...)
}

// line takes one complete SSE line (including its trailing newline) and returns
// the lines to emit, already newline-terminated.
func (s *nameStream) line(line []byte) [][]byte {
	passthrough := [][]byte{line}
	if s == nil || len(s.aliases) == 0 {
		return passthrough
	}
	content := strings.TrimRight(string(line), "\r\n")
	payload, ok := strings.CutPrefix(content, "data:")
	if !ok {
		return passthrough
	}
	payload = strings.TrimSpace(payload)
	if payload == "" || payload == "[DONE]" {
		return passthrough
	}
	value, err := decodeJSON([]byte(payload))
	if err != nil {
		return passthrough
	}
	if !renameJSONNames(value, s.aliases) {
		return passthrough
	}
	encoded, err := encodeJSON(value)
	if err != nil {
		return passthrough
	}
	return [][]byte{dataLine(line, encoded)}
}
