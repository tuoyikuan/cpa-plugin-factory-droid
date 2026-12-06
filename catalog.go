package main

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	catalogRetryBackoff = 5 * time.Minute
	minCatalogProviders = 3
	minCatalogModels    = 15
)

var (
	catalogMu          sync.RWMutex
	catalogCached      []modelSpec
	catalogByID        map[string]modelSpec
	catalogFetchedAt   time.Time
	catalogLastAttempt time.Time
)

var (
	htmlTagRe    = regexp.MustCompile(`<[^>]+>`)
	backtickRe   = regexp.MustCompile("`([^`]+)`")
	modelIDValid = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{1,127}$`)
)

func resetCatalogCache() {
	catalogMu.Lock()
	catalogCached = nil
	catalogByID = nil
	catalogFetchedAt = time.Time{}
	catalogLastAttempt = time.Time{}
	catalogMu.Unlock()
}

func activeCatalogSpecs() []modelSpec {
	cfg := currentPluginConfig()

	catalogMu.RLock()
	cached := catalogCached
	catalogMu.RUnlock()

	var base []modelSpec
	if len(cached) > 0 {
		base = cached
	} else {
		base = builtinSnapshotSpecs(cfg.IncludeDeprecated)
	}
	return appendExtraModels(base, cfg.ExtraModels)
}

func lookupCatalogSpec(upstreamModel string) (modelSpec, bool) {
	key := strings.ToLower(strings.TrimSpace(upstreamModel))
	if key == "" {
		return modelSpec{}, false
	}

	catalogMu.RLock()
	if spec, ok := catalogByID[key]; ok {
		catalogMu.RUnlock()
		return spec, true
	}
	catalogMu.RUnlock()

	for _, s := range activeCatalogSpecs() {
		if strings.EqualFold(s.ID, key) {
			return s, true
		}
	}
	return modelSpec{}, false
}

// refreshCatalogIfNeeded synchronizes Factory's live model catalog via the
// host HTTP bridge so CPA's proxy-url and transport policies are respected.
func refreshCatalogIfNeeded(hostCallbackID string, force bool) {
	if strings.TrimSpace(hostCallbackID) == "" {
		return
	}
	cfg := currentPluginConfig()
	if cfg.CatalogTTLMinutes <= 0 || !isValidCatalogURL(cfg.CatalogURL) {
		return
	}

	ttl := time.Duration(cfg.CatalogTTLMinutes) * time.Minute
	now := time.Now().UTC()

	catalogMu.Lock()
	if !force {
		if !catalogFetchedAt.IsZero() && now.Sub(catalogFetchedAt) < ttl {
			catalogMu.Unlock()
			return
		}
		if !catalogLastAttempt.IsZero() && now.Sub(catalogLastAttempt) < catalogRetryBackoff {
			catalogMu.Unlock()
			return
		}
	}
	catalogLastAttempt = now
	catalogMu.Unlock()

	headers := http.Header{
		"Accept":     {"text/markdown, text/plain;q=0.9, */*;q=0.5"},
		"User-Agent": {pluginUserAgent()},
	}
	resp, err := hostHTTPDo(hostCallbackID, http.MethodGet, cfg.CatalogURL, headers, nil)
	if err != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 || len(resp.Body) == 0 {
		return
	}

	specs, errParse := parseFactoryModelsMarkdown(resp.Body, cfg.IncludeDeprecated)
	if errParse != nil || len(specs) < minCatalogModels {
		return
	}

	index := make(map[string]modelSpec, len(specs))
	for _, s := range specs {
		index[strings.ToLower(s.ID)] = s
	}

	catalogMu.Lock()
	catalogCached = specs
	catalogByID = index
	catalogFetchedAt = time.Now().UTC()
	catalogMu.Unlock()
}

// parseFactoryModelsMarkdown parses Factory's official Available Models
// Markdown document (https://docs.factory.com/models.md) into modelSpecs,
// enriching entries with known wire capability metadata where available.
func parseFactoryModelsMarkdown(raw []byte, includeDeprecated bool) ([]modelSpec, error) {
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	builtinByID := builtinCapabilityMap()

	section := ""
	seenProviders := map[string]struct{}{}
	seenIDs := map[string]struct{}{}
	var out []modelSpec

	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if strings.HasPrefix(line, "## ") {
			heading := strings.TrimSpace(htmlTagRe.ReplaceAllString(strings.TrimPrefix(line, "## "), ""))
			section = classifyCatalogSection(heading)
			continue
		}
		if section == "" || !strings.HasPrefix(line, "|") {
			continue
		}

		cells := splitMarkdownRow(line)
		if len(cells) < 2 {
			continue
		}
		if isMarkdownSeparator(cells) || strings.EqualFold(cells[0], "Model") {
			continue
		}

		modelCol := cells[0]
		idCol := cells[1]
		reasoningCol := ""
		if len(cells) >= 4 {
			reasoningCol = cells[3]
		}

		deprecated := strings.Contains(modelCol, "‡")
		if deprecated && !includeDeprecated {
			continue
		}

		id := extractBacktickValue(idCol)
		if id == "" {
			id = strings.TrimSpace(htmlTagRe.ReplaceAllString(idCol, ""))
		}
		if !modelIDValid.MatchString(id) {
			continue
		}
		lowerID := strings.ToLower(id)
		// Ultrafast tiers require explicit high-cost org opt-in and a distinct
		// service tier; skip them from automatic discovery unless added via extra_models.
		if strings.HasSuffix(lowerID, "-ultrafast") {
			continue
		}
		if _, dup := seenIDs[lowerID]; dup {
			return nil, fmt.Errorf("factory catalog: duplicate model id %q", id)
		}

		displayLabel := cleanDisplayLabel(modelCol)
		if displayLabel == "" {
			displayLabel = id
		}

		spec := buildSpecFromCatalogRow(section, id, displayLabel, reasoningCol, deprecated, builtinByID)
		if spec.Flavor == "" {
			continue
		}

		seenIDs[lowerID] = struct{}{}
		seenProviders[section] = struct{}{}
		out = append(out, spec)
	}

	if len(seenProviders) < minCatalogProviders || len(out) < minCatalogModels {
		return nil, errors.New("factory catalog: parsed document missing required provider tables or models")
	}
	return out, nil
}

func classifyCatalogSection(heading string) string {
	lower := strings.ToLower(strings.TrimSpace(heading))
	switch {
	case strings.Contains(lower, "anthropic"):
		return "anthropic"
	case strings.Contains(lower, "openai"):
		return "openai"
	case strings.Contains(lower, "google"):
		return "google"
	case strings.Contains(lower, "xai"):
		return "xai"
	case strings.Contains(lower, "droid core") || strings.Contains(lower, "open models"):
		return "core"
	default:
		return ""
	}
}

func splitMarkdownRow(line string) []string {
	trimmed := strings.TrimSpace(line)
	trimmed = strings.TrimPrefix(trimmed, "|")
	trimmed = strings.TrimSuffix(trimmed, "|")
	parts := strings.Split(trimmed, "|")
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = strings.TrimSpace(p)
	}
	return out
}

func isMarkdownSeparator(cells []string) bool {
	for _, cell := range cells {
		c := strings.Trim(cell, " :-")
		if c != "" {
			return false
		}
	}
	return len(cells) > 0
}

func extractBacktickValue(cell string) string {
	m := backtickRe.FindStringSubmatch(cell)
	if len(m) >= 2 {
		return strings.TrimSpace(m[1])
	}
	return ""
}

func cleanDisplayLabel(cell string) string {
	s := htmlTagRe.ReplaceAllString(cell, "")
	s = strings.ReplaceAll(s, `\*`, "")
	s = strings.TrimRight(s, "*†‡ ")
	return strings.TrimSpace(s)
}

func buildSpecFromCatalogRow(section, id, displayLabel, reasoningCol string, deprecated bool, builtinByID map[string]modelSpec) modelSpec {
	lowerID := strings.ToLower(id)
	known, hasKnown := builtinByID[lowerID]

	flavor, ownedBy, apiProvider := inferSectionWire(section)
	var contextLen, maxOut int64
	var thinking *thinkingSupport

	if hasKnown {
		flavor = known.Flavor
		ownedBy = known.OwnedBy
		apiProvider = known.APIProvider
		contextLen = known.ContextLength
		maxOut = known.MaxCompletionTokens
		thinking = cloneThinkingSupport(known.Thinking)
	}

	if parsedThinking := parseReasoningColumn(reasoningCol, flavor, lowerID, thinking); parsedThinking != nil {
		thinking = parsedThinking
	}

	return modelSpec{
		ID:                  id,
		DisplayName:         "Factory / " + displayLabel,
		OwnedBy:             ownedBy,
		Flavor:              flavor,
		APIProvider:         apiProvider,
		ContextLength:       contextLen,
		MaxCompletionTokens: maxOut,
		Thinking:            thinking,
		Deprecated:          deprecated,
	}
}

func inferSectionWire(section string) (flavor, ownedBy, apiProvider string) {
	switch section {
	case "anthropic":
		return "anthropic", "anthropic", "anthropic"
	case "openai":
		return "responses", "openai", "openai"
	case "google":
		return "gemini", "google", "google"
	case "xai":
		return "responses", "xai", "xai"
	default:
		return "", "", ""
	}
}

func parseReasoningColumn(col, flavor, lowerID string, existing *thinkingSupport) *thinkingSupport {
	matches := backtickRe.FindAllStringSubmatch(col, -1)
	if len(matches) == 0 {
		return existing
	}
	zeroAllowed := false
	var levels []string
	seen := map[string]struct{}{}
	for _, m := range matches {
		tok := strings.ToLower(strings.TrimSpace(m[1]))
		if tok == "" {
			continue
		}
		if tok == "off" || tok == "none" {
			zeroAllowed = true
			continue
		}
		if _, dup := seen[tok]; dup {
			continue
		}
		seen[tok] = struct{}{}
		levels = append(levels, tok)
	}
	if len(levels) == 0 {
		return existing
	}

	ts := &thinkingSupport{
		ZeroAllowed:    zeroAllowed,
		DynamicAllowed: true,
		Levels:         levels,
	}
	// Preserve explicit budget bounds for legacy budget-thinking Claude models
	// (4.5/4.6), while keeping adaptive-only Claude 4.7+/5.x/Fable models free
	// of Min/Max so CPA never sends budget_tokens to them.
	if existing != nil && existing.Min > 0 && existing.Max > 0 && flavor == "anthropic" && isBudgetClaudeModel(lowerID) {
		ts.Min = existing.Min
		ts.Max = existing.Max
	}
	return ts
}

func isBudgetClaudeModel(lowerID string) bool {
	return strings.Contains(lowerID, "4-5") || strings.Contains(lowerID, "4-6") ||
		strings.Contains(lowerID, "4.5") || strings.Contains(lowerID, "4.6")
}

func cloneThinkingSupport(src *thinkingSupport) *thinkingSupport {
	if src == nil {
		return nil
	}
	cp := *src
	if len(src.Levels) > 0 {
		cp.Levels = make([]string, len(src.Levels))
		copy(cp.Levels, src.Levels)
	}
	return &cp
}

func appendExtraModels(base []modelSpec, extras []string) []modelSpec {
	if len(extras) == 0 {
		return base
	}
	seen := make(map[string]struct{}, len(base))
	out := make([]modelSpec, 0, len(base)+len(extras))
	builtinByID := builtinCapabilityMap()
	for _, s := range base {
		seen[strings.ToLower(s.ID)] = struct{}{}
		out = append(out, s)
	}
	for _, raw := range extras {
		parts := strings.Split(strings.TrimSpace(raw), ":")
		id := strings.TrimPrefix(strings.TrimSpace(parts[0]), modelPrefix)
		if !modelIDValid.MatchString(id) {
			continue
		}
		key := strings.ToLower(id)
		if _, exists := seen[key]; exists {
			continue
		}
		var spec modelSpec
		switch len(parts) {
		case 1:
			known, ok := builtinByID[key]
			if !ok {
				continue
			}
			spec = known
		case 3:
			flavor := strings.ToLower(strings.TrimSpace(parts[1]))
			apiProvider := strings.ToLower(strings.TrimSpace(parts[2]))
			if !isValidModelWire(flavor, apiProvider) {
				continue
			}
			spec = modelSpec{
				ID:          id,
				DisplayName: "Factory / " + id,
				OwnedBy:     apiProvider,
				Flavor:      flavor,
				APIProvider: apiProvider,
			}
		default:
			continue
		}
		out = append(out, spec)
		seen[key] = struct{}{}
	}
	return out
}

func isValidModelWire(flavor, provider string) bool {
	switch flavor {
	case "anthropic":
		return provider == "anthropic" || provider == "fireworks"
	case "responses":
		return provider == "openai" || provider == "xai"
	case "gemini":
		return provider == "google"
	case "chat":
		return provider == "fireworks" || provider == "baseten" || provider == "mistral"
	default:
		return false
	}
}
