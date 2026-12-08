package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	defaultFactoryBaseURL         = "https://api.factory.ai"
	workosAuthEndpoint            = "https://api.workos.com/user_management/authenticate"
	workosDeviceAuthorizeEndpoint = "https://api.workos.com/user_management/authorize/device"
	factoryWhoamiEndpoint         = "https://api.factory.ai/api/cli/whoami"
	factoryBillingLimitsEndpoint  = "https://api.factory.ai/api/billing/limits"
	tokenRefreshSkewWindow        = 3 * time.Minute
)

// A fingerprint blocks reuse of the first-party OAuth client without supplying its ID.
const firstPartyOAuthClientFingerprint = "0d51dd5fab9d2dca8abac7c46bc486d341e9f1027c2deb8da32bf2a2f49256a2"

// factoryAuthFile is the JSON structure stored in auths/factory*.json.
type factoryAuthFile struct {
	Type          string `json:"type"`
	OAuthProvider string `json:"oauth_provider,omitempty"`
	Source        string `json:"source,omitempty"`
	OAuthClientID string `json:"oauth_client_id,omitempty"`
	APIKey        string `json:"api_key,omitempty"`       // static fk-... key
	AccessToken   string `json:"access_token,omitempty"`  // standalone WorkOS JWT
	RefreshToken  string `json:"refresh_token,omitempty"` // standalone WorkOS refresh token
	OrgID         string `json:"org_id,omitempty"`        // optional X-Factory-Org-Id
	BaseURL       string `json:"base_url,omitempty"`      // optional override (e.g. https://prem.factory.ai)
	Label         string `json:"label,omitempty"`
	Email         string `json:"email,omitempty"`
	UserID        string `json:"user_id,omitempty"`
	Prefix        string `json:"prefix,omitempty"`
	ProxyURL      string `json:"proxy_url,omitempty"`
	Disabled      bool   `json:"disabled,omitempty"`
}

type droidWhoami struct {
	Region          string `json:"region,omitempty"`
	InferenceRegion string `json:"inferenceRegion,omitempty"`
	IsOnPrem        bool   `json:"isOnPrem,omitempty"`
	PremBaseHostV2  string `json:"premBaseHostV2,omitempty"`
	IsEnterprise    bool   `json:"isEnterprise,omitempty"`
	PrincipalKind   string `json:"principalKind,omitempty"`
	OrgID           string `json:"orgId,omitempty"`
	UserID          string `json:"userId,omitempty"`
	Email           string `json:"email,omitempty"`
}

type factoryBillingLimits struct {
	UsesTokenRateLimitsBilling bool   `json:"usesTokenRateLimitsBilling"`
	HasActiveSubscription      bool   `json:"hasActiveSubscription"`
	OveragePreference          string `json:"overagePreference"`
	CanManageOverage           bool   `json:"canManageOverage"`
	ExtraUsageBalanceCents     int64  `json:"extraUsageBalanceCents"`
	ExtraUsageAllowed          bool   `json:"extraUsageAllowed"`
	Limits                     *struct {
		Standard *factoryLimitTier `json:"standard"`
		Core     *factoryLimitTier `json:"core"`
	} `json:"limits"`
}

type factoryLimitTier struct {
	FiveHour *factoryLimitWindow `json:"fiveHour"`
	Weekly   *factoryLimitWindow `json:"weekly"`
	Monthly  *factoryLimitWindow `json:"monthly"`
}

type factoryLimitWindow struct {
	UsedPercent      float64 `json:"usedPercent"`
	WindowEnd        string  `json:"windowEnd"`
	SecondsRemaining *int64  `json:"secondsRemaining"`
}

type workosDeviceStartResponse struct {
	OAuthClientID           string `json:"-"`
	DeviceCode              string `json:"device_code"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	ExpiresIn               int    `json:"expires_in"`
	Interval                int    `json:"interval"`
}

type resolvedCreds struct {
	BearerToken string
	OrgID       string
	BaseURL     string
	ProxyURL    string
	IsAPIKey    bool
	ExpiresAt   time.Time
}

type cachedTokenPair struct {
	AccessToken  string
	RefreshToken string
}

var (
	// standaloneMu serializes single-use WorkOS refresh token rotations.
	standaloneMu         sync.Mutex
	standaloneTokenCache = map[[sha256.Size]byte]cachedTokenPair{}
)

func isFactoryAuthFile(cfg factoryAuthFile, reqProvider string) bool {
	t := strings.ToLower(strings.TrimSpace(cfg.Type))
	if t == "factory" || strings.HasPrefix(t, "factory-") {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(cfg.OAuthProvider), "factory") {
		return true
	}
	p := strings.ToLower(strings.TrimSpace(reqProvider))
	return p == "factory" || strings.HasPrefix(p, "factory-")
}

func isTrustedFactoryOrigin(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.User != nil || u.Host != u.Hostname() || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return false
	}
	switch strings.ToLower(u.Hostname()) {
	case "api.factory.ai", "api.eu.factory.ai", "prem.factory.ai", "prem.eu.factory.ai":
		return true
	default:
		return false
	}
}

func normalizeFactoryBaseURL(raw string) string {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if isTrustedFactoryOrigin(raw) {
		return raw
	}
	return defaultFactoryBaseURL
}

func parseJWTClaims(token string) (exp time.Time, orgID, email, sub string) {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return time.Time{}, "", "", ""
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return time.Time{}, "", "", ""
	}
	var claims struct {
		Exp           int64  `json:"exp"`
		ExternalOrgID string `json:"external_org_id"`
		OrgID         string `json:"org_id"`
		Email         string `json:"email"`
		Sub           string `json:"sub"`
	}
	if json.Unmarshal(payloadBytes, &claims) != nil {
		return time.Time{}, "", "", ""
	}
	if claims.Exp > 0 {
		exp = time.Unix(claims.Exp, 0).UTC()
	}
	org := strings.TrimSpace(claims.ExternalOrgID)
	if org == "" {
		org = strings.TrimSpace(claims.OrgID)
	}
	return exp, org, strings.TrimSpace(claims.Email), strings.TrimSpace(claims.Sub)
}

func parseJWTExpiryAndOrg(token string) (time.Time, string) {
	exp, org, _, _ := parseJWTClaims(token)
	return exp, org
}

func configuredOAuthClientID() (string, error) {
	clientID := currentPluginConfig().OAuthClientID
	if clientID == "" {
		return "", errors.New("factory: OAuth is disabled; configure oauth_client_id with an operator-owned, Factory-authorized client ID or use an fk- API key")
	}
	sum := sha256.Sum256([]byte(clientID))
	if hex.EncodeToString(sum[:]) == firstPartyOAuthClientFingerprint {
		return "", errors.New("factory: the Factory Droid CLI OAuth client ID cannot be used; configure an operator-owned, Factory-authorized client ID")
	}
	return clientID, nil
}

func workosStartDeviceFlow(hostCallbackID string) (workosDeviceStartResponse, error) {
	clientID, err := configuredOAuthClientID()
	if err != nil {
		return workosDeviceStartResponse{}, err
	}
	form := url.Values{
		"client_id": {clientID},
	}
	headers := http.Header{
		"Content-Type": {"application/x-www-form-urlencoded"},
		"Accept":       {"application/json"},
		"User-Agent":   {pluginUserAgent()},
	}
	resp, err := hostHTTPDo(hostCallbackID, http.MethodPost, workosDeviceAuthorizeEndpoint, headers, []byte(form.Encode()))
	if err != nil {
		return workosDeviceStartResponse{}, fmt.Errorf("factory: workos device authorize failed: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return workosDeviceStartResponse{}, fmt.Errorf("factory: workos device authorize returned HTTP %d", resp.StatusCode)
	}
	var parsed workosDeviceStartResponse
	if err := json.Unmarshal(resp.Body, &parsed); err != nil || strings.TrimSpace(parsed.DeviceCode) == "" {
		return workosDeviceStartResponse{}, errors.New("factory: invalid workos device authorize response")
	}
	if parsed.ExpiresIn <= 0 {
		parsed.ExpiresIn = 600
	}
	if parsed.Interval <= 0 {
		parsed.Interval = 5
	}
	parsed.OAuthClientID = clientID
	return parsed, nil
}

func workosPollDeviceFlow(hostCallbackID, deviceCode, loginClientID string) (status, accessToken, refreshToken, errMsg string, err error) {
	clientID, configErr := configuredOAuthClientID()
	if configErr != nil {
		return "", "", "", "", configErr
	}
	if loginClientID != clientID {
		return "", "", "", "", errors.New("factory: login session does not match oauth_client_id; start a new OAuth login")
	}
	form := url.Values{
		"grant_type":  {"urn:ietf:params:oauth:grant-type:device_code"},
		"device_code": {deviceCode},
		"client_id":   {clientID},
	}
	headers := http.Header{
		"Content-Type": {"application/x-www-form-urlencoded"},
		"Accept":       {"application/json"},
		"User-Agent":   {pluginUserAgent()},
	}
	resp, errHTTP := hostHTTPDo(hostCallbackID, http.MethodPost, workosAuthEndpoint, headers, []byte(form.Encode()))
	if errHTTP != nil {
		return "", "", "", "", fmt.Errorf("factory: workos device poll failed: %w", errHTTP)
	}
	var parsed struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		Error        string `json:"error"`
	}
	_ = json.Unmarshal(resp.Body, &parsed)

	if resp.StatusCode >= 200 && resp.StatusCode < 300 && strings.TrimSpace(parsed.AccessToken) != "" {
		return "success", strings.TrimSpace(parsed.AccessToken), strings.TrimSpace(parsed.RefreshToken), "", nil
	}

	errCode := strings.ToLower(strings.TrimSpace(parsed.Error))
	switch errCode {
	case "authorization_pending", "slow_down":
		if resp.StatusCode == http.StatusBadRequest || (resp.StatusCode == http.StatusTooManyRequests && errCode == "slow_down") {
			return "pending", "", "", "", nil
		}
	case "expired_token":
		return "error", "", "", "Login code expired. Please start a new Factory login.", nil
	case "access_denied":
		return "error", "", "", "Factory authorization was denied by user.", nil
	}

	return "error", "", "", fmt.Sprintf("WorkOS error (HTTP %d)", resp.StatusCode), nil
}

func factoryAccountHeaders(bearerToken, orgID string) http.Header {
	headers := http.Header{
		"Authorization": {"Bearer " + strings.TrimSpace(bearerToken)},
		"Accept":        {"application/json"},
		"User-Agent":    {pluginUserAgent()},
	}
	if orgID = strings.TrimSpace(orgID); orgID != "" {
		headers.Set("X-Factory-Org-Id", orgID)
	}
	return headers
}

func fetchFactoryWhoami(hostCallbackID, bearerToken string) (*droidWhoami, error) {
	_, orgID := parseJWTExpiryAndOrg(bearerToken)
	headers := factoryAccountHeaders(bearerToken, orgID)
	resp, err := hostHTTPDo(hostCallbackID, http.MethodGet, factoryWhoamiEndpoint, headers, nil)
	if err != nil {
		return nil, fmt.Errorf("factory: whoami request failed: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("factory: whoami returned HTTP %d", resp.StatusCode)
	}
	var whoami droidWhoami
	if err := json.Unmarshal(resp.Body, &whoami); err != nil {
		return nil, fmt.Errorf("factory: parse whoami response: %w", err)
	}
	return &whoami, nil
}

func fetchFactoryBillingLimits(hostCallbackID string, creds resolvedCreds) (*factoryBillingLimits, error) {
	orgID := creds.OrgID
	if creds.IsAPIKey {
		orgID = ""
	}
	headers := factoryAccountHeaders(creds.BearerToken, orgID)
	resp, err := credentialHTTPDo(hostCallbackID, creds.ProxyURL, http.MethodGet, factoryBillingLimitsEndpoint, headers, nil)
	if err != nil {
		return nil, fmt.Errorf("factory: billing limits request failed: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("factory: billing limits returned HTTP %d", resp.StatusCode)
	}
	var limits factoryBillingLimits
	if err := json.Unmarshal(resp.Body, &limits); err != nil {
		return nil, fmt.Errorf("factory: parse billing limits response: %w", err)
	}
	return &limits, nil
}

func workosRefreshTokens(hostCallbackID, clientID, refreshToken, proxyURL string) (newAccess, newRefresh string, err error) {
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshToken},
		"client_id":     {clientID},
	}
	headers := http.Header{
		"Content-Type": {"application/x-www-form-urlencoded"},
		"Accept":       {"application/json"},
		"User-Agent":   {pluginUserAgent()},
	}
	resp, err := credentialHTTPDo(hostCallbackID, proxyURL, http.MethodPost, workosAuthEndpoint, headers, []byte(form.Encode()))
	if err != nil {
		return "", "", fmt.Errorf("factory: workos refresh request failed: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", fmt.Errorf("factory: workos refresh returned HTTP %d", resp.StatusCode)
	}
	var parsed struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	if err := json.Unmarshal(resp.Body, &parsed); err != nil || strings.TrimSpace(parsed.AccessToken) == "" {
		return "", "", errors.New("factory: invalid workos refresh response")
	}
	if strings.TrimSpace(parsed.RefreshToken) == "" {
		parsed.RefreshToken = refreshToken
	}
	return strings.TrimSpace(parsed.AccessToken), strings.TrimSpace(parsed.RefreshToken), nil
}

func tokenCacheKey(clientID, token string) [sha256.Size]byte {
	return sha256.Sum256([]byte(clientID + "\x00" + token))
}

func resolveCredentials(authCfg factoryAuthFile, hostCallbackID string) (resolvedCreds, *factoryAuthFile, error) {
	proxyURL := strings.TrimSpace(authCfg.ProxyURL)
	if key := strings.TrimSpace(authCfg.APIKey); key != "" {
		if !strings.HasPrefix(key, "fk-") || len(key) <= len("fk-") {
			return resolvedCreds{}, nil, errors.New("factory: api_key must be an fk- API key")
		}
		return resolvedCreds{
			BearerToken: key,
			BaseURL:     normalizeFactoryBaseURL(authCfg.BaseURL),
			ProxyURL:    proxyURL,
			IsAPIKey:    true,
			ExpiresAt:   time.Now().UTC().Add(365 * 24 * time.Hour),
		}, nil, nil
	}

	if strings.EqualFold(strings.TrimSpace(authCfg.Source), "keychain") {
		return resolvedCreds{}, nil, errors.New("factory: Keychain credentials are not supported; use an fk- API key or complete a configured OAuth login")
	}

	token := strings.TrimSpace(authCfg.AccessToken)
	refreshToken := strings.TrimSpace(authCfg.RefreshToken)
	if token == "" && refreshToken == "" {
		return resolvedCreds{}, nil, errors.New("factory: no credentials; use an fk- API key or complete a configured OAuth login")
	}
	clientID, err := configuredOAuthClientID()
	if err != nil {
		return resolvedCreds{}, nil, err
	}
	if strings.TrimSpace(authCfg.OAuthClientID) != clientID {
		return resolvedCreds{}, nil, errors.New("factory: credentials do not match oauth_client_id; complete a new OAuth login")
	}

	standaloneMu.Lock()
	defer standaloneMu.Unlock()

	var oldRefreshKey [sha256.Size]byte
	if refreshToken != "" {
		oldRefreshKey = tokenCacheKey(clientID, refreshToken)
		if cached, ok := standaloneTokenCache[oldRefreshKey]; ok {
			token = cached.AccessToken
			refreshToken = cached.RefreshToken
		}
	}

	exp, jwtOrg := parseJWTExpiryAndOrg(token)
	var updatedCfg *factoryAuthFile
	now := time.Now().UTC()
	if (token == "" || (!exp.IsZero() && !now.Add(tokenRefreshSkewWindow).Before(exp))) && refreshToken != "" {
		newAccess, newRefresh, errRefresh := workosRefreshTokens(hostCallbackID, clientID, refreshToken, proxyURL)
		if errRefresh != nil {
			return resolvedCreds{}, nil, errRefresh
		}
		token = newAccess
		exp, jwtOrg = parseJWTExpiryAndOrg(token)

		pair := cachedTokenPair{
			AccessToken:  newAccess,
			RefreshToken: newRefresh,
		}
		standaloneTokenCache[oldRefreshKey] = pair

		copyCfg := authCfg
		copyCfg.Type = "factory"
		copyCfg.OAuthProvider = "factory"
		copyCfg.AccessToken = newAccess
		copyCfg.RefreshToken = newRefresh
		updatedCfg = &copyCfg
	}
	if !exp.IsZero() && !now.Before(exp) {
		return resolvedCreds{}, nil, errors.New("factory: expired OAuth access token; complete a new OAuth login")
	}
	orgID := strings.TrimSpace(authCfg.OrgID)
	if orgID == "" {
		orgID = jwtOrg
	}
	return resolvedCreds{
		BearerToken: token,
		OrgID:       orgID,
		BaseURL:     normalizeFactoryBaseURL(authCfg.BaseURL),
		ProxyURL:    proxyURL,
		ExpiresAt:   exp,
	}, updatedCfg, nil
}

func buildFactoryAuthFileFromTokens(hostCallbackID, accessToken, refreshToken, customLabel, customBaseURL, customOrgID, oauthClientID string) (string, factoryAuthFile, *droidWhoami) {
	_, jwtOrg, jwtEmail, jwtSub := parseJWTClaims(accessToken)
	whoami, _ := fetchFactoryWhoami(hostCallbackID, accessToken)

	orgID := strings.TrimSpace(customOrgID)
	if orgID == "" && whoami != nil {
		orgID = strings.TrimSpace(whoami.OrgID)
	}
	if orgID == "" {
		orgID = jwtOrg
	}

	baseURL := strings.TrimSpace(customBaseURL)
	if baseURL == "" && whoami != nil {
		baseURL = strings.TrimSpace(whoami.PremBaseHostV2)
	}
	baseURL = normalizeFactoryBaseURL(baseURL)

	email := jwtEmail
	userID := jwtSub
	if whoami != nil {
		if strings.TrimSpace(whoami.Email) != "" {
			email = strings.TrimSpace(whoami.Email)
		}
		if strings.TrimSpace(whoami.UserID) != "" {
			userID = strings.TrimSpace(whoami.UserID)
		}
	}

	label := strings.TrimSpace(customLabel)
	if label == "" {
		if email != "" {
			label = "Factory Droid (" + email + ")"
		} else if userID != "" {
			label = "Factory Droid (" + truncateText(userID, 16) + ")"
		} else {
			label = "Factory Droid (OAuth)"
		}
	}

	slugSource := firstNonEmpty(email, userID, orgID, generateRandomHex(6))
	fileName := sanitizeAuthFileName("factory-" + slugSource)

	cfg := factoryAuthFile{
		Type:          "factory",
		OAuthProvider: "factory",
		OAuthClientID: oauthClientID,
		AccessToken:   strings.TrimSpace(accessToken),
		RefreshToken:  strings.TrimSpace(refreshToken),
		OrgID:         orgID,
		BaseURL:       baseURL,
		Label:         label,
		Email:         email,
		UserID:        userID,
	}
	return fileName, cfg, whoami
}

func sanitizeAuthFileName(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimSuffix(s, ".json")
	s = strings.TrimSuffix(s, ".JSON")
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z':
			b.WriteRune(r)
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '-' || r == '_' || r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	clean := strings.Trim(b.String(), "-._")
	for strings.Contains(clean, "..") {
		clean = strings.ReplaceAll(clean, "..", "-")
	}
	for strings.Contains(clean, "--") {
		clean = strings.ReplaceAll(clean, "--", "-")
	}
	if clean == "" {
		clean = "factory-" + generateRandomHex(6)
	}
	if !strings.HasPrefix(clean, "factory") {
		clean = "factory-" + clean
	}
	if len(clean) > 64 {
		clean = strings.TrimRight(clean[:64], "-._")
	}
	return clean + ".json"
}

func generateRandomHex(numBytes int) string {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
