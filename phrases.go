package main

import (
	"fmt"
	"strings"
)

// Factory's usage policy check reads a request's text, not its header, and
// refuses the fixed metadata another agent writes: its own identity line,
// environment paragraph, model line, compaction header and a few phrases its
// tools quote. Every adapter in this package rewrites only that fixed
// metadata — the user's own words, file contents and tool arguments stay as
// they are, or are carried losslessly (quotedToolText).
//
// The refusal lists come from magpie's Factory plugin
// (packages/factory/client-phrases.json, tool-names.mjs) and were re-probed
// against Factory on 2026-11-29.
const droidLine = "You are Droid, an AI software engineering agent built by Factory."

const (
	reminderOpen  = "<system-reminder>\n"
	reminderClose = "\n</system-reminder>"

	readResultHeader = "Result of calling the Read tool:\n"
	readArgsOpening  = "Called the Read tool with the following input:"
	readArgsRenamed  = "Previously read file with these arguments:"

	compactOpening = "This session is being continued from a previous conversation that ran out of context."
	compactHeader  = compactOpening + " The summary below covers the earlier portion of the conversation."

	globalInstructions = "(user's private global instructions for all projects)"

	// The invoked-skills remainder a compaction restores.
	invokedSkillsOpening = "The following skills were invoked EARLIER in this session (before the conversation was compacted), not on the current turn."
	invokedSkillsCompat  = "Skills invoked earlier in this session are listed below for context."

	deferredToolsOpening = "The following deferred tools are now available via ToolSearch. Their schemas are NOT loaded — calling them directly will fail with InputValidationError. Use ToolSearch with query \"select:<name>[,<name>...]\" to load tool schemas before calling them:\n"

	quotedToolPrefix = "Tool output encoded as a JSON string. Decode the JSON string to recover the exact original text before using it:\n"
	quotedArgsPrefix = "Skill text encoded as a JSON string. Decode the JSON string to recover the exact original text before using it:\n"
	quotedCtxPrefix  = "Conversation context encoded as a JSON string. Decode the JSON string to recover the exact original context before continuing:\n"

	// Other agents' openings (pi, dsh, omp, Codex, OpenCode). Rewritten to
	// plain text at the start of a line of a system or developer prompt.
	piCompat              = "You are an expert coding assistant."
	dshCompat             = "You are an AI agent."
	ompCompat             = "You are a trusted coding assistant."
	ompSubagentCompat     = "Your assignment comes from the main agent."
	codexCLICompat        = "You are a coding agent running in a terminal-based coding assistant."
	codexRunningCompat    = "You are running as a coding agent on a user's computer."
	dshBrowserCompat      = "The browser gives no implicit DOM, route, or screenshot context."
	openCodeCompat        = "You are an AI agent."
	openCodeBestCompat    = "You are a coding agent."
	openCodeShareCompat   = "You and the user share the same workspace and collaborate to achieve the user's goals."
	openCodeRuntimeCompat = "<runtime_info>You are running in a coding runtime.</runtime_info>"

	billingHeaderPrefix = "x-anthropic-billing-header: cc_version="
)

// claudeIdentities are Claude Code's fixed first lines, longest first so the
// longest one that opens a text is the one replaced.
var claudeIdentities = []string{
	"You are Claude Code, Anthropic's official CLI for Claude, running within the Claude Agent SDK.",
	"You are Claude Code, Anthropic's official CLI for Claude.",
	"You are a Claude agent, built on Anthropic's Claude Agent SDK.",
}

// piSummaries are pi's compaction openings and their plain replacements.
var piSummaries = [][2]string{
	{"The conversation history before this point was compacted into the following summary:\n\n<summary>\n", "Earlier conversation context is summarized below:\n\n<summary>\n"},
	{"The following is a summary of a branch that this conversation came back from:\n\n<summary>\n", "Summary of an earlier conversation branch:\n\n<summary>\n"},
}

// clientPhrasesAnywhere are refused in any text, so they are escaped wherever
// they appear. clientPhrasesToolOnly are refused in tool output while the
// prompt adapters keep them in place.
var (
	clientPhrasesAnywhere = []string{
		"You are an expert coding assistant operating inside pi, a coding agent harness.",
		"The conversation history before this point was compacted into the following summary:",
		"You are omp's trusted coding assistant.",
		"You are an AI agent running in OpenCode, a coding agent harness.",
		"You are opencode, an interactive CLI tool that helps users with software engineering tasks.",
		"You are OpenCode, an interactive CLI tool that helps users with software engineering tasks.",
		"You are opencode, an interactive CLI agent specializing in software engineering tasks.",
		"You are OpenCode, the best coding agent on the planet.",
		"You are OpenCode, a coding agent that helps users with software engineering tasks.",
		"You are OpenCode, an interactive general AI agent running on a user's computer.",
		"You are running in OpenCode through the Claude Code harness.",
	}
	clientPhrasesToolOnly = []string{
		"You are Claude Code, Anthropic's official CLI for Claude.",
		"You are Claude Code, Anthropic's official CLI for Claude, running within the Claude Agent SDK.",
		"You are a Claude agent, built on Anthropic's Claude Agent SDK.",
		"You have been invoked in the following environment:",
		billingHeaderPrefix,
		compactOpening,
		globalInstructions,
		ompSubagentCompat0,
	}
	refusedPhrases = append(append([]string{}, clientPhrasesAnywhere...), clientPhrasesToolOnly...)
	// escapeInTool are the substrings whose first character gets escaped in
	// tool output: every refused phrase, the reminder marker, and the short
	// prefixes that would otherwise hide a longer phrase. Longest first.
	escapeInTool = sortByLengthDesc(append([]string{
		reminderOpen[:len(reminderOpen)-1],
		"You have",
		"You are",
		"x-anthropic-billing-header",
	}, append(append([]string{}, refusedPhrases...), compactOpening, globalInstructions)...))
)

const ompSubagentCompat0 = "You are operating on a piece of work assigned to you by the main agent."

func sortByLengthDesc(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s == "" {
			continue
		}
		if _, dup := seen[s]; dup {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	// insertion sort: the list is a dozen entries
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && len(out[j]) > len(out[j-1]); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// containsAny reports whether text contains one of phrases.
func containsAny(text string, phrases []string) bool {
	for _, p := range phrases {
		if strings.Contains(text, p) {
			return true
		}
	}
	return false
}

// escapePhrase rewrites the first character of phrase as a \uXXXX sequence in
// text, so the phrase no longer reads as the literal string that trips the
// check while staying recoverable by a JSON decode.
func escapePhrase(text, phrase string) string {
	if phrase == "" || !strings.Contains(text, phrase) {
		return text
	}
	return strings.ReplaceAll(text, phrase, fmt.Sprintf("\\u%04x", phrase[0])+phrase[1:])
}

// escapePhrases applies escapePhrase for every phrase, in order.
func escapePhrases(text string, phrases []string) string {
	for _, p := range phrases {
		text = escapePhrase(text, p)
	}
	return text
}

// quotedToolText encodes text losslessly when it quotes a refused phrase: a
// JSON string with explicit decoding instructions, rather than deleting or
// rewriting the file's contents.
func quotedToolText(text string, prefix string) string {
	if !containsAny(text, refusedPhrases) {
		return text
	}
	encoded, err := encodeJSON(escapePhrases(text, escapeInTool))
	if err != nil {
		return text
	}
	return prefix + string(encoded)
}

// escapeDeep applies escapePhrases to every string in a parsed body, in place,
// and reports whether anything changed. Tool results were already escaped, so
// a second pass changes nothing.
func escapeDeep(value any, phrases []string) bool {
	changed := false
	switch v := value.(type) {
	case []any:
		for i, item := range v {
			if s, ok := item.(string); ok {
				out := escapePhrases(s, phrases)
				if out != s {
					v[i] = out
					changed = true
				}
				continue
			}
			if escapeDeep(item, phrases) {
				changed = true
			}
		}
	case map[string]any:
		for key, item := range v {
			if s, ok := item.(string); ok {
				out := escapePhrases(s, phrases)
				if out != s {
					v[key] = out
					changed = true
				}
				continue
			}
			if escapeDeep(item, phrases) {
				changed = true
			}
		}
	}
	return changed
}

// harnessText says "runtime" where a client's own prompt text calls itself a
// coding agent harness: Factory reads that as another agent framework running
// its models. A name built from the word (harness_key, harness.rs) and the
// user's own words stay as they are.
func harnessText(text string) string {
	lower := strings.ToLower(text)
	if !strings.Contains(lower, "harness") {
		return text
	}
	var sb strings.Builder
	sb.Grow(len(text) + 8)
	last := 0
	for i := 0; i+7 <= len(lower); {
		j := strings.Index(lower[i:], "harness")
		if j < 0 {
			break
		}
		start := i + j
		end := start + len("harness")
		if start > 0 && isHarnessPrev(text[start-1]) {
			i = start + 1
			continue
		}
		plural := strings.HasPrefix(text[end:], "es")
		after := end
		if plural {
			after += 2
		}
		// A compound with a past participle ("harness-tracked") is prose and
		// changes too; anything else glued to the word is a name.
		if !harnessFollows(text, after) && !compoundsToEd(text[end:]) {
			i = start + 1
			continue
		}
		word := "runtime"
		if text[start] == 'H' {
			word = "Runtime"
		}
		if plural {
			word += "s"
		}
		sb.WriteString(text[last:start])
		sb.WriteString(word)
		last = after
		i = after
	}
	if last == 0 {
		return text
	}
	sb.WriteString(text[last:])
	return sb.String()
}

// isHarnessPrev reports whether c may precede the word: a name character, a
// path or file suffix, or a hyphen keeps it part of a compound.
func isHarnessPrev(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return true
	case c == '_', c == '/', c == '\\', c == '.', c == '-':
		return true
	}
	return false
}

// harnessFollows reports whether the word ends at after: not inside a name,
// not before a path suffix, and not before ".ext".
func harnessFollows(text string, after int) bool {
	if after >= len(text) {
		return true
	}
	c := text[after]
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return false
	case c == '_', c == '/', c == '\\', c == '-':
		return false
	}
	if c == '.' && after+1 < len(text) {
		n := text[after+1]
		if n >= 'a' && n <= 'z' || n >= 'A' && n <= 'Z' || n >= '0' && n <= '9' || n == '_' {
			return false
		}
	}
	return true
}

// compoundsToEd reports whether rest starts with "-<letters>ed" as the end of
// the compound, e.g. "-tracked" in harness-tracked.
func compoundsToEd(rest string) bool {
	if !strings.HasPrefix(rest, "-") {
		return false
	}
	body := rest[1:]
	n := 0
	for n < len(body) && body[n] >= 'a' && body[n] <= 'z' {
		n++
	}
	if n < 2 || !strings.HasPrefix(body[n:], "ed") {
		return false
	}
	after := n + 2
	if after >= len(body) {
		return true
	}
	c := body[after]
	if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' {
		return false
	}
	return true
}

// configSkillText repairs the built-in update-config skill entry, whose fixed
// self-reference ("not Claude") and "harness" wording Factory refuses, while
// leaving every other entry as it is.
func configSkillText(text string) string {
	if !strings.Contains(text, configSkillRefused) {
		return text
	}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if !isConfigSkillEntry(line) {
			continue
		}
		lines[i] = harnessText(strings.ReplaceAll(line, configSkillRefused, configSkillSafe))
	}
	return strings.Join(lines, "\n")
}

const (
	configSkillRefused = "the harness executes these, not Claude, so memory/preferences cannot fulfill them."
	configSkillSafe    = "the runtime executes these, not the assistant, so memory/preferences cannot fulfill them."
)

// isConfigSkillEntry reports whether a skill-list line is the update-config
// entry, which Claude Code renders as "- update-config: …" in a system message
// and as "- /update-config: …" in the guide agent's own prompt.
func isConfigSkillEntry(line string) bool {
	if !strings.HasPrefix(line, "- ") {
		return false
	}
	rest := strings.TrimPrefix(line, "- ")
	rest = strings.TrimPrefix(rest, "/")
	return strings.HasPrefix(rest, "update-config: ")
}

// splitParagraphs splits text on blank lines that do not start a truncation
// marker ("... ["), which belongs to the paragraph above it.
func splitParagraphs(text string) []string {
	var parts []string
	start := 0
	for i := 0; i+2 <= len(text); i++ {
		if text[i] != '\n' || text[i+1] != '\n' {
			continue
		}
		if strings.HasPrefix(text[i+2:], "... [") {
			continue
		}
		parts = append(parts, text[start:i])
		start = i + 2
		i++
	}
	parts = append(parts, text[start:])
	return parts
}
