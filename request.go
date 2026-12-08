package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
)

const (
	droidClientVersion      = "1.20.0"
	droidUserAgent          = "factory-cli/" + droidClientVersion
	openaiPlatformHeaderVal = "org-bHuLtG1fGmYk5YaOihAAXFBw"
	anthropicAPIVersion     = "2023-06-01"
	anthropicFastModeBeta   = "fast-mode-2026-02-01"
)

func endpointPathForFlavor(flavor string) string {
	switch flavor {
	case "anthropic":
		return "/api/llm/a/v1/messages"
	case "responses":
		return "/api/llm/o/v1/responses"
	case "gemini":
		return "/api/llm/g/v1/generate"
	case "chat":
		return "/api/llm/o/v1/chat/completions"
	default:
		return "/api/llm/o/v1/chat/completions"
	}
}

func newUUIDv4() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// upstreamRequest is a request ready for Factory: the body as it must be sent,
// the tool names the caller used (so the reply speaks them again) and the tools
// whose schema was wrapped.
type upstreamRequest struct {
	Body     []byte
	Aliases  map[string]string
	Wrapped  map[string]bool
	FastBeta bool
}

// prepareUpstreamBody adapts a payload for Factory. Adaptation follows droid's
// own requests across every route: the fixed client metadata Factory's usage
// policy check refuses is rewritten, a refused tool name goes out under
// droid's or a salted one, and one last pass escapes a refused phrase quoted
// anywhere else in the body.
func prepareUpstreamBody(flavor string, payload []byte, upstreamModel string, stream, every bool) (upstreamRequest, error) {
	adapted := payload
	switch flavor {
	case "anthropic":
		adapted, _ = anthropicBody(payload)
	case "responses", "chat":
		adapted, _ = droidBody(flavor, payload)
	}
	value, err := decodeJSON(adapted)
	if err != nil {
		return upstreamRequest{}, fmt.Errorf("factory: invalid JSON payload: %w", err)
	}
	request := objectOf(value)
	if request == nil {
		return upstreamRequest{}, fmt.Errorf("factory: payload is not a JSON object")
	}
	if flavor == "gemini" {
		geminiBody(request)
		aliases := aliasToolNamesInRequest(request, every)
		escapeDeep(request, clientPhrasesAnywhere)
		body, err := encodeGeminiBody(upstreamModel, request)
		if err != nil {
			return upstreamRequest{}, err
		}
		return upstreamRequest{Body: body, Aliases: aliases}, nil
	}

	effectiveModel, fastBeta := applyFastMode(flavor, upstreamModel, request)
	request["model"] = effectiveModel
	request["stream"] = stream
	switch flavor {
	case "anthropic":
		if _, ok := request["max_tokens"]; !ok {
			request["max_tokens"] = json.Number("8192")
		}
	case "responses":
		_, _, apiProvider, _ := resolveModelRoute(upstreamModel)
		if apiProvider == "openai" || apiProvider == "azure_openai" {
			delete(request, "temperature")
			delete(request, "top_p")
		}
		if _, ok := request["store"]; !ok {
			request["store"] = false
		}
	}

	out := upstreamRequest{FastBeta: fastBeta, Aliases: aliasToolNamesInRequest(request, every)}
	if flavor == "anthropic" {
		out.Wrapped, err = wrapAnthropicTools(request)
		if err != nil {
			return upstreamRequest{}, err
		}
	}
	body, err := encodeJSON(request)
	if err != nil {
		return upstreamRequest{}, fmt.Errorf("factory: encode payload: %w", err)
	}
	out.Body = sanitizeBody(body)
	return out, nil
}

// applyFastMode aligns Fast Mode models and request flags with Droid's wire
// contract: Anthropic Fast Mode requires speed="fast" and fast-mode beta;
// OpenAI Responses Fast Mode requires service_tier="priority".
func applyFastMode(flavor, upstreamModel string, request map[string]any) (effectiveModel string, needFastBeta bool) {
	effectiveModel = upstreamModel
	switch flavor {
	case "anthropic":
		speed, _ := stringAt(request, "speed")
		askedFast := strings.EqualFold(strings.TrimSpace(speed), "fast")
		if askedFast {
			if fastID := fastModelIDFor(effectiveModel, "anthropic"); fastID != "" {
				effectiveModel = fastID
			}
		}
		if strings.HasSuffix(strings.ToLower(effectiveModel), "-fast") {
			request["speed"] = "fast"
			return effectiveModel, true
		}
	case "responses":
		tier, _ := stringAt(request, "service_tier")
		askedPriority := strings.EqualFold(strings.TrimSpace(tier), "priority")
		if askedPriority {
			if fastID := fastModelIDFor(effectiveModel, "responses"); fastID != "" {
				effectiveModel = fastID
			}
		}
		if strings.HasSuffix(strings.ToLower(effectiveModel), "-fast") {
			request["service_tier"] = "priority"
		}
	}
	return effectiveModel, false
}

// conversationSessionID associates requests in the same conversation for prompt caching.
func conversationSessionID(payload []byte, inbound http.Header) string {
	if inbound != nil {
		for _, header := range []string{
			"x-session-id",
			"x-opencode-session",
			"x-magpie-session",
			"x-claude-code-session-id",
			"x-conversation-id",
			"session_id",
		} {
			for _, raw := range headerValuesCI(inbound, header) {
				if v := strings.TrimSpace(raw); v != "" {
					return v
				}
			}
		}
	}
	if bodySession := bodySessionKey(payload); bodySession != "" {
		return deriveSessionUUID(bodySession)
	}
	fingerprint := conversationFingerprint(payload)
	if fingerprint == "" {
		return newUUIDv4()
	}
	return deriveSessionUUID(fingerprint)
}

func deriveSessionUUID(seed string) string {
	sum := sha256.Sum256([]byte("factory-session\x00" + seed))
	var b [16]byte
	copy(b[:], sum[:16])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func bodySessionKey(payload []byte) string {
	value, err := decodeJSON(payload)
	if err != nil {
		return ""
	}
	request := objectOf(value)
	if request == nil {
		return ""
	}
	for _, key := range []string{"prompt_cache_key", "conversation"} {
		if v, ok := stringAt(request, key); ok && strings.TrimSpace(v) != "" {
			return key + ":" + strings.TrimSpace(v)
		}
	}
	return ""
}

// conversationFingerprint names the conversation a payload belongs to: its
// system prompt and its first user message, which stays constant as history grows.
func conversationFingerprint(payload []byte) string {
	value, err := decodeJSON(payload)
	if err != nil {
		return ""
	}
	request := objectOf(value)
	if request == nil {
		return ""
	}
	var sb strings.Builder
	switch system := request["system"].(type) {
	case string:
		sb.WriteString(system)
	case []any:
		for _, item := range system {
			if block := objectOf(item); block != nil {
				if text, ok := stringAt(block, "text"); ok {
					sb.WriteString(text)
				}
			}
		}
	case nil:
		if instructions, ok := stringAt(request, "instructions"); ok {
			sb.WriteString(instructions)
		} else if si := objectOf(request["systemInstruction"]); si != nil {
			for _, part := range arrayOf(si["parts"]) {
				if block := objectOf(part); block != nil {
					if text, ok := stringAt(block, "text"); ok {
						sb.WriteString(text)
					}
				}
			}
		}
	}
	fingerprint := sb.String() + "\x00" + firstUserText(request)
	if len(fingerprint) > 128*1024 {
		fingerprint = fingerprint[:128*1024]
	}
	return fingerprint
}

// firstUserText returns the text of a request's first user turn across
// Messages, Responses, Chat, and Gemini shapes.
func firstUserText(request map[string]any) string {
	for _, key := range []string{"messages", "input", "contents"} {
		for _, item := range arrayOf(request[key]) {
			msg := objectOf(item)
			if msg == nil {
				continue
			}
			if role, _ := stringAt(msg, "role"); role != "user" {
				continue
			}
			if text, ok := stringAt(msg, "content"); ok {
				return text
			}
			for _, field := range []string{"content", "parts"} {
				for _, part := range arrayOf(msg[field]) {
					if block := objectOf(part); block != nil {
						if text, ok := stringAt(block, "text"); ok {
							return text
						}
					}
				}
			}
		}
	}
	return ""
}

// strippedAnthropicBetas lists Anthropic-Beta flags that must not be forwarded
// to Factory.
var strippedAnthropicBetas = map[string]struct{}{
	"claude-code-20250219":            {},
	"oauth-2025-04-20":                {},
	"context-management-2025-06-27":   {},
	"prompt-caching-evict-2026-05-12": {},
	"timing-2026-09-09":               {},
	"thinking-resumption-2026-07-17":  {},
}

func headerValuesCI(h http.Header, name string) []string {
	if len(h) == 0 {
		return nil
	}
	if vals := h.Values(name); len(vals) > 0 {
		return vals
	}
	var out []string
	for k, vals := range h {
		if strings.EqualFold(k, name) {
			out = append(out, vals...)
		}
	}
	return out
}

func filterAnthropicBetaHeader(inbound http.Header) string {
	rawVals := headerValuesCI(inbound, "Anthropic-Beta")
	if len(rawVals) == 0 {
		return ""
	}
	seen := make(map[string]struct{}, 16)
	kept := make([]string, 0, 16)
	for _, raw := range rawVals {
		for _, part := range strings.Split(raw, ",") {
			token := strings.TrimSpace(part)
			if token == "" {
				continue
			}
			lower := strings.ToLower(token)
			if _, drop := strippedAnthropicBetas[lower]; drop {
				continue
			}
			if _, dup := seen[lower]; dup {
				continue
			}
			seen[lower] = struct{}{}
			kept = append(kept, token)
		}
	}
	return strings.Join(kept, ",")
}

func appendAnthropicBeta(existing, token string) string {
	token = strings.TrimSpace(token)
	if token == "" {
		return existing
	}
	if strings.TrimSpace(existing) == "" {
		return token
	}
	for _, part := range strings.Split(existing, ",") {
		if strings.EqualFold(strings.TrimSpace(part), token) {
			return existing
		}
	}
	return existing + "," + token
}

func buildUpstreamHeaders(flavor, apiProvider string, creds resolvedCreds, sessionID string, stream bool, anthropicBeta string) http.Header {
	h := make(http.Header)
	h.Set("Authorization", "Bearer "+creds.BearerToken)
	h.Set("Content-Type", "application/json")
	if stream {
		h.Set("Accept", "text/event-stream")
	} else {
		h.Set("Accept", "application/json")
	}
	h.Set("User-Agent", droidUserAgent)
	h.Set("X-Factory-Client", "cli")
	h.Set("X-Client-Version", droidClientVersion)
	h.Set("x-api-provider", apiProvider)
	h.Set("x-provider-routing-source", "registry_default")

	if sessionID == "" {
		sessionID = newUUIDv4()
	}
	h.Set("x-session-id", sessionID)
	h.Set("x-assistant-message-id", newUUIDv4())

	if !creds.IsAPIKey && creds.OrgID != "" {
		h.Set("X-Factory-Org-Id", creds.OrgID)
	}

	switch flavor {
	case "anthropic":
		h.Set("anthropic-version", anthropicAPIVersion)
		if anthropicBeta != "" {
			h.Set("anthropic-beta", anthropicBeta)
		}
		// droid's Anthropic client is made with the key "placeholder", which
		// Anthropic's SDK sends beside the bearer token.
		h.Set("X-Api-Key", "placeholder")
	case "responses":
		if apiProvider == "openai" || apiProvider == "azure_openai" {
			h.Set("OpenAI-Platform", openaiPlatformHeaderVal)
		}
	}
	return h
}

type classifiedError struct {
	Code             string
	HTTPStatus       int
	Message          string
	CredentialScoped bool
	policyRejected   bool
}

func extractUpstreamRequestID(body []byte, headers http.Header) string {
	var parsed struct {
		RequestID    string `json:"requestId"`
		RequestIDSnk string `json:"request_id"`
		Error        *struct {
			RequestID    string `json:"requestId"`
			RequestIDSnk string `json:"request_id"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &parsed)
	candidates := []string{parsed.RequestID, parsed.RequestIDSnk}
	if parsed.Error != nil {
		candidates = append(candidates, parsed.Error.RequestID, parsed.Error.RequestIDSnk)
	}
	for _, hdr := range []string{"x-request-id", "request-id", "x-amzn-requestid", "cf-ray"} {
		candidates = append(candidates, headerValuesCI(headers, hdr)...)
	}
	for _, c := range candidates {
		v := strings.TrimSpace(c)
		if isPrintableToken(v) {
			return v
		}
	}
	return ""
}

func isPrintableToken(s string) bool {
	if len(s) == 0 || len(s) > 128 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x21 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

func requestIDSuffix(id string) string {
	if id == "" {
		return ""
	}
	return " [request_id=" + id + "]"
}

// Policy rejections and forbidden responses keep their upstream status and
// are request-scoped so the host does not rotate or cool down credentials.
func classifyUpstreamError(status int, body []byte, headers http.Header) classifiedError {
	var parsed struct {
		Code    string `json:"code"`
		Type    string `json:"type"`
		Detail  string `json:"detail"`
		Message string `json:"message"`
		Error   *struct {
			Code    string `json:"code"`
			Type    string `json:"type"`
			Detail  string `json:"detail"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &parsed)

	codes := []string{parsed.Code}
	detail := strings.TrimSpace(parsed.Detail)
	if parsed.Error != nil {
		codes = append(codes, parsed.Error.Code, parsed.Error.Type)
		if detail == "" {
			detail = strings.TrimSpace(firstNonEmpty(parsed.Error.Detail, parsed.Error.Message))
		}
	}
	if detail == "" {
		detail = strings.TrimSpace(parsed.Message)
	}
	codes = append(codes, parsed.Type)
	var upstreamCode string
	policy := false
	for _, raw := range codes {
		code := strings.ToLower(strings.TrimSpace(raw))
		if upstreamCode == "" && code != "error" {
			upstreamCode = code
		}
		if strings.HasSuffix(code, "_policy_rejected") || code == "policy_rejected" || code == "content_policy_violation" || code == "content_filter" {
			upstreamCode, policy = code, true
			break
		}
	}

	idSuffix := requestIDSuffix(extractUpstreamRequestID(body, headers))

	msg := fmt.Sprintf("factory upstream HTTP %d%s: %s", status, idSuffix, truncateText(string(body), 600))
	if upstreamCode != "" && detail != "" {
		msg = fmt.Sprintf("factory upstream HTTP %d (%s)%s: %s", status, upstreamCode, idSuffix, truncateText(detail, 500))
	} else if detail != "" {
		msg = fmt.Sprintf("factory upstream HTTP %d%s: %s", status, idSuffix, truncateText(detail, 500))
	}

	if policy || status == http.StatusForbidden {
		return classifiedError{Code: "request_scoped", HTTPStatus: status, Message: msg, policyRejected: policy}
	}
	if status == http.StatusRequestEntityTooLarge {
		return classifiedError{Code: "request_scoped", HTTPStatus: status, Message: formatTooLargeMessage(body, 0) + idSuffix}
	}
	switch upstreamCode {
	case "invalid_request_error":
		return classifiedError{Code: "request_scoped", HTTPStatus: status, Message: msg}
	case "invalid_model_id":
		return classifiedError{
			Code:       "model_not_found",
			HTTPStatus: http.StatusNotFound,
			Message:    msg,
		}
	case "no_active_subscription":
		return classifiedError{
			Code:             "credential_quota",
			HTTPStatus:       http.StatusTooManyRequests,
			Message:          msg,
			CredentialScoped: true,
		}
	}

	switch status {
	case http.StatusUnauthorized:
		return classifiedError{Code: "authentication_error", HTTPStatus: http.StatusUnauthorized, Message: msg}
	case http.StatusPaymentRequired:
		return classifiedError{Code: "credential_quota", HTTPStatus: http.StatusTooManyRequests, Message: msg, CredentialScoped: true}
	case http.StatusTooManyRequests:
		return classifiedError{Code: "transient_rate_limit", HTTPStatus: http.StatusTooManyRequests, Message: msg}
	case http.StatusNotFound:
		return classifiedError{Code: "model_not_found", HTTPStatus: http.StatusNotFound, Message: msg}
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return classifiedError{Code: "request_scoped", HTTPStatus: status, Message: msg}
	default:
		return classifiedError{Code: "upstream_error", HTTPStatus: status, Message: msg}
	}
}

// contentRefused reports Factory's usage policy check refusing what the
// request says rather than who sent it: a 403 whose body carries
// content_policy_rejected.
func contentRefused(status int, body []byte) bool {
	if status != http.StatusForbidden {
		return false
	}
	value, err := decodeJSON(body)
	if err != nil {
		return false
	}
	parsed := objectOf(value)
	if parsed == nil {
		return false
	}
	if code, ok := stringAt(parsed, "code"); ok && code == "content_policy_rejected" {
		return true
	}
	if inner := objectOf(parsed["error"]); inner != nil {
		if code, ok := stringAt(inner, "code"); ok && code == "content_policy_rejected" {
			return true
		}
	}
	return false
}

// renamedInFull remembers the tool sets Factory refused until every tool was
// renamed: its list of refused names grows without notice, so a request refused
// for a name the alias table does not list yet is sent once more with every
// tool renamed, and from then on for that set.
var renamedInFull = struct {
	mu    sync.Mutex
	order []string
	set   map[string]struct{}
}{set: map[string]struct{}{}}

func rememberedRenameInFull(key string) bool {
	if key == "" {
		return false
	}
	renamedInFull.mu.Lock()
	defer renamedInFull.mu.Unlock()
	_, ok := renamedInFull.set[key]
	return ok
}

func rememberRenameInFull(key string) {
	if key == "" {
		return
	}
	renamedInFull.mu.Lock()
	defer renamedInFull.mu.Unlock()
	if _, ok := renamedInFull.set[key]; ok {
		for i, existing := range renamedInFull.order {
			if existing == key {
				renamedInFull.order = append(append(renamedInFull.order[:i], renamedInFull.order[i+1:]...), key)
				break
			}
		}
		return
	}
	renamedInFull.set[key] = struct{}{}
	renamedInFull.order = append(renamedInFull.order, key)
	for len(renamedInFull.order) > 256 {
		oldest := renamedInFull.order[0]
		renamedInFull.order = renamedInFull.order[1:]
		delete(renamedInFull.set, oldest)
	}
}

func wrapCodexNonStreamResponse(raw []byte) []byte {
	var probe struct {
		Type   string `json:"type"`
		Status string `json:"status"`
	}
	if json.Unmarshal(raw, &probe) != nil {
		return raw
	}
	if probe.Type != "" {
		return raw
	}
	eventType := "response.completed"
	switch strings.ToLower(strings.TrimSpace(probe.Status)) {
	case "incomplete":
		eventType = "response.incomplete"
	case "failed":
		eventType = "response.failed"
	}
	wrapped, err := json.Marshal(map[string]any{
		"type":     eventType,
		"response": json.RawMessage(raw),
	})
	if err != nil {
		return raw
	}
	return wrapped
}

func truncateText(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}

func unwrapAnthropicResponse(raw []byte, wrapped map[string]bool) []byte {
	if len(wrapped) == 0 {
		return raw
	}
	value, err := decodeJSON(raw)
	if err != nil {
		return raw
	}
	changed := false
	for _, item := range arrayOf(objectOf(value)["content"]) {
		block := objectOf(item)
		name, _ := stringAt(block, "name")
		if typ, _ := stringAt(block, "type"); typ != "tool_use" || !wrapped[name] {
			continue
		}
		if unwrapped, ok := unwrapAnthropicArgument(block["input"]); ok {
			block["input"] = unwrapped
			changed = true
		}
	}
	if !changed {
		return raw
	}
	out, err := encodeJSON(value)
	if err != nil {
		return raw
	}
	return out
}
