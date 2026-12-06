package main

import (
	"encoding/json"
	"strings"
	"testing"
)

const sampleFactoryModelsMD = `# Available Models

## <span className="provider-heading"><img src="/icon.png" />Anthropic</span>

| Model | Model ID | Multiplier | Reasoning |
| --- | --- | --- | --- |
| Claude Opus 5.5 | ` + "`claude-opus-5-5`" + ` | 1.6× | ` + "`low`, `medium` (default), `high`, `xhigh`, `max`" + ` |
| Claude Opus 5.5 Fast | ` + "`claude-opus-5-5-fast`" + ` | 3.2× | ` + "`low`, `medium` (default), `high`, `xhigh`, `max`" + ` |
| Claude Sonnet 5.5 | ` + "`claude-sonnet-5-5`" + ` | 0.8× | ` + "`off`, `low`, `medium`, `high` (default), `xhigh`, `max`" + ` |
| Claude Opus 4.6 | ` + "`claude-opus-4-6`" + ` | 2× | ` + "`off`, `low`, `medium`, `high` (default), `max`" + ` |
| Claude Sonnet 4.5<sup>‡</sup> | ` + "`claude-sonnet-4-5-20250929`" + ` | 1.2× | ` + "`off` (default), `low`, `medium`, `high`" + ` |
| Claude Future 6 | ` + "`claude-future-6`" + ` | 2× | ` + "`off`, `low`, `high` (default)" + ` |

## <span className="provider-heading">OpenAI</span>

| Model | Model ID | Multiplier | Reasoning |
| --- | --- | --- | --- |
| GPT-6.2 Sol | ` + "`gpt-6.2-sol`" + ` | 0.8× | ` + "`low`, `medium` (default), `high`, `xhigh`, `max`" + ` |
| GPT-6.2 Sol Fast | ` + "`gpt-6.2-sol-fast`" + ` | 1.6× | ` + "`low`, `medium` (default), `high`, `xhigh`, `max`" + ` |
| GPT-6.2 Sol Ultra Fast | ` + "`gpt-6.2-sol-ultrafast`" + ` | 2.4× | ` + "`low`, `medium` (default), `high`, `xhigh`, `max`" + ` |
| GPT-6.1 Sol | ` + "`gpt-6.1-sol`" + ` | 0.8× | ` + "`low`, `medium` (default), `high`, `xhigh`, `max`" + ` |
| GPT-6 Sol | ` + "`gpt-6-sol`" + ` | 0.8× | ` + "`none`, `low`, `medium` (default), `high`, `xhigh`, `max`" + ` |

## <span className="provider-heading">Google</span>

| Model | Model ID | Multiplier | Reasoning |
| --- | --- | --- | --- |
| Gemini 4 Neon<sup>†</sup> | ` + "`gemini-4-neon`" + ` | 0.84× | ` + "`low`, `medium`, `high` (default), `xhigh`" + ` |
| Gemini 4 Hydrogen | ` + "`gemini-4-hydrogen`" + ` | 0.6× | ` + "`low`, `medium`, `high` (default), `xhigh`" + ` |
| Gemini 3.6 Flash<sup>‡</sup> | ` + "`gemini-3.6-flash`" + ` | 0.6× | ` + "`low`, `medium`, `high` (default)" + ` |

## <span className="provider-heading">xAI</span>

| Model | Model ID | Multiplier | Reasoning |
| --- | --- | --- | --- |
| Grok 4.7 | ` + "`grok-4.7`" + ` | 0.8× | ` + "`low`, `medium`, `high` (default), `xhigh`" + ` |

## <span className="provider-heading">Droid Core (Open Models)</span>

| Model | Model ID | Multiplier | Reasoning |
| --- | --- | --- | --- |
| GLM-5.3 | ` + "`glm-5.3`" + ` | 0.56× | ` + "`low`, `high`, `max` (default)" + ` |
| GLM-5.2 | ` + "`glm-5.2`" + ` | 0.56× | ` + "`off`, `high` (default), `max`" + ` |
| Mistral Large 4 | ` + "`mistral-large-4`" + ` | 0.544× | ` + "`off`, `high` (default)" + ` |
| Kimi K3.1 Pro | ` + "`kimi-k3.1-pro`" + ` | 0.8× | ` + "`low`, `high`, `max` (default)" + ` |
| Brand New Open | ` + "`brand-new-open-1`" + ` | 0.2× | ` + "`off`, `low`, `high` (default)" + ` |
| Mistral Future | ` + "`mistral-future-4`" + ` | 0.2× | ` + "`off`, `low`, `high` (default)" + ` |
`

func TestParseFactoryModelsMarkdown(t *testing.T) {
	specs, err := parseFactoryModelsMarkdown([]byte(sampleFactoryModelsMD), false)
	if err != nil {
		t.Fatalf("parseFactoryModelsMarkdown failed: %v", err)
	}

	byID := map[string]modelSpec{}
	for _, s := range specs {
		byID[s.ID] = s
	}

	// Deprecated and ultrafast models are omitted when includeDeprecated=false.
	if _, ok := byID["claude-sonnet-4-5-20250929"]; ok {
		t.Fatal("deprecated model should be excluded by default")
	}
	if _, ok := byID["gemini-3.6-flash"]; ok {
		t.Fatal("deprecated gemini model should be excluded by default")
	}
	if _, ok := byID["gpt-6.2-sol-ultrafast"]; ok {
		t.Fatal("ultrafast model should be excluded from automatic discovery")
	}

	// Verify brand-new discovered models get proper flavor, provider, and reasoning levels.
	futureClaude, ok := byID["claude-future-6"]
	if !ok {
		t.Fatal("expected claude-future-6 to be discovered")
	}
	if futureClaude.Flavor != "anthropic" || futureClaude.APIProvider != "anthropic" {
		t.Fatalf("claude-future-6 route = (%q, %q)", futureClaude.Flavor, futureClaude.APIProvider)
	}
	if futureClaude.Thinking == nil || !futureClaude.Thinking.ZeroAllowed || futureClaude.Thinking.Min != 0 {
		t.Fatalf("claude-future-6 thinking = %+v, want adaptive with ZeroAllowed=true and no budget bounds", futureClaude.Thinking)
	}
	if futureClaude.ContextLength != 0 || futureClaude.MaxCompletionTokens != 0 {
		t.Fatalf("unexpected limits for undocumented model: %+v", futureClaude)
	}

	// Legacy Claude 4.6 preserves budget bounds from capability map.
	opus46 := byID["claude-opus-4-6"]
	if opus46.Thinking == nil || opus46.Thinking.Min == 0 || opus46.Thinking.Max == 0 {
		t.Fatalf("claude-opus-4-6 thinking = %+v, want explicit Min/Max budget", opus46.Thinking)
	}

	// Adaptive-only Opus 5.5 never carries Min/Max and ZeroAllowed=false.
	opus55 := byID["claude-opus-5-5"]
	if opus55.Thinking == nil || opus55.Thinking.ZeroAllowed || opus55.Thinking.Min != 0 {
		t.Fatalf("claude-opus-5-5 thinking = %+v, want adaptive no-zero", opus55.Thinking)
	}

	// Google models route via native Gemini flavor.
	neon := byID["gemini-4-neon"]
	if neon.Flavor != "gemini" || neon.APIProvider != "google" || neon.DisplayName != "Factory / Gemini 4 Neon" {
		t.Fatalf("gemini-4-neon spec = %+v", neon)
	}

	if byID["glm-5.2"].APIProvider != "baseten" || byID["mistral-large-4"].APIProvider != "mistral" {
		t.Fatalf("unexpected core providers: glm52=%q mistral=%q", byID["glm-5.2"].APIProvider, byID["mistral-large-4"].APIProvider)
	}
	for _, id := range []string{"brand-new-open-1", "mistral-future-4"} {
		if _, ok := byID[id]; ok {
			t.Errorf("Core model %q without a known route must not be discovered", id)
		}
	}

	// includeDeprecated=true brings back deprecated entries.
	withDep, err := parseFactoryModelsMarkdown([]byte(sampleFactoryModelsMD), true)
	if err != nil {
		t.Fatalf("parseFactoryModelsMarkdown(includeDeprecated=true): %v", err)
	}
	foundDep := false
	for _, s := range withDep {
		if s.ID == "claude-sonnet-4-5-20250929" {
			foundDep = true
		}
	}
	if !foundDep {
		t.Fatal("expected deprecated model when includeDeprecated=true")
	}
}

func TestParseFactoryModelsMarkdownRejectsInvalidOrDuplicate(t *testing.T) {
	if _, err := parseFactoryModelsMarkdown([]byte("# Empty\n"), false); err == nil {
		t.Fatal("expected error for empty markdown")
	}
	dup := strings.Replace(sampleFactoryModelsMD, "claude-future-6", "claude-opus-5-5", 1)
	if _, err := parseFactoryModelsMarkdown([]byte(dup), false); err == nil {
		t.Fatal("expected error for duplicate model id")
	}
}

func TestPluginConfigYAMLAndExtraModels(t *testing.T) {
	t.Cleanup(func() {
		applyPluginConfigYAML(nil)
		resetCatalogCache()
	})

	cfgYAML := []byte(`
catalog_url: "https://docs.factory.com/models.md"
catalog_ttl_minutes: 120
include_deprecated: true
client_version: "1.25.0"
oauth_client_id: " client_operator_test "
max_body_bytes: 3500000
extra_models:
  - "custom-future-model:responses:openai"
  - "factory/custom-chat-1"
`)
	reqJSON, _ := json.Marshal(map[string]any{"config_yaml": cfgYAML})
	raw, ok := handleRegister(reqJSON)
	if !ok {
		t.Fatalf("handleRegister failed: %s", string(raw))
	}

	cfg := currentPluginConfig()
	if cfg.CatalogTTLMinutes != 120 || !cfg.IncludeDeprecated || cfg.OAuthClientID != "client_operator_test" || cfg.MaxBodyBytes != 3500000 {
		t.Fatalf("unexpected parsed config: %+v", cfg)
	}
	if got := pluginUserAgent(); got != "factory-droid-plugin/"+pluginVersion {
		t.Fatalf("user agent = %q", got)
	}
	for _, field := range pluginConfigFields() {
		if field["Name"] == "client_version" {
			t.Fatal("client_version must not be advertised")
		}
	}

	flavor, upstream, provider, spec := resolveModelRoute("factory/custom-future-model")
	if flavor != "responses" || upstream != "custom-future-model" || provider != "openai" {
		t.Fatalf("custom extra model route = (%q, %q, %q)", flavor, upstream, provider)
	}
	if spec == nil || spec.ContextLength != 0 || spec.MaxCompletionTokens != 0 {
		t.Fatalf("custom extra model spec = %+v, want no advertised limits", spec)
	}

	// Reject non-HTTPS catalog_url and keep default.
	badYAML := []byte(`catalog_url: "http://evil.example/models.md"`)
	applyPluginConfigYAML(badYAML)
	if got := currentPluginConfig().CatalogURL; got != defaultCatalogURL {
		t.Fatalf("expected non-HTTPS catalog_url to be ignored, got %q", got)
	}
}

func TestCatalogURLAllowlist(t *testing.T) {
	for _, raw := range []string{defaultCatalogURL, "https://DOCS.FACTORY.COM/models.md"} {
		if !isValidCatalogURL(raw) {
			t.Errorf("official catalog URL rejected: %s", raw)
		}
	}
	for _, raw := range []string{
		"http://docs.factory.com/models.md",
		"https://docs.factory.com.example/models.md",
		"https://docs.factory.com:443/models.md",
		"https://docs.factory.com./models.md",
		"https://operator@docs.factory.com/models.md",
		"https://docs.factory.com/other.md",
		"https://docs.factory.com/%6dodels.md",
		"https://docs.factory.com/models.md?q=test",
		"https://docs.factory.com/models.md?",
		"https://docs.factory.com/models.md#",
	} {
		if isValidCatalogURL(raw) {
			t.Errorf("unapproved catalog URL accepted: %s", raw)
		}
	}
}

func TestExtraModelsRequireExplicitOrBuiltinRoutes(t *testing.T) {
	applyPluginConfigYAML([]byte(`
extra_models:
  - "factory/claude-sonnet-4-5-20250929"
  - "factory/new-chat:chat:fireworks"
  - "unknown-core-model"
  - "claude-unknown"
  - "gpt-partial:responses"
  - "grok-empty::xai"
  - "invalid-pair:gemini:openai"
  - "invalid-flavor:foo:openai"
  - "extra-part:responses:openai:extra"
`))
	t.Cleanup(func() { applyPluginConfigYAML(nil) })

	if flavor, _, provider, spec := resolveModelRoute("claude-sonnet-4-5-20250929"); flavor != "anthropic" || provider != "anthropic" || spec == nil || spec.ContextLength == 0 {
		t.Fatalf("bare model with built-in route resolved to (%q, %q, %+v)", flavor, provider, spec)
	}
	if flavor, _, provider, spec := resolveModelRoute("new-chat"); flavor != "chat" || provider != "fireworks" || spec == nil {
		t.Fatalf("explicit model route resolved to (%q, %q, %+v)", flavor, provider, spec)
	}
	for _, id := range []string{"unknown-core-model", "claude-unknown", "gpt-partial", "grok-empty", "invalid-pair", "invalid-flavor", "extra-part"} {
		if flavor, upstream, provider, spec := resolveModelRoute("factory/" + id); flavor != "" || upstream != id || provider != "" || spec != nil {
			t.Errorf("unregistered model resolved to (%q, %q, %q, %+v), want only bare ID", flavor, upstream, provider, spec)
		}
	}
}
