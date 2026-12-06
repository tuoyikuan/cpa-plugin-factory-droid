package main

import (
	"net/url"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

const (
	defaultCatalogURL        = "https://docs.factory.com/models.md"
	defaultCatalogTTLMinutes = 360
	defaultMaxBodyBytes      = 4000000
)

type pluginConfig struct {
	CatalogURL        string   `yaml:"catalog_url"`
	CatalogTTLMinutes *int     `yaml:"catalog_ttl_minutes"`
	IncludeDeprecated bool     `yaml:"include_deprecated"`
	OAuthClientID     string   `yaml:"oauth_client_id"`
	MaxBodyBytes      *int     `yaml:"max_body_bytes"`
	ExtraModels       []string `yaml:"extra_models"`
}

type runtimePluginConfig struct {
	CatalogURL        string
	CatalogTTLMinutes int
	IncludeDeprecated bool
	OAuthClientID     string
	MaxBodyBytes      int
	ExtraModels       []string
}

var (
	pluginCfgMu sync.RWMutex
	pluginCfg   = defaultRuntimePluginConfig()
)

func defaultRuntimePluginConfig() runtimePluginConfig {
	return runtimePluginConfig{
		CatalogURL:        defaultCatalogURL,
		CatalogTTLMinutes: defaultCatalogTTLMinutes,
		IncludeDeprecated: false,
		MaxBodyBytes:      defaultMaxBodyBytes,
	}
}

func currentPluginConfig() runtimePluginConfig {
	pluginCfgMu.RLock()
	cfg := pluginCfg
	pluginCfgMu.RUnlock()
	if len(cfg.ExtraModels) > 0 {
		copied := make([]string, len(cfg.ExtraModels))
		copy(copied, cfg.ExtraModels)
		cfg.ExtraModels = copied
	}
	return cfg
}

func isValidCatalogURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && u.Scheme == "https" && u.User == nil &&
		strings.EqualFold(u.Host, "docs.factory.com") && u.EscapedPath() == "/models.md" &&
		!u.ForceQuery && u.RawQuery == "" && !strings.Contains(raw, "#")
}

func applyPluginConfigYAML(rawYAML []byte) {
	next := defaultRuntimePluginConfig()
	if len(strings.TrimSpace(string(rawYAML))) > 0 {
		var parsed pluginConfig
		if err := yaml.Unmarshal(rawYAML, &parsed); err == nil {
			if u := strings.TrimSpace(parsed.CatalogURL); u != "" && isValidCatalogURL(u) {
				next.CatalogURL = u
			}
			if parsed.CatalogTTLMinutes != nil {
				ttl := *parsed.CatalogTTLMinutes
				if ttl < 0 {
					ttl = 0
				}
				if ttl > 10080 {
					ttl = 10080
				}
				next.CatalogTTLMinutes = ttl
			}
			next.IncludeDeprecated = parsed.IncludeDeprecated
			next.OAuthClientID = strings.TrimSpace(parsed.OAuthClientID)
			if parsed.MaxBodyBytes != nil {
				limit := *parsed.MaxBodyBytes
				if limit < 0 {
					limit = 0
				}
				next.MaxBodyBytes = limit
			}
			for _, item := range parsed.ExtraModels {
				if trimmed := strings.TrimSpace(item); trimmed != "" {
					next.ExtraModels = append(next.ExtraModels, trimmed)
				}
			}
		}
	}

	pluginCfgMu.Lock()
	prev := pluginCfg
	pluginCfg = next
	pluginCfgMu.Unlock()

	if prev.CatalogURL != next.CatalogURL ||
		prev.CatalogTTLMinutes != next.CatalogTTLMinutes ||
		prev.IncludeDeprecated != next.IncludeDeprecated ||
		!stringSlicesEqual(prev.ExtraModels, next.ExtraModels) {
		resetCatalogCache()
	}
}

func stringSlicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func pluginUserAgent() string {
	return "factory-droid-plugin/" + pluginVersion
}

func pluginConfigFields() []map[string]any {
	return []map[string]any{
		{
			"Name":        "catalog_url",
			"Type":        "string",
			"Description": "Public Factory catalog URL (only https://docs.factory.com/models.md is accepted).",
		},
		{
			"Name":        "catalog_ttl_minutes",
			"Type":        "integer",
			"Description": "Refresh interval in minutes for the dynamic model catalog (default: 360; 0 uses built-in snapshot only).",
		},
		{
			"Name":        "include_deprecated",
			"Type":        "boolean",
			"Description": "Include models marked deprecated on the Factory catalog page (default: false).",
		},
		{
			"Name":        "oauth_client_id",
			"Type":        "string",
			"Description": "Operator-owned, Factory-authorized WorkOS OAuth client ID (unset disables OAuth).",
		},
		{
			"Name":        "max_body_bytes",
			"Type":        "integer",
			"Description": "Proactive Anthropic request-body byte budget before trimming older attachments (default: 4000000; 0 disables proactive trimming).",
		},
		{
			"Name":        "extra_models",
			"Type":        "array",
			"Description": "Optional model routes. Use model-id:flavor:api_provider, or a bare model-id with a built-in route.",
		},
	}
}
