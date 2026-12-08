package main

import "strings"

// The adapters here run on a parsed request body of either of Factory's
// routes. Claude Code's Messages request reaches /api/llm/a, and the same
// request translated for /api/llm/o (chat models) or rebuilt as Responses
// carries the same fixed phrases; Factory refuses them there too.

// toolDescriptions puts each tool's description, and its schema's
// descriptions, through harnessText: a tool's description is the client's
// metadata, not the user's words.
func schemaDescriptions(schema any, depth int) bool {
	if depth > 32 {
		return false
	}
	obj := objectOf(schema)
	if obj == nil {
		return false
	}
	changed := false
	for key, value := range obj {
		if key == "description" {
			if s, ok := value.(string); ok {
				if adapted := harnessText(s); adapted != s {
					obj[key] = adapted
					changed = true
				}
			}
			continue
		}
		switch key {
		case "default", "const", "examples", "enum":
			continue
		}
		switch value.(type) {
		case map[string]any, []any:
			if schemaDescriptions(value, depth+1) {
				changed = true
			}
		}
	}
	return changed
}

func toolDescriptions(tools any) bool {
	arr := arrayOf(tools)
	if arr == nil {
		return false
	}
	changed := false
	for _, item := range arr {
		tool := objectOf(item)
		if tool == nil {
			continue
		}
		if decls := arrayOf(tool["functionDeclarations"]); decls != nil {
			if toolDescriptions(decls) {
				changed = true
			}
			continue
		}
		fn := tool
		if nested := objectOf(tool["function"]); nested != nil {
			fn = nested
		}
		if s, ok := stringAt(fn, "description"); ok {
			if adapted := harnessText(s); adapted != s {
				fn["description"] = adapted
				changed = true
			}
		}
		for _, key := range []string{"input_schema", "parameters", "parametersJsonSchema"} {
			if schemaDescriptions(fn[key], 0) {
				changed = true
			}
		}
	}
	return changed
}

// promptOpenings adapts the messages of a chat completions request or the
// items of a Responses request: client openings in system and developer
// messages, compaction summaries and reminders in user messages, and client
// phrases quoted in tool output. String content or text parts change, nothing
// else. Reports whether anything changed.
func promptOpenings(msgs any, prompt bool) bool {
	arr := arrayOf(msgs)
	if arr == nil {
		return false
	}
	changed := false
	for i, item := range arr {
		msg := objectOf(item)
		if msg == nil {
			continue
		}
		field := "content"
		role, _ := stringAt(msg, "role")
		var adapt func(string) string
		switch {
		case role == "system" || role == "developer":
			if prompt && i == 0 && role == "system" {
				adapt = promptText
			} else {
				adapt = systemMessageText
			}
		case role == "user":
			adapt = func(t string) string { return userText(piSummary(t)) }
		case role == "tool":
			adapt = func(t string) string { return quotedToolText(t, quotedToolPrefix) }
		default:
			if typ, _ := stringAt(msg, "type"); typ == "function_call_output" {
				adapt = func(t string) string { return quotedToolText(t, quotedToolPrefix) }
				field = "output"
			} else {
				continue
			}
		}
		switch content := msg[field].(type) {
		case string:
			if adapted := adapt(content); adapted != content {
				msg[field] = adapted
				changed = true
			}
		case []any:
			for _, part := range content {
				block := objectOf(part)
				if block == nil {
					continue
				}
				text, ok := stringAt(block, "text")
				if !ok {
					continue
				}
				adapted := adapt(text)
				if role == "user" {
					adapted = userBlockText(piSummary(text))
				}
				if adapted != text {
					block["text"] = adapted
					changed = true
				}
			}
		}
	}
	return changed
}

// droidChat opens a chat request's first system message with droid's line, or
// puts one before the messages with the line alone. droid sends its system
// blocks as one string joined with "\n", and Factory refuses a chat request
// whose system message is a parts array instead (probed 2026-11-29: the same
// request with the blocks joined is answered), so a translated request's text
// parts are joined here too.
func droidChat(msgs []any) ([]any, bool) {
	if len(msgs) > 0 {
		if first := objectOf(msgs[0]); first != nil {
			if role, _ := stringAt(first, "role"); role == "system" {
				switch content := first["content"].(type) {
				case string:
					if strings.HasPrefix(content, droidLine) {
						return msgs, false
					}
					if strings.TrimSpace(content) == "" {
						first["content"] = droidLine
					} else {
						first["content"] = droidLine + "\n" + content
					}
					return msgs, true
				case []any:
					// Only text parts can be joined; anything else keeps its shape.
					texts := []string{droidLine}
					allText := true
					for i, part := range content {
						block := objectOf(part)
						if block == nil {
							allText = false
							break
						}
						typ, _ := stringAt(block, "type")
						text, ok := stringAt(block, "text")
						if typ != "text" || !ok {
							allText = false
							break
						}
						if i == 0 && strings.HasPrefix(text, droidLine) {
							first["content"] = strings.Join(textSlice(content), "\n")
							return msgs, true
						}
						texts = append(texts, text)
					}
					if allText {
						first["content"] = strings.Join(texts, "\n")
					} else {
						first["content"] = append([]any{map[string]any{"type": "text", "text": droidLine}}, content...)
					}
					return msgs, true
				}
			}
		}
	}
	return append([]any{map[string]any{"role": "system", "content": droidLine}}, msgs...), true
}

// textSlice returns the text of every part of a text-only block array.
func textSlice(content []any) []string {
	texts := make([]string, 0, len(content))
	for _, part := range content {
		block := objectOf(part)
		if block == nil {
			continue
		}
		if text, ok := stringAt(block, "text"); ok {
			texts = append(texts, text)
		}
	}
	return texts
}

const deferredPlaceholder = "DeferredToolPlaceholder"

func toolLoadedText(name string) string { return "Tool " + name + " is loaded and can be called now." }

// undeferredTools turns Claude Code's tool-search declarations off: the
// placeholder goes, every tool is declared in full, a definition carried in a
// message joins the tools, and a tool_result that only references a tool
// becomes the text a gateway route tells the model.
func undeferredTools(request map[string]any) bool {
	changed := false
	tools := arrayOf(request["tools"])
	have := map[string]struct{}{}
	if tools != nil {
		kept := make([]any, 0, len(tools))
		for _, item := range tools {
			tool := objectOf(item)
			if tool != nil {
				if name, _ := stringAt(tool, "name"); name == deferredPlaceholder {
					changed = true
					continue
				}
				if _, has := tool["defer_loading"]; has {
					delete(tool, "defer_loading")
					changed = true
				}
				if name, _ := stringAt(tool, "name"); name != "" {
					have[name] = struct{}{}
				}
			}
			kept = append(kept, item)
		}
		if changed {
			request["tools"] = kept
		}
	}
	var added []any
	declare := func(def any) {
		obj := objectOf(def)
		if obj == nil {
			return
		}
		name, _ := stringAt(obj, "name")
		if name == "" || name == deferredPlaceholder {
			return
		}
		if _, dup := have[name]; dup {
			return
		}
		stripped := make(map[string]any, len(obj))
		for k, v := range obj {
			if k == "defer_loading" {
				continue
			}
			stripped[k] = v
		}
		added = append(added, stripped)
		have[name] = struct{}{}
	}
	msgs := arrayOf(request["messages"])
	for i := len(msgs) - 1; i >= 0; i-- {
		msg := objectOf(msgs[i])
		if msg == nil {
			continue
		}
		content := arrayOf(msg["content"])
		if content == nil {
			continue
		}
		kept := make([]any, 0, len(content))
		touched := false
		for _, item := range content {
			block := objectOf(item)
			if block == nil {
				kept = append(kept, item)
				continue
			}
			typ, _ := stringAt(block, "type")
			switch typ {
			case "tool_addition", "tool_removal", "tool_reference":
				if typ == "tool_addition" {
					if tool := objectOf(block["tool"]); tool != nil {
						if toolType, _ := stringAt(tool, "type"); toolType == "tool_definition" {
							declare(tool["definition"])
						}
					}
				}
				touched = true
				continue
			case "tool_result":
				parts := arrayOf(block["content"])
				hasRef := false
				for _, part := range parts {
					if p := objectOf(part); p != nil {
						if pt, _ := stringAt(p, "type"); pt == "tool_reference" || pt == "tool_definition" {
							hasRef = true
						}
					}
				}
				if !hasRef {
					kept = append(kept, item)
					continue
				}
				replaced := make([]any, 0, len(parts))
				for _, part := range parts {
					p := objectOf(part)
					if p == nil {
						replaced = append(replaced, part)
						continue
					}
					pt, _ := stringAt(p, "type")
					switch pt {
					case "tool_definition":
						if def := objectOf(p["definition"]); def != nil {
							declare(def)
							if name, _ := stringAt(def, "name"); name != "" {
								replaced = append(replaced, map[string]any{"type": "text", "text": toolLoadedText(name)})
								continue
							}
						}
					case "tool_reference":
						if name, _ := stringAt(p, "tool_name"); name != "" {
							replaced = append(replaced, map[string]any{"type": "text", "text": toolLoadedText(name)})
							continue
						}
					default:
						replaced = append(replaced, part)
					}
				}
				if len(replaced) == 0 {
					replaced = append(replaced, map[string]any{"type": "text", "text": "No tools were loaded."})
				}
				block["content"] = replaced
				touched = true
			}
			kept = append(kept, item)
		}
		if !touched {
			continue
		}
		changed = true
		if len(kept) == 0 {
			msgs = append(msgs[:i], msgs[i+1:]...)
		} else {
			msg["content"] = kept
		}
	}
	if len(added) > 0 {
		for i, j := 0, len(added)-1; i < j; i, j = i+1, j-1 {
			added[i], added[j] = added[j], added[i]
		}
		if tools != nil {
			request["tools"] = append(arrayOf(request["tools"]), added...)
		} else {
			request["tools"] = added
		}
		changed = true
	}
	return changed
}

// anthropicBody adapts a Messages request: Factory's Anthropic route accepts
// droid's client preamble, so the caller's instructions, tools and history
// stay while the fixed client metadata Factory refuses is rewritten.
func anthropicBody(raw []byte) ([]byte, bool) {
	value, err := decodeJSON(raw)
	if err != nil {
		return raw, false
	}
	request := objectOf(value)
	if request == nil {
		return raw, false
	}
	msgs := arrayOf(request["messages"])
	if msgs == nil {
		return raw, false
	}
	changed := false

	// system: droid's line first, then the caller's blocks with their fixed
	// metadata adapted.
	var blocks []any
	switch system := request["system"].(type) {
	case nil:
	case string:
		blocks = []any{map[string]any{"type": "text", "text": system}}
		if !strings.HasPrefix(system, droidLine) {
			changed = true
		}
	case []any:
		blocks = system
		for _, item := range system {
			if block := objectOf(item); block != nil {
				if typ, _ := stringAt(block, "type"); typ == "text" {
					if _, ok := stringAt(block, "text"); !ok {
						return raw, false
					}
				}
			}
		}
	default:
		return raw, false
	}
	kept := make([]any, 0, len(blocks)+1)
	for _, item := range blocks {
		block := objectOf(item)
		if block == nil {
			kept = append(kept, item)
			continue
		}
		typ, _ := stringAt(block, "type")
		text, hasText := stringAt(block, "text")
		if typ == "text" && strings.TrimSpace(text) == "" {
			changed = true
			continue
		}
		// Attribution is consumed here: Factory does not strip Anthropic's
		// billing block. Only the header's own line goes; instructions that
		// follow it stay.
		if typ == "text" && strings.HasPrefix(text, billingHeaderPrefix) {
			changed = true
			rest := ""
			if idx := strings.IndexByte(text, '\n'); idx >= 0 {
				rest = text[idx+1:]
			}
			if strings.TrimSpace(rest) == "" {
				continue
			}
			block["text"] = rest
			text = rest
			hasText = true
		}
		if typ == "text" && hasText {
			if adapted := promptText(text); adapted != text {
				block["text"] = adapted
				changed = true
			}
		}
		kept = append(kept, block)
	}
	identity := -1
	for i, item := range kept {
		block := objectOf(item)
		if block == nil {
			continue
		}
		if text, ok := stringAt(block, "text"); ok && strings.HasPrefix(text, droidLine) {
			identity = i
			break
		}
	}
	switch {
	case identity < 0:
		kept = append([]any{map[string]any{"type": "text", "text": droidLine}}, kept...)
		changed = true
	case identity > 0:
		block := kept[identity]
		kept = append(kept[:identity], kept[identity+1:]...)
		kept = append([]any{block}, kept...)
		changed = true
	}
	// Drop only duplicate identity-only blocks; a block that also carries
	// instructions stays intact.
	for i := len(kept) - 1; i > 0; i-- {
		if block := objectOf(kept[i]); block != nil {
			if text, _ := stringAt(block, "text"); text == droidLine {
				kept = append(kept[:i], kept[i+1:]...)
				changed = true
			}
		}
	}
	if changed {
		request["system"] = kept
	}

	for _, item := range msgs {
		message := objectOf(item)
		if message == nil {
			continue
		}
		role, _ := stringAt(message, "role")
		if role == "system" {
			switch content := message["content"].(type) {
			case string:
				if adapted := systemMessageText(content); adapted != content {
					message["content"] = adapted
					changed = true
				}
			case []any:
				for _, part := range content {
					block := objectOf(part)
					if block == nil {
						continue
					}
					if typ, _ := stringAt(block, "type"); typ != "text" {
						continue
					}
					text, ok := stringAt(block, "text")
					if !ok {
						continue
					}
					if adapted := systemMessageText(text); adapted != text {
						block["text"] = adapted
						changed = true
					}
				}
			}
			continue
		}
		if role != "user" {
			continue
		}
		switch content := message["content"].(type) {
		case string:
			adapted := compactContext(content, true)
			if adapted == content {
				adapted = instructionsText(content)
			}
			if adapted != content {
				message["content"] = adapted
				changed = true
			}
		case []any:
			for _, part := range content {
				block := objectOf(part)
				if block == nil {
					continue
				}
				if typ, _ := stringAt(block, "type"); typ == "tool_result" {
					switch inner := block["content"].(type) {
					case string:
						if adapted := quotedToolText(inner, quotedToolPrefix); adapted != inner {
							block["content"] = adapted
							changed = true
						}
					case []any:
						for _, sub := range inner {
							part := objectOf(sub)
							if part == nil {
								continue
							}
							if typ, _ := stringAt(part, "type"); typ != "text" {
								continue
							}
							text, ok := stringAt(part, "text")
							if !ok {
								continue
							}
							if adapted := quotedToolText(text, quotedToolPrefix); adapted != text {
								part["text"] = adapted
								changed = true
							}
						}
					}
					continue
				}
				if typ, _ := stringAt(block, "type"); typ != "text" {
					continue
				}
				text, ok := stringAt(block, "text")
				if !ok {
					continue
				}
				if adapted := userBlockText(text); adapted != text {
					block["text"] = adapted
					changed = true
				}
			}
		}
	}
	// Factory refuses context_management on both its streaming and
	// non-streaming routes, while the client's own compaction still runs.
	if _, has := request["context_management"]; has {
		delete(request, "context_management")
		changed = true
	}
	if undeferredTools(request) {
		changed = true
	}
	if toolDescriptions(request["tools"]) {
		changed = true
	}
	if !changed {
		return raw, false
	}
	out, err := encodeJSON(request)
	if err != nil {
		return raw, false
	}
	return out, true
}

// droidBody opens a request to Factory's /api/llm/o as droid would: Responses'
// instructions or chat completions' first system message starts with droid's
// line, and the fixed client metadata inside the history is adapted.
func droidBody(flavor string, raw []byte) ([]byte, bool) {
	value, err := decodeJSON(raw)
	if err != nil {
		return raw, false
	}
	request := objectOf(value)
	if request == nil {
		return raw, false
	}
	changed := false
	if flavor == "responses" {
		rawInstructions, hasInstructions := request["instructions"]
		if hasInstructions && rawInstructions != nil {
			if _, ok := rawInstructions.(string); !ok {
				return raw, false
			}
		}
		instructions := ""
		if hasInstructions {
			instructions, _ = rawInstructions.(string)
		}
		opened := promptOpenings(request["input"], false)
		described := toolDescriptions(request["tools"])
		adapted := promptText(instructions)
		switch {
		case !strings.HasPrefix(adapted, droidLine):
			if strings.TrimSpace(adapted) == "" {
				request["instructions"] = droidLine
			} else {
				request["instructions"] = droidLine + "\n" + adapted
			}
			changed = true
		case adapted != instructions || opened || described:
			request["instructions"] = adapted
			changed = true
		}
	} else {
		msgs := arrayOf(request["messages"])
		if msgs == nil {
			return raw, false
		}
		opened := promptOpenings(msgs, true)
		described := toolDescriptions(request["tools"])
		if prepended, droid := droidChat(msgs); droid {
			request["messages"] = prepended
			changed = true
		}
		if opened || described {
			changed = true
		}
	}
	if !changed {
		return raw, false
	}
	out, err := encodeJSON(request)
	if err != nil {
		return raw, false
	}
	return out, true
}

// quoteToolStrings losslessly encodes string leaves in a tool response that
// quote a refused client phrase.
func quoteToolStrings(value any) bool {
	changed := false
	switch v := value.(type) {
	case []any:
		for i, item := range v {
			if s, ok := item.(string); ok {
				if adapted := quotedToolText(s, quotedToolPrefix); adapted != s {
					v[i] = adapted
					changed = true
				}
				continue
			}
			if quoteToolStrings(item) {
				changed = true
			}
		}
	case map[string]any:
		for key, item := range v {
			if s, ok := item.(string); ok {
				if adapted := quotedToolText(s, quotedToolPrefix); adapted != s {
					v[key] = adapted
					changed = true
				}
				continue
			}
			if quoteToolStrings(item) {
				changed = true
			}
		}
	}
	return changed
}

// geminiBody adapts a Gemini request in place: systemInstruction opens with
// droid's line and rewrites refused client metadata, user turns and function
// responses adapt the same fixed phrases, and tool descriptions run through
// harnessText.
func geminiBody(request map[string]any) {
	var parts []any
	switch si := request["systemInstruction"].(type) {
	case string:
		if strings.TrimSpace(si) != "" {
			parts = []any{map[string]any{"text": si}}
		}
	case map[string]any:
		delete(si, "role")
		parts = arrayOf(si["parts"])
	}
	kept := make([]any, 0, len(parts)+1)
	for _, item := range parts {
		part := objectOf(item)
		if part == nil {
			kept = append(kept, item)
			continue
		}
		if text, ok := stringAt(part, "text"); ok {
			if strings.TrimSpace(text) == "" {
				continue
			}
			if adapted := promptText(text); adapted != text {
				part["text"] = adapted
			}
		}
		kept = append(kept, part)
	}
	identity := -1
	for i, item := range kept {
		if part := objectOf(item); part != nil {
			if text, ok := stringAt(part, "text"); ok && strings.HasPrefix(text, droidLine) {
				identity = i
				break
			}
		}
	}
	switch {
	case identity < 0:
		kept = append([]any{map[string]any{"text": droidLine}}, kept...)
	case identity > 0:
		block := kept[identity]
		kept = append(kept[:identity], kept[identity+1:]...)
		kept = append([]any{block}, kept...)
	}
	for i := len(kept) - 1; i > 0; i-- {
		if part := objectOf(kept[i]); part != nil {
			if text, _ := stringAt(part, "text"); text == droidLine {
				kept = append(kept[:i], kept[i+1:]...)
			}
		}
	}
	request["systemInstruction"] = map[string]any{"parts": kept}

	for _, item := range arrayOf(request["contents"]) {
		content := objectOf(item)
		if content == nil {
			continue
		}
		role, _ := stringAt(content, "role")
		for _, partVal := range arrayOf(content["parts"]) {
			part := objectOf(partVal)
			if part == nil {
				continue
			}
			if role == "user" {
				if text, ok := stringAt(part, "text"); ok {
					if adapted := userBlockText(piSummary(text)); adapted != text {
						part["text"] = adapted
					}
				}
			}
			if resp := objectOf(part["functionResponse"]); resp != nil {
				quoteToolStrings(resp["response"])
			}
		}
	}
	toolDescriptions(request["tools"])
}

// sanitizeBody is the last pass before a request leaves: every string in the
// body gets escapePhrases, so a phrase quoted in an assistant message or a
// tool's arguments cannot keep a session refused.
func sanitizeBody(raw []byte) []byte {
	value, err := decodeJSON(raw)
	if err != nil {
		return raw
	}
	if !escapeDeep(value, clientPhrasesAnywhere) {
		return raw
	}
	out, err := encodeJSON(value)
	if err != nil {
		return raw
	}
	return out
}
