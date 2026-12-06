package main

import "strings"

const modelPrefix = "factory/"

type modelSpec struct {
	ID                  string
	DisplayName         string
	OwnedBy             string
	Flavor              string
	APIProvider         string
	ContextLength       int64
	MaxCompletionTokens int64
	Thinking            *thinkingSupport
	Deprecated          bool
}

type thinkingSupport struct {
	Min            int      `json:"Min,omitempty"`
	Max            int      `json:"Max,omitempty"`
	ZeroAllowed    bool     `json:"ZeroAllowed,omitempty"`
	DynamicAllowed bool     `json:"DynamicAllowed,omitempty"`
	Levels         []string `json:"Levels,omitempty"`
}

type pluginModelInfo struct {
	ID                  string           `json:"ID"`
	Object              string           `json:"Object"`
	Created             int64            `json:"Created"`
	OwnedBy             string           `json:"OwnedBy"`
	Type                string           `json:"Type"`
	DisplayName         string           `json:"DisplayName"`
	Name                string           `json:"Name"`
	ContextLength       int64            `json:"ContextLength,omitempty"`
	MaxCompletionTokens int64            `json:"MaxCompletionTokens,omitempty"`
	Thinking            *thinkingSupport `json:"Thinking,omitempty"`
}

var (
	// Claude 4.7+/5.x/Fable use adaptive thinking (effort levels only) and reject
	// budget_tokens, so Min/Max stay unset.
	claudeAdaptiveThinking = &thinkingSupport{
		ZeroAllowed:    true,
		DynamicAllowed: true,
		Levels:         []string{"low", "medium", "high", "xhigh", "max"},
	}
	claudeAdaptiveNoZeroThinking = &thinkingSupport{
		ZeroAllowed:    false,
		DynamicAllowed: true,
		Levels:         []string{"low", "medium", "high", "xhigh", "max"},
	}
	// Claude 4.5 and 4.6 accept explicit thinking budgets.
	claudeThinking = &thinkingSupport{
		Min:            1024,
		Max:            64000,
		ZeroAllowed:    true,
		DynamicAllowed: true,
		Levels:         []string{"low", "medium", "high", "max"},
	}
	openaiThinking5 = &thinkingSupport{
		ZeroAllowed:    false,
		DynamicAllowed: true,
		Levels:         []string{"low", "medium", "high", "xhigh", "max"},
	}
	openaiThinking6 = &thinkingSupport{
		ZeroAllowed:    true,
		DynamicAllowed: true,
		Levels:         []string{"low", "medium", "high", "xhigh", "max"},
	}
	openaiThinking4 = &thinkingSupport{
		ZeroAllowed:    false,
		DynamicAllowed: true,
		Levels:         []string{"low", "medium", "high", "xhigh"},
	}
	geminiThinking3 = &thinkingSupport{
		ZeroAllowed:    false,
		DynamicAllowed: true,
		Levels:         []string{"low", "medium", "high"},
	}
	geminiThinking4 = &thinkingSupport{
		ZeroAllowed:    false,
		DynamicAllowed: true,
		Levels:         []string{"low", "medium", "high", "xhigh"},
	}
	geminiThinkingMinimal = &thinkingSupport{
		ZeroAllowed:    false,
		DynamicAllowed: true,
		Levels:         []string{"minimal", "low", "medium", "high"},
	}
)

var builtinModels = []modelSpec{
	// Anthropic Messages (/api/llm/a/v1/messages)
	{ID: "claude-fable-5.2", DisplayName: "Factory / Claude Fable 5.2", OwnedBy: "anthropic", Flavor: "anthropic", APIProvider: "anthropic", ContextLength: 867000, MaxCompletionTokens: 128000, Thinking: claudeAdaptiveNoZeroThinking},
	{ID: "claude-fable-5.1", DisplayName: "Factory / Claude Fable 5.1", OwnedBy: "anthropic", Flavor: "anthropic", APIProvider: "anthropic", ContextLength: 867000, MaxCompletionTokens: 128000, Thinking: claudeAdaptiveThinking},
	{ID: "claude-fable-5", DisplayName: "Factory / Claude Fable 5", OwnedBy: "anthropic", Flavor: "anthropic", APIProvider: "anthropic", ContextLength: 867000, MaxCompletionTokens: 128000, Thinking: claudeAdaptiveThinking},
	{ID: "claude-opus-5-5", DisplayName: "Factory / Claude Opus 5.5", OwnedBy: "anthropic", Flavor: "anthropic", APIProvider: "anthropic", ContextLength: 872000, MaxCompletionTokens: 128000, Thinking: claudeAdaptiveNoZeroThinking},
	{ID: "claude-opus-5-5-fast", DisplayName: "Factory / Claude Opus 5.5 Fast", OwnedBy: "anthropic", Flavor: "anthropic", APIProvider: "anthropic", ContextLength: 872000, MaxCompletionTokens: 128000, Thinking: claudeAdaptiveNoZeroThinking},
	{ID: "claude-opus-5", DisplayName: "Factory / Claude Opus 5", OwnedBy: "anthropic", Flavor: "anthropic", APIProvider: "anthropic", ContextLength: 867000, MaxCompletionTokens: 128000, Thinking: claudeAdaptiveThinking},
	{ID: "claude-opus-5-fast", DisplayName: "Factory / Claude Opus 5 Fast", OwnedBy: "anthropic", Flavor: "anthropic", APIProvider: "anthropic", ContextLength: 867000, MaxCompletionTokens: 128000, Thinking: claudeAdaptiveThinking},
	{ID: "claude-opus-4-8", DisplayName: "Factory / Claude Opus 4.8", OwnedBy: "anthropic", Flavor: "anthropic", APIProvider: "anthropic", ContextLength: 867000, MaxCompletionTokens: 128000, Thinking: claudeAdaptiveThinking},
	{ID: "claude-opus-4-8-fast", DisplayName: "Factory / Claude Opus 4.8 Fast", OwnedBy: "anthropic", Flavor: "anthropic", APIProvider: "anthropic", ContextLength: 867000, MaxCompletionTokens: 128000, Thinking: claudeAdaptiveThinking, Deprecated: true},
	{ID: "claude-opus-4-7", DisplayName: "Factory / Claude Opus 4.7", OwnedBy: "anthropic", Flavor: "anthropic", APIProvider: "anthropic", ContextLength: 200000, MaxCompletionTokens: 64000, Thinking: claudeAdaptiveThinking},
	{ID: "claude-opus-4-6", DisplayName: "Factory / Claude Opus 4.6", OwnedBy: "anthropic", Flavor: "anthropic", APIProvider: "anthropic", ContextLength: 200000, MaxCompletionTokens: 64000, Thinking: claudeThinking},
	{ID: "claude-opus-4-5-20251101", DisplayName: "Factory / Claude Opus 4.5", OwnedBy: "anthropic", Flavor: "anthropic", APIProvider: "anthropic", ContextLength: 200000, MaxCompletionTokens: 64000, Thinking: claudeThinking},
	{ID: "claude-sonnet-5-5", DisplayName: "Factory / Claude Sonnet 5.5", OwnedBy: "anthropic", Flavor: "anthropic", APIProvider: "anthropic", ContextLength: 872000, MaxCompletionTokens: 128000, Thinking: claudeAdaptiveThinking},
	{ID: "claude-sonnet-5", DisplayName: "Factory / Claude Sonnet 5", OwnedBy: "anthropic", Flavor: "anthropic", APIProvider: "anthropic", ContextLength: 867000, MaxCompletionTokens: 128000, Thinking: claudeAdaptiveThinking},
	{ID: "claude-sonnet-4-6", DisplayName: "Factory / Claude Sonnet 4.6", OwnedBy: "anthropic", Flavor: "anthropic", APIProvider: "anthropic", ContextLength: 931000, MaxCompletionTokens: 64000, Thinking: claudeThinking},
	{ID: "claude-sonnet-4-5-20250929", DisplayName: "Factory / Claude Sonnet 4.5", OwnedBy: "anthropic", Flavor: "anthropic", APIProvider: "anthropic", ContextLength: 200000, MaxCompletionTokens: 64000, Thinking: claudeThinking, Deprecated: true},
	{ID: "claude-haiku-5-5", DisplayName: "Factory / Claude Haiku 5.5", OwnedBy: "anthropic", Flavor: "anthropic", APIProvider: "anthropic", ContextLength: 872000, MaxCompletionTokens: 128000, Thinking: claudeAdaptiveThinking},
	{ID: "claude-haiku-4-5-20251001", DisplayName: "Factory / Claude Haiku 4.5", OwnedBy: "anthropic", Flavor: "anthropic", APIProvider: "anthropic", ContextLength: 200000, MaxCompletionTokens: 64000, Thinking: claudeThinking},

	// OpenAI & xAI Responses (/api/llm/o/v1/responses)
	{ID: "gpt-6.2-astra", DisplayName: "Factory / GPT-6.2 Astra", OwnedBy: "openai", Flavor: "responses", APIProvider: "openai", ContextLength: 1050000, MaxCompletionTokens: 128000, Thinking: openaiThinking5},
	{ID: "gpt-6.2-astra-fast", DisplayName: "Factory / GPT-6.2 Astra Fast", OwnedBy: "openai", Flavor: "responses", APIProvider: "openai", ContextLength: 1050000, MaxCompletionTokens: 128000, Thinking: openaiThinking5},
	{ID: "gpt-6-astra", DisplayName: "Factory / GPT-6 Astra", OwnedBy: "openai", Flavor: "responses", APIProvider: "openai", ContextLength: 1050000, MaxCompletionTokens: 128000, Thinking: openaiThinking5},
	{ID: "gpt-6.2-sol", DisplayName: "Factory / GPT-6.2 Sol", OwnedBy: "openai", Flavor: "responses", APIProvider: "openai", ContextLength: 1050000, MaxCompletionTokens: 128000, Thinking: openaiThinking5},
	{ID: "gpt-6.2-sol-fast", DisplayName: "Factory / GPT-6.2 Sol Fast", OwnedBy: "openai", Flavor: "responses", APIProvider: "openai", ContextLength: 1050000, MaxCompletionTokens: 128000, Thinking: openaiThinking5},
	{ID: "gpt-6.1-sol", DisplayName: "Factory / GPT-6.1 Sol", OwnedBy: "openai", Flavor: "responses", APIProvider: "openai", ContextLength: 1050000, MaxCompletionTokens: 128000, Thinking: openaiThinking5},
	{ID: "gpt-6-sol", DisplayName: "Factory / GPT-6 Sol", OwnedBy: "openai", Flavor: "responses", APIProvider: "openai", ContextLength: 1050000, MaxCompletionTokens: 128000, Thinking: openaiThinking6},
	{ID: "gpt-6-sol-fast", DisplayName: "Factory / GPT-6 Sol Fast", OwnedBy: "openai", Flavor: "responses", APIProvider: "openai", ContextLength: 1050000, MaxCompletionTokens: 128000, Thinking: openaiThinking6},
	{ID: "gpt-5.6-sol", DisplayName: "Factory / GPT-5.6 Sol", OwnedBy: "openai", Flavor: "responses", APIProvider: "openai", ContextLength: 1050000, MaxCompletionTokens: 128000, Thinking: openaiThinking6},
	{ID: "gpt-5.6-sol-fast", DisplayName: "Factory / GPT-5.6 Sol Fast", OwnedBy: "openai", Flavor: "responses", APIProvider: "openai", ContextLength: 1050000, MaxCompletionTokens: 128000, Thinking: openaiThinking6},
	{ID: "gpt-6-luna", DisplayName: "Factory / GPT-6 Luna", OwnedBy: "openai", Flavor: "responses", APIProvider: "openai", ContextLength: 1050000, MaxCompletionTokens: 128000, Thinking: openaiThinking6},
	{ID: "gpt-6-luna-fast", DisplayName: "Factory / GPT-6 Luna Fast", OwnedBy: "openai", Flavor: "responses", APIProvider: "openai", ContextLength: 1050000, MaxCompletionTokens: 128000, Thinking: openaiThinking6},
	{ID: "gpt-5.6-luna", DisplayName: "Factory / GPT-5.6 Luna", OwnedBy: "openai", Flavor: "responses", APIProvider: "openai", ContextLength: 1050000, MaxCompletionTokens: 128000, Thinking: openaiThinking6},
	{ID: "gpt-6.1-terra", DisplayName: "Factory / GPT-6.1 Terra", OwnedBy: "openai", Flavor: "responses", APIProvider: "openai", ContextLength: 1050000, MaxCompletionTokens: 128000, Thinking: openaiThinking6},
	{ID: "gpt-5.6-terra", DisplayName: "Factory / GPT-5.6 Terra", OwnedBy: "openai", Flavor: "responses", APIProvider: "openai", ContextLength: 1050000, MaxCompletionTokens: 128000, Thinking: openaiThinking6},
	{ID: "gpt-5.5", DisplayName: "Factory / GPT-5.5", OwnedBy: "openai", Flavor: "responses", APIProvider: "openai", ContextLength: 1050000, MaxCompletionTokens: 128000, Thinking: openaiThinking4},
	{ID: "gpt-5.5-fast", DisplayName: "Factory / GPT-5.5 Fast", OwnedBy: "openai", Flavor: "responses", APIProvider: "openai", ContextLength: 1050000, MaxCompletionTokens: 128000, Thinking: openaiThinking4},
	{ID: "gpt-5.5-pro", DisplayName: "Factory / GPT-5.5 Pro", OwnedBy: "openai", Flavor: "responses", APIProvider: "openai", ContextLength: 1050000, MaxCompletionTokens: 128000, Thinking: &thinkingSupport{DynamicAllowed: true, Levels: []string{"medium", "high", "xhigh"}}},
	{ID: "gpt-5.4", DisplayName: "Factory / GPT-5.4", OwnedBy: "openai", Flavor: "responses", APIProvider: "openai", ContextLength: 1050000, MaxCompletionTokens: 128000, Thinking: openaiThinking4},
	{ID: "gpt-5.4-fast", DisplayName: "Factory / GPT-5.4 Fast", OwnedBy: "openai", Flavor: "responses", APIProvider: "openai", ContextLength: 1050000, MaxCompletionTokens: 128000, Thinking: openaiThinking4},
	{ID: "gpt-5.4-mini", DisplayName: "Factory / GPT-5.4 Mini", OwnedBy: "openai", Flavor: "responses", APIProvider: "openai", ContextLength: 400000, MaxCompletionTokens: 128000, Thinking: openaiThinking4},
	{ID: "gpt-5.4-mini-fast", DisplayName: "Factory / GPT-5.4 Mini Fast", OwnedBy: "openai", Flavor: "responses", APIProvider: "openai", ContextLength: 400000, MaxCompletionTokens: 128000, Thinking: openaiThinking4},
	{ID: "gpt-5.3-codex", DisplayName: "Factory / GPT-5.3-Codex", OwnedBy: "openai", Flavor: "responses", APIProvider: "openai", ContextLength: 400000, MaxCompletionTokens: 128000, Thinking: openaiThinking4},
	{ID: "gpt-5.3-codex-fast", DisplayName: "Factory / GPT-5.3-Codex Fast", OwnedBy: "openai", Flavor: "responses", APIProvider: "openai", ContextLength: 400000, MaxCompletionTokens: 128000, Thinking: openaiThinking4},
	{ID: "gpt-5.2", DisplayName: "Factory / GPT-5.2", OwnedBy: "openai", Flavor: "responses", APIProvider: "openai", ContextLength: 400000, MaxCompletionTokens: 128000, Thinking: &thinkingSupport{ZeroAllowed: true, DynamicAllowed: true, Levels: []string{"low", "medium", "high", "xhigh"}}},
	{ID: "grok-4.7", DisplayName: "Factory / Grok 4.7", OwnedBy: "xai", Flavor: "responses", APIProvider: "xai", ContextLength: 500000, MaxCompletionTokens: 63356, Thinking: openaiThinking4},
	{ID: "grok-4.6", DisplayName: "Factory / Grok 4.6", OwnedBy: "xai", Flavor: "responses", APIProvider: "xai", ContextLength: 200000, MaxCompletionTokens: 63356, Thinking: openaiThinking4},
	{ID: "grok-4.5", DisplayName: "Factory / Grok 4.5", OwnedBy: "xai", Flavor: "responses", APIProvider: "xai", ContextLength: 200000, MaxCompletionTokens: 63356, Thinking: geminiThinking3},

	// Google Gemini (/api/llm/g/v1/generate)
	{ID: "gemini-4-neon", DisplayName: "Factory / Gemini 4 Neon", OwnedBy: "google", Flavor: "gemini", APIProvider: "google", ContextLength: 1048576, MaxCompletionTokens: 65536, Thinking: geminiThinking4},
	{ID: "gemini-4-hydrogen", DisplayName: "Factory / Gemini 4 Hydrogen", OwnedBy: "google", Flavor: "gemini", APIProvider: "google", ContextLength: 1000000, MaxCompletionTokens: 65536, Thinking: geminiThinking4},
	{ID: "gemini-4-carbon", DisplayName: "Factory / Gemini 4 Carbon", OwnedBy: "google", Flavor: "gemini", APIProvider: "google", ContextLength: 1000000, MaxCompletionTokens: 65536, Thinking: geminiThinking3},
	{ID: "gemini-4-argon", DisplayName: "Factory / Gemini 4 Argon", OwnedBy: "google", Flavor: "gemini", APIProvider: "google", ContextLength: 1000000, MaxCompletionTokens: 65536, Thinking: geminiThinking3},
	{ID: "gemini-3.1-pro-preview", DisplayName: "Factory / Gemini 3.1 Pro", OwnedBy: "google", Flavor: "gemini", APIProvider: "google", ContextLength: 1000000, MaxCompletionTokens: 65536, Thinking: geminiThinking3},
	{ID: "gemini-3.8-flash", DisplayName: "Factory / Gemini 3.8 Flash", OwnedBy: "google", Flavor: "gemini", APIProvider: "google", ContextLength: 1000000, MaxCompletionTokens: 65536, Thinking: geminiThinking3},
	{ID: "gemini-3.7-flash", DisplayName: "Factory / Gemini 3.7 Flash", OwnedBy: "google", Flavor: "gemini", APIProvider: "google", ContextLength: 1000000, MaxCompletionTokens: 65536, Thinking: geminiThinking3},
	{ID: "gemini-3.6-flash", DisplayName: "Factory / Gemini 3.6 Flash", OwnedBy: "google", Flavor: "gemini", APIProvider: "google", ContextLength: 1000000, MaxCompletionTokens: 65536, Thinking: geminiThinking3, Deprecated: true},
	{ID: "gemini-3.5-flash", DisplayName: "Factory / Gemini 3.5 Flash", OwnedBy: "google", Flavor: "gemini", APIProvider: "google", ContextLength: 1000000, MaxCompletionTokens: 65536, Thinking: geminiThinkingMinimal},
	{ID: "gemini-3-flash-preview", DisplayName: "Factory / Gemini 3 Flash", OwnedBy: "google", Flavor: "gemini", APIProvider: "google", ContextLength: 1000000, MaxCompletionTokens: 65536, Thinking: geminiThinkingMinimal},

	// Droid Core / Open Models (/api/llm/o/v1/chat/completions, except minimax-m2.7 on Anthropic)
	{ID: "inkling", DisplayName: "Factory / Inkling", OwnedBy: "factory", Flavor: "chat", APIProvider: "fireworks", ContextLength: 1040000, MaxCompletionTokens: 32768, Thinking: &thinkingSupport{ZeroAllowed: true, DynamicAllowed: true, Levels: []string{"minimal", "low", "medium", "high", "xhigh", "max"}}},
	{ID: "mistral-large-4", DisplayName: "Factory / Mistral Large 4", OwnedBy: "factory", Flavor: "chat", APIProvider: "mistral", ContextLength: 524288, MaxCompletionTokens: 64000, Thinking: &thinkingSupport{ZeroAllowed: true, DynamicAllowed: true, Levels: []string{"high"}}},
	{ID: "mistral-medium-3.5", DisplayName: "Factory / Mistral Medium 3.5", OwnedBy: "factory", Flavor: "chat", APIProvider: "mistral", ContextLength: 256000, MaxCompletionTokens: 64000, Thinking: &thinkingSupport{ZeroAllowed: true, DynamicAllowed: true, Levels: []string{"high"}}},
	{ID: "glm-5.3-flash", DisplayName: "Factory / GLM-5.3-Flash", OwnedBy: "factory", Flavor: "chat", APIProvider: "fireworks", ContextLength: 1048576, MaxCompletionTokens: 131072, Thinking: &thinkingSupport{DynamicAllowed: true, Levels: []string{"low", "high", "max"}}},
	{ID: "glm-5.3", DisplayName: "Factory / GLM-5.3", OwnedBy: "factory", Flavor: "chat", APIProvider: "fireworks", ContextLength: 1040000, MaxCompletionTokens: 131072, Thinking: &thinkingSupport{DynamicAllowed: true, Levels: []string{"low", "high", "max"}}},
	{ID: "glm-5.2", DisplayName: "Factory / GLM-5.2", OwnedBy: "factory", Flavor: "chat", APIProvider: "baseten", ContextLength: 1040000, MaxCompletionTokens: 131072, Thinking: &thinkingSupport{ZeroAllowed: true, DynamicAllowed: true, Levels: []string{"high", "max"}}},
	{ID: "glm-5.2-fast", DisplayName: "Factory / GLM-5.2 Fast", OwnedBy: "factory", Flavor: "chat", APIProvider: "baseten", ContextLength: 524288, MaxCompletionTokens: 131072, Thinking: &thinkingSupport{ZeroAllowed: true, DynamicAllowed: true, Levels: []string{"high", "max"}}},
	{ID: "kimi-k3.1-pro", DisplayName: "Factory / Kimi K3.1 Pro", OwnedBy: "factory", Flavor: "chat", APIProvider: "fireworks", ContextLength: 1000000, MaxCompletionTokens: 131072, Thinking: &thinkingSupport{DynamicAllowed: true, Levels: []string{"low", "high", "max"}}},
	{ID: "kimi-k3", DisplayName: "Factory / Kimi K3", OwnedBy: "factory", Flavor: "chat", APIProvider: "fireworks", ContextLength: 262144, MaxCompletionTokens: 65536, Thinking: &thinkingSupport{ZeroAllowed: true, DynamicAllowed: true, Levels: []string{"low", "high", "max"}}},
	{ID: "qwen3.8-max", DisplayName: "Factory / Qwen3.8 Max", OwnedBy: "factory", Flavor: "chat", APIProvider: "fireworks", ContextLength: 262144, MaxCompletionTokens: 131072, Thinking: &thinkingSupport{DynamicAllowed: true, Levels: []string{"low", "medium", "xhigh"}}},
	{ID: "nemotron-3.5-super", DisplayName: "Factory / Nemotron 3.5 Super", OwnedBy: "factory", Flavor: "chat", APIProvider: "baseten", ContextLength: 1000000, MaxCompletionTokens: 65536, Thinking: &thinkingSupport{ZeroAllowed: true, DynamicAllowed: true, Levels: []string{"high"}}},
	{ID: "nemotron-3-ultra", DisplayName: "Factory / Nemotron 3 Ultra", OwnedBy: "factory", Flavor: "chat", APIProvider: "baseten", ContextLength: 202000, MaxCompletionTokens: 65536, Thinking: &thinkingSupport{ZeroAllowed: true, DynamicAllowed: true, Levels: []string{"high"}}},
	{ID: "deepseek-v4.1-flash-1017", DisplayName: "Factory / DeepSeek V4.1 Flash 1017", OwnedBy: "factory", Flavor: "chat", APIProvider: "fireworks", ContextLength: 1040000, MaxCompletionTokens: 131072, Thinking: &thinkingSupport{ZeroAllowed: true, DynamicAllowed: true, Levels: []string{"low", "high", "max"}}},
	{ID: "deepseek-v4.1-flash", DisplayName: "Factory / DeepSeek V4.1 Flash", OwnedBy: "factory", Flavor: "chat", APIProvider: "fireworks", ContextLength: 1040000, MaxCompletionTokens: 131072, Thinking: &thinkingSupport{ZeroAllowed: true, DynamicAllowed: true, Levels: []string{"low", "high", "max"}}},
	{ID: "deepseek-v4-flash-0731", DisplayName: "Factory / DeepSeek V4 Flash 0731", OwnedBy: "factory", Flavor: "chat", APIProvider: "fireworks", ContextLength: 200000, MaxCompletionTokens: 32768, Deprecated: true},
	{ID: "deepseek-v4-pro", DisplayName: "Factory / DeepSeek V4 Pro", OwnedBy: "factory", Flavor: "chat", APIProvider: "fireworks", ContextLength: 200000, MaxCompletionTokens: 32768, Deprecated: true},
	{ID: "minimax-m3.1-flash", DisplayName: "Factory / MiniMax M3.1 Flash", OwnedBy: "factory", Flavor: "chat", APIProvider: "fireworks", ContextLength: 1000000, MaxCompletionTokens: 131072, Thinking: openaiThinking5},
	{ID: "minimax-m3", DisplayName: "Factory / MiniMax M3", OwnedBy: "factory", Flavor: "chat", APIProvider: "fireworks", ContextLength: 512000, MaxCompletionTokens: 64000, Thinking: &thinkingSupport{DynamicAllowed: true, Levels: []string{"high"}}},
	{ID: "muse-spark-1.2", DisplayName: "Factory / Muse Spark 1.2", OwnedBy: "factory", Flavor: "chat", APIProvider: "fireworks", ContextLength: 1040000, MaxCompletionTokens: 131072, Thinking: openaiThinking4},
	{ID: "muse-spark-open", DisplayName: "Factory / Muse Spark Open", OwnedBy: "factory", Flavor: "chat", APIProvider: "baseten", ContextLength: 1040000, MaxCompletionTokens: 131072, Thinking: openaiThinking5},
	{ID: "beam-1.0", DisplayName: "Factory / Beam 1.0", OwnedBy: "factory", Flavor: "chat", APIProvider: "baseten", ContextLength: 1048576, MaxCompletionTokens: 32768, Thinking: openaiThinking5},
	{ID: "ergo-1.0", DisplayName: "Factory / Amazon Ergo 1.0", OwnedBy: "factory", Flavor: "chat", APIProvider: "fireworks", ContextLength: 200000, MaxCompletionTokens: 64000, Thinking: openaiThinking5},
	{ID: "minimax-m2.7", DisplayName: "Factory / MiniMax M2.7", OwnedBy: "factory", Flavor: "anthropic", APIProvider: "fireworks", ContextLength: 196600, MaxCompletionTokens: 64000, Thinking: &thinkingSupport{DynamicAllowed: true, Levels: []string{"high"}}, Deprecated: true},
}

func builtinSnapshotSpecs(includeDeprecated bool) []modelSpec {
	out := make([]modelSpec, 0, len(builtinModels))
	for _, s := range builtinModels {
		if s.Deprecated && !includeDeprecated {
			continue
		}
		out = append(out, s)
	}
	return out
}

func builtinCapabilityMap() map[string]modelSpec {
	out := make(map[string]modelSpec, len(builtinModels))
	for _, s := range builtinModels {
		out[strings.ToLower(s.ID)] = s
	}
	return out
}

func allPluginModels() []pluginModelInfo {
	specs := activeCatalogSpecs()
	out := make([]pluginModelInfo, 0, len(specs))
	for _, s := range specs {
		out = append(out, pluginModelInfo{
			ID:                  modelPrefix + s.ID,
			Object:              "model",
			Created:             1764400000,
			OwnedBy:             s.OwnedBy,
			Type:                providerID,
			DisplayName:         s.DisplayName,
			Name:                s.ID,
			ContextLength:       s.ContextLength,
			MaxCompletionTokens: s.MaxCompletionTokens,
			Thinking:            cloneThinkingSupport(s.Thinking),
		})
	}
	return out
}

// resolveModelRoute maps a requested model ID (with or without the "factory/"
// prefix) to the upstream Factory flavor ("anthropic", "responses", "gemini",
// or "chat"), bare upstream model name, x-api-provider header value, and spec.
// An unregistered model has no flavor, provider, or spec.
func resolveModelRoute(rawModel string) (flavor string, upstreamModel string, apiProvider string, spec *modelSpec) {
	upstreamModel = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(rawModel), modelPrefix))
	if found, ok := lookupCatalogSpec(upstreamModel); ok {
		cp := found
		return cp.Flavor, cp.ID, cp.APIProvider, &cp
	}
	return "", upstreamModel, "", nil
}

// fastModelIDFor returns the Fast Mode model ID paired with baseModel when one
// exists in the active catalog on the same wire flavor.
func fastModelIDFor(baseModel, flavor string) string {
	candidate := strings.TrimSpace(baseModel)
	if candidate == "" || strings.HasSuffix(strings.ToLower(candidate), "-fast") {
		return ""
	}
	fastID := candidate + "-fast"
	if spec, ok := lookupCatalogSpec(fastID); ok && spec.Flavor == flavor {
		return spec.ID
	}
	return ""
}
