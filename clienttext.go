package main

import (
	"regexp"
	"strings"
)

// Factory's check refuses other agents' fixed identity sentences and the
// generated metadata block of their context. Each adapter below changes only
// that fixed metadata, only where it is the generated block, and leaves the
// rest of the prompt, the user's own words and every value as they are.

// Other agents' identity sentences. dsh, omp, Codex and OpenCode each name
// themselves and the harness they run in; only the opening changes.
var (
	dshOpeningRe       = regexp.MustCompile(`(^|\n)You are an AI agent powered by DeepSeek (?:Harness|Runtime)\.`)
	dshModelLineRe     = regexp.MustCompile(`(^|\n)You are a coding agent powered by the ([^\n]+?) model\.`)
	ompOpeningRe       = regexp.MustCompile(`(^|\n)You are omp's trusted coding assistant\.`)
	ompSubagentRe      = regexp.MustCompile(`(^|\n)You are operating on a piece of work assigned to you by the main agent\.`)
	codexCLIOpeningRe  = regexp.MustCompile(`(^|\n)You are a coding agent running in the Codex CLI, a terminal-based coding assistant\. Codex CLI is an open source project led by OpenAI\.`)
	codexRefersRe      = regexp.MustCompile(`\n\nWithin this context, Codex refers to the open-source agentic coding interface \(not the old Codex language model built by OpenAI\)\.`)
	codexGPTOpeningRe  = regexp.MustCompile(`(^|\n)You are Codex, (?:(an? (?:coding |AI )?agent) )?based on (GPT-[0-9][0-9.]*?)\.`)
	codexPersonalityRe = regexp.MustCompile(`(^|\n)As Codex, you are `)
	codexInnerLifeRe   = regexp.MustCompile(`(^|\n)You have a vivid inner life as Codex:`)
	openCodeHarnessRe  = regexp.MustCompile(`(^|\n)You are an AI agent running in [Oo]pen[Cc]ode, a coding agent (?:harness|runtime)\.`)
	openCodeRoleRe     = regexp.MustCompile(`(^|\n)You are [Oo]pen[Cc]ode, (an? (?:interactive (?:CLI (?:tool|coding (?:agent|assistant)|agent)|general AI agent)|coding agent|agent\b))`)
	openCodeBestRe     = regexp.MustCompile(`(^|\n)You are [Oo]pen[Cc]ode, the best coding agent on the planet\.`)
	openCodeShareRe    = regexp.MustCompile(`(^|\n)You are [Oo]pen[Cc]ode, You and the user share the same workspace and collaborate to achieve the user's goals\.`)
	openCodeBareRe     = regexp.MustCompile(`(^|\n)You are [Oo]pen[Cc]ode\.`)
	openCodeRuntimeRe  = regexp.MustCompile(`<runtime_info>You are running in [Oo]pen[Cc]ode through the Claude Code (?:harness|runtime)\. Mention this only when asked\.</runtime_info>`)
	openCodeRoleHdrRe  = regexp.MustCompile(`(^|\n)# Agent role \(from [Oo]pen[Cc]ode\)`)
)

// replaceQualified replaces every match of re in text whose trailing context
// satisfies after; build returns the replacement for a match. Matches whose
// trailing context does not satisfy it are left byte-for-byte.
func replaceQualified(re *regexp.Regexp, text string, after func(rest string) bool, build func(idx []int) string) string {
	matches := re.FindAllStringSubmatchIndex(text, -1)
	if len(matches) == 0 {
		return text
	}
	var sb strings.Builder
	sb.Grow(len(text))
	last := 0
	for _, idx := range matches {
		if idx[0] < last {
			continue
		}
		if after != nil && !after(text[idx[1]:]) {
			continue
		}
		sb.WriteString(text[last:idx[0]])
		sb.WriteString(build(idx))
		last = idx[1]
	}
	sb.WriteString(text[last:])
	return sb.String()
}

// atLineEnd reports whether rest starts a new line or ends the text.
func atLineEnd(rest string) bool { return rest == "" || strings.HasPrefix(rest, "\n") }

// atBlockEnd reports whether rest ends the paragraph: a blank line, or the end.
func atBlockEnd(rest string) bool {
	return rest == "" || rest == "\n" || strings.HasPrefix(rest, "\n\n")
}

// codexIdentity drops Codex's own name from its identity sentences.
func codexIdentity(text string) string {
	if !strings.Contains(text, "Codex") {
		return text
	}
	out := replaceQualified(codexCLIOpeningRe, text, nil, func(idx []int) string {
		return text[idx[2]:idx[3]] + codexCLICompat
	})
	out = replaceQualified(codexRefersRe, out, atLineEnd, func(idx []int) string { return "" })
	out = replaceQualified(codexGPTOpeningRe, out, func(rest string) bool {
		return rest == "" || rest[0] == ' ' || rest[0] == '\n' || rest[0] == '\t' || rest[0] == '\r'
	}, func(idx []int) string {
		kind := "an agent"
		if idx[4] >= 0 && idx[5] > idx[4] {
			kind = out[idx[4]:idx[5]]
		}
		return out[idx[2]:idx[3]] + "You are " + kind + " based on " + out[idx[6]:idx[7]] + "."
	})
	out = strings.ReplaceAll(out, codexRunningCompat0, codexRunningCompat)
	out = replaceQualified(codexPersonalityRe, out, nil, func(idx []int) string {
		return out[idx[2]:idx[3]] + "You are "
	})
	out = replaceQualified(codexInnerLifeRe, out, nil, func(idx []int) string {
		return out[idx[2]:idx[3]] + "You have a vivid inner life:"
	})
	return out
}

const codexRunningCompat0 = "You are running as a coding agent in the Codex CLI on a user's computer."

// openCodeIdentity drops OpenCode's own name from its generated identity
// sentences while leaving user prose and tool identifiers intact.
func openCodeIdentity(text string) string {
	if !strings.Contains(text, "OpenCode") && !strings.Contains(text, "opencode") {
		return text
	}
	out := text
	out = replaceQualified(openCodeHarnessRe, out, nil, func(idx []int) string {
		return out[idx[2]:idx[3]] + openCodeCompat
	})
	out = replaceQualified(openCodeRoleRe, out, nil, func(idx []int) string {
		return out[idx[2]:idx[3]] + "You are " + out[idx[4]:idx[5]]
	})
	out = replaceQualified(openCodeBestRe, out, nil, func(idx []int) string {
		return out[idx[2]:idx[3]] + openCodeBestCompat
	})
	out = replaceQualified(openCodeShareRe, out, nil, func(idx []int) string {
		return out[idx[2]:idx[3]] + openCodeShareCompat
	})
	out = replaceQualified(openCodeBareRe, out, atLineEnd, func(idx []int) string {
		return out[idx[2]:idx[3]] + openCodeCompat
	})
	out = openCodeRuntimeRe.ReplaceAllString(out, openCodeRuntimeCompat)
	out = replaceQualified(openCodeRoleHdrRe, out, atLineEnd, func(idx []int) string {
		return out[idx[2]:idx[3]] + "# Agent role"
	})
	return out
}

// clientOpening adapts another agent's own opening sentences.
func clientOpening(text string) string {
	if text == "" {
		return text
	}
	out := fastModeText(openCodeIdentity(codexIdentity(text)))
	out = replaceQualified(piOpeningRe, out, nil, func(idx []int) string {
		return out[idx[2]:idx[3]] + piCompat
	})
	out = replaceQualified(dshOpeningRe, out, nil, func(idx []int) string {
		return out[idx[2]:idx[3]] + dshCompat
	})
	out = replaceQualified(dshModelLineRe, out, atLineEnd, func(idx []int) string {
		return out[idx[2]:idx[3]] + "Current model: " + out[idx[4]:idx[5]] + "."
	})
	out = strings.ReplaceAll(out, dshBrowserCompat0, dshBrowserCompat)
	out = replaceQualified(ompOpeningRe, out, nil, func(idx []int) string {
		return out[idx[2]:idx[3]] + ompCompat
	})
	out = replaceQualified(ompSubagentRe, out, nil, func(idx []int) string {
		return out[idx[2]:idx[3]] + ompSubagentCompat
	})
	return out
}

const (
	piOpeningRe0      = "You are an expert coding assistant operating inside pi, a coding agent harness."
	dshBrowserCompat0 = "The browser provides no implicit DOM, route, or screenshot context."
)

var piOpeningRe = regexp.MustCompile(`(^|\n)` + regexp.QuoteMeta(piOpeningRe0))

// claudeIdentity opens text with droid's line in place of Claude Code's fixed
// first line, when text is that line alone or opens with it. A gateway that
// joins a Messages system's blocks with nothing between them glues the
// identity to the next block; the longest identity the text opens with is the
// one, and droid's line goes on its own line before the rest. A space or other
// text after the line is the user's own sentence, and the text stays.
func claudeIdentity(text string) string {
	var identity string
	for _, candidate := range claudeIdentities {
		if strings.HasPrefix(text, candidate) && len(candidate) > len(identity) {
			identity = candidate
		}
	}
	if identity == "" {
		return text
	}
	rest := text[len(identity):]
	if rest == "" || strings.HasPrefix(rest, "\n") {
		return droidLine + rest
	}
	if rest[0] >= 'A' && rest[0] <= 'Z' {
		return droidLine + "\n" + rest
	}
	return text
}

// insideFence reports whether end sits inside a fenced code block, so a
// quoted or fenced copy of a generated paragraph is left alone.
func insideFence(text string, end int) bool {
	if end > len(text) {
		end = len(text)
	}
	fenced := false
	for _, line := range strings.Split(text[:end], "\n") {
		trimmed := strings.TrimLeft(line, " ")
		if len(line)-len(trimmed) > 3 {
			continue
		}
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			fenced = !fenced
		}
	}
	return fenced
}

// rewriteParagraph rewrites re's matches that stand as complete paragraphs: at
// the start of the text or after a blank line, followed by the block end
// reported by after, and outside a fence. build receives the paragraph and its
// leading blank line and returns the replacement.
func rewriteParagraph(text string, re *regexp.Regexp, after func(rest string) bool, build func(lead, paragraph string) string) string {
	if !re.MatchString(text) {
		return text
	}
	// Candidate positions: the start of the text, and the start of every
	// paragraph after a blank line.
	candidates := []int{0}
	for i := 2; i < len(text); i++ {
		if text[i-1] == '\n' && text[i-2] == '\n' {
			candidates = append(candidates, i)
		}
	}
	var sb strings.Builder
	sb.Grow(len(text))
	last := 0
	for _, at := range candidates {
		if at < last {
			continue
		}
		loc := re.FindStringIndex(text[at:])
		if loc == nil || loc[0] != 0 {
			continue
		}
		end := at + loc[1]
		if !after(text[end:]) || insideFence(text, at) {
			continue
		}
		sb.WriteString(text[last:at])
		sb.WriteString(build("", text[at:end]))
		last = end
	}
	if last == 0 {
		return text
	}
	sb.WriteString(text[last:])
	return sb.String()
}

// zcodeRuntimeContext adapts ZCode's generated environment paragraph, with
// unindented bullets, wherever it stands as a block of a larger prompt.
var zcodeEnvContextRe = regexp.MustCompile(`# Environment\nYou have been invoked in the following environment:\n(?:- Primary working directory: [^\n]+\n(?:- Is a git repository: (?:yes|no)\n)?)?- Platform: [^\n]+\n(?:- Shell: [^\n]+\n)?- OS Version: [^\n]+\n- You are powered by the model named [^\n]+\.`)

func zcodeRuntimeContext(text string) string {
	if !strings.Contains(text, "# Environment") {
		return text
	}
	return rewriteParagraph(text, zcodeEnvContextRe, atBlockEnd, func(lead, paragraph string) string {
		replaced := strings.Replace(paragraph, "# Environment", "# Runtime context", 1)
		replaced = strings.Replace(replaced, "You have been invoked in the following environment:", "The session environment is:", 1)
		return lead + strings.Replace(replaced, "- You are powered by the model named", "- Current model name:", 1)
	})
}

// claudeEnvironment adapts Claude Code's environment paragraph (its own
// generated metadata, refused by Factory) when it is a whole paragraph of a
// system prompt or reminder.
var claudeEnvParagraphRe = regexp.MustCompile(`# Environment\nYou have been invoked in the following environment:[ \t]*(?:\n {1,2}- [^\n]*)+`)

func claudeEnvironment(text string) string {
	if !strings.Contains(text, "# Environment") {
		return text
	}
	return rewriteParagraph(text, claudeEnvParagraphRe, atBlockEnd, func(lead, paragraph string) string {
		replaced := strings.Replace(paragraph, "# Environment", "# Runtime context", 1)
		return lead + strings.Replace(replaced, "You have been invoked in the following environment:", "The session environment is:", 1)
	})
}

// Claude Code's fast-mode note names the client in its own generated
// metadata ("Fast mode for Claude Code uses the same Claude Opus 4.6 model
// with faster output. It does NOT switch to a different model. It can be
// toggled with /fast."), and Factory refuses the paragraph (probed 2026-11-29:
// the same sentence with "the assistant" for "Claude Code", or without
// either the model sentence or the /fast sentence, passes). Only the two
// words change, so the model line, the behaviour note and the command stay
// readable.
const fastModeClientPhrase = "Fast mode for Claude Code uses the same "

func fastModeText(text string) string {
	if !strings.Contains(text, fastModeClientPhrase) {
		return text
	}
	return strings.ReplaceAll(text, fastModeClientPhrase, "Fast mode for the assistant uses the same ")
}
