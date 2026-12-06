package main

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestFactoryCredentialsExplicitAuthorization(t *testing.T) {
	applyPluginConfigYAML(nil)
	t.Cleanup(func() { applyPluginConfigYAML(nil) })

	creds, updated, err := resolveCredentials(factoryAuthFile{APIKey: " fk-test-key "}, "")
	if err != nil || updated != nil || !creds.IsAPIKey || creds.BearerToken != "fk-test-key" || creds.BaseURL != defaultFactoryBaseURL {
		t.Fatalf("fk- API key did not resolve independently of OAuth: updated = %t, err = %v", updated != nil, err)
	}
	if _, _, err := resolveCredentials(factoryAuthFile{APIKey: "not-a-factory-key"}, ""); err == nil || !strings.Contains(err.Error(), "fk- API key") {
		t.Fatalf("invalid API key error = %v", err)
	}
	if _, _, err := resolveCredentials(factoryAuthFile{Source: "keychain"}, ""); err == nil || !strings.Contains(err.Error(), "Keychain credentials are not supported") {
		t.Fatalf("legacy Keychain error = %v", err)
	}
	if _, err := workosStartDeviceFlow(""); err == nil || !strings.Contains(err.Error(), "configure oauth_client_id") {
		t.Fatalf("unconfigured OAuth start error = %v", err)
	}
	if _, _, _, _, err := workosPollDeviceFlow("", "mock-code", ""); err == nil || !strings.Contains(err.Error(), "configure oauth_client_id") {
		t.Fatalf("unconfigured OAuth poll error = %v", err)
	}
	if _, _, err := resolveCredentials(factoryAuthFile{AccessToken: "mock-token"}, ""); err == nil || !strings.Contains(err.Error(), "configure oauth_client_id") {
		t.Fatalf("unconfigured OAuth credential error = %v", err)
	}
}

func TestFactoryCredentialsBoundToOAuthClient(t *testing.T) {
	applyPluginConfigYAML([]byte("oauth_client_id: client_operator_test"))
	t.Cleanup(func() { applyPluginConfigYAML(nil) })

	if _, _, _, _, err := workosPollDeviceFlow("", "mock-code", "client_other_test"); err == nil || !strings.Contains(err.Error(), "start a new OAuth login") {
		t.Fatalf("OAuth poll for a different client error = %v", err)
	}
	for _, clientID := range []string{"", "client_other_test"} {
		cfg := factoryAuthFile{OAuthClientID: clientID, AccessToken: "mock-token", RefreshToken: "mock-refresh"}
		if _, _, err := resolveCredentials(cfg, ""); err == nil || !strings.Contains(err.Error(), "complete a new OAuth login") {
			t.Errorf("OAuth credential binding error (%q) = %v", clientID, err)
		}
	}

	exp := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	claims := fmt.Sprintf(`{"exp":%d,"org_id":"org_test"}`, exp.Unix())
	token := "mock." + base64.RawURLEncoding.EncodeToString([]byte(claims)) + ".mock"
	creds, updated, err := resolveCredentials(factoryAuthFile{
		OAuthClientID: "client_operator_test", AccessToken: token, RefreshToken: "mock-refresh",
	}, "")
	if err != nil || updated != nil || creds.IsAPIKey || creds.BearerToken != token || creds.OrgID != "org_test" || !creds.ExpiresAt.Equal(exp) {
		t.Fatalf("valid OAuth credential refreshed or failed to resolve: updated = %t, err = %v", updated != nil, err)
	}

	expired := fmt.Sprintf(`{"exp":%d}`, time.Now().Add(-time.Hour).Unix())
	if _, _, err := resolveCredentials(factoryAuthFile{
		OAuthClientID: "client_operator_test", AccessToken: "mock." + base64.RawURLEncoding.EncodeToString([]byte(expired)) + ".mock",
	}, ""); err == nil || !strings.Contains(err.Error(), "expired OAuth access token") {
		t.Fatalf("expired token without refresh credential error = %v", err)
	}
}

func TestFactoryAccountHeadersUsePluginIdentity(t *testing.T) {
	want := http.Header{
		"Authorization":    {"Bearer mock-token"},
		"Accept":           {"application/json"},
		"User-Agent":       {"factory-droid-plugin/" + pluginVersion},
		"X-Factory-Org-Id": {"org_test"},
	}
	if got := factoryAccountHeaders(" mock-token ", " org_test "); !reflect.DeepEqual(got, want) {
		t.Fatalf("account headers = %v, want %v", got, want)
	}
}
