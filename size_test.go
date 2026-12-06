package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
)

func TestTrimAttachmentsForBudgetAnthropicPreservesNewestMessageAndCacheControl(t *testing.T) {
	bigImg := strings.Repeat("A", 5000)
	payload := []byte(`{
		"model":"claude-opus-5-5",
		"messages":[
			{
				"role":"user",
				"content":[
					{"type":"text","text":"old screenshot"},
					{"type":"image","cache_control":{"type":"ephemeral"},"source":{"type":"base64","media_type":"image/png","data":"` + bigImg + `"}}
				]
			},
			{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Read","input":{"path":"a.png"}}]},
			{
				"role":"user",
				"content":[{
					"type":"tool_result",
					"tool_use_id":"t1",
					"content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + bigImg + `"}}]
				}]
			},
			{
				"role":"user",
				"content":[
					{"type":"image","source":{"type":"base64","media_type":"image/png","data":"newest-1"}},
					{"type":"image","source":{"type":"base64","media_type":"image/png","data":"newest-2"}}
				]
			}
		]
	}`)

	trimmed, count := trimAttachmentsForBudget("anthropic", payload, 1500)
	if count != 2 {
		t.Fatalf("trimmed count = %d, want 2", count)
	}
	got := string(trimmed)
	if strings.Contains(got, bigImg) {
		t.Fatal("expected old base64 images to be replaced")
	}
	if !strings.Contains(got, "newest-1") || !strings.Contains(got, "newest-2") {
		t.Fatal("expected all images in the most recent message with attachments to be preserved")
	}
	if !strings.Contains(got, `"cache_control":{"type":"ephemeral"}`) {
		t.Fatal("expected cache_control to migrate to replacement text block")
	}
	if !strings.Contains(got, `"tool_use_id":"t1"`) {
		t.Fatal("expected tool_result pairing to be preserved")
	}
}

func TestTrimAttachmentsForRetryAllFlavors(t *testing.T) {
	big := strings.Repeat("B", 2000)

	cases := []struct {
		flavor  string
		payload string
		keep    string
	}{
		{
			flavor:  "responses",
			payload: `{"input":[{"role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,` + big + `"}]},{"role":"user","content":[{"type":"input_image","image_url":"newest"}]}]}`,
			keep:    "newest",
		},
		{
			flavor:  "chat",
			payload: `{"messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,` + big + `"}}]},{"role":"user","content":[{"type":"image_url","image_url":{"url":"newest"}}]}]}`,
			keep:    "newest",
		},
		{
			flavor:  "gemini",
			payload: `{"contents":[{"role":"user","parts":[{"inlineData":{"mimeType":"image/png","data":"` + big + `"}}]},{"role":"user","parts":[{"inlineData":{"mimeType":"image/png","data":"newest"}}]}]}`,
			keep:    "newest",
		},
	}

	for _, tc := range cases {
		t.Run(tc.flavor, func(t *testing.T) {
			trimmed, count := trimAttachmentsForRetry(tc.flavor, []byte(tc.payload))
			if count != 1 {
				t.Fatalf("count = %d, want 1", count)
			}
			s := string(trimmed)
			if strings.Contains(s, big) {
				t.Fatalf("%s: old image still present", tc.flavor)
			}
			if !strings.Contains(s, tc.keep) {
				t.Fatalf("%s: newest image missing", tc.flavor)
			}
			if !strings.Contains(s, leftOutAttachmentText) {
				t.Fatalf("%s: replacement placeholder missing", tc.flavor)
			}
		})
	}
}

func TestInferenceRejectionsAreNotRetried(t *testing.T) {
	applyPluginConfigYAML([]byte("oauth_client_id: fixture_client\n"))
	t.Cleanup(func() { applyPluginConfigYAML(nil) })
	payload := []byte(`{"tools":[{"name":"Bash","description":"Run this command"}],"messages":[{"role":"user","content":"# Harness"}]}`)
	cases := []struct {
		name      string
		status    int
		body      string
		code      string
		requestID string
	}{
		{"factory policy", 403, `{"code":"content_policy_rejected","detail":"blocked","requestId":"req_policy"}`, "request_scoped", "req_policy"},
		{"nested provider policy", 400, `{"code":"invalid_request_error","error":{"type":"reasoning_effort_policy_rejected","message":"blocked","request_id":"req_nested"}}`, "request_scoped", "req_nested"},
		{"forbidden JSON", 403, `{"code":"no_active_subscription","message":"forbidden"}`, "request_scoped", "req_header"},
		{"forbidden text", 403, "Forbidden", "request_scoped", "req_header"},
		{"unauthorized", 401, `{"code":"invalid_token"}`, "authentication_error", "req_header"},
		{"unsupported beta", 400, "Unexpected value(s) `future-beta` for the `anthropic-beta` header.", "request_scoped", "req_header"},
	}
	for _, mode := range []struct {
		name, accept string
		stream       bool
	}{{"json", "application/json", false}, {"stream", "text/event-stream", true}} {
		for _, tc := range cases {
			t.Run(mode.name+"/"+tc.name, func(t *testing.T) {
				var calls int
				req := executorRPCRequest{
					Payload: payload, StorageJSON: []byte(`{"type":"factory","oauth_client_id":"fixture_client","access_token":"fixture_token"}`),
					Headers: http.Header{"Anthropic-Beta": {"future-beta"}},
				}
				_, _, rejection := executeInference(req, "anthropic", "claude-opus-5-5", "anthropic", payload, mode.stream,
					func(_ string, headers http.Header, body []byte) (hostHTTPResponse, error) {
						calls++
						if headers.Get("Accept") != mode.accept || headers.Get("Anthropic-Beta") != "future-beta" {
							t.Errorf("request headers changed: %v", headers)
						}
						if got := at(t, decodeObject(t, body), "tools", 0, "name"); got != "Bash" {
							t.Errorf("request tool name = %v", got)
						}
						return hostHTTPResponse{StatusCode: tc.status, Body: []byte(tc.body), Headers: http.Header{"x-request-id": {"req_header"}}}, nil
					})
				if calls != 1 || rejection == nil {
					t.Fatalf("calls=%d; rejection=%+v", calls, rejection)
				}
				var envelope pluginabi.Envelope
				if err := json.Unmarshal(classifiedErrorEnvelope(*rejection), &envelope); err != nil || envelope.Error == nil {
					t.Fatalf("invalid RPC rejection: %+v (%v)", envelope, err)
				}
				e := envelope.Error
				if e.Code != tc.code || e.StatusCode() != tc.status || e.Retryable || e.IsCredentialScoped() ||
					(tc.code == "request_scoped" && !e.IsRequestScoped()) || !strings.Contains(e.Message, "request_id="+tc.requestID) {
					t.Fatalf("RPC rejection lost scope, status or request ID: %+v", e)
				}
			})
		}
	}
}

func TestOnlyPayloadTooLargeCanRetry(t *testing.T) {
	const model = "gemini-4-neon"
	payload := []byte(`{"contents":[{"role":"user","parts":[{"text":"old"},{"inlineData":{"data":"` + strings.Repeat("A", 512) + `"}}]},{"role":"user","parts":[{"inlineData":{"data":"new"}}]}]}`)
	prepared, err := prepareUpstreamBody("gemini", payload, model, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range []string{"payload_too_large", "content_policy_rejected"} {
		t.Run(code, func(t *testing.T) {
			calls := 0
			_, _, rejection := sendInference("gemini", prepared, nil, "", 0,
				func(_ string, _ http.Header, body []byte) (hostHTTPResponse, error) {
					calls++
					retry := calls > 1
					if !strings.HasPrefix(string(body), `{"model":"`+model+`"`) || strings.Contains(string(body), strings.Repeat("A", 512)) == retry {
						t.Errorf("unexpected Gemini body on attempt %d: %s", calls, body)
					}
					if !strings.Contains(string(body), `"data":"new"`) {
						t.Errorf("latest attachment missing: %s", body)
					}
					return hostHTTPResponse{StatusCode: 413, Body: []byte(`{"code":"` + code + `","request_id":"req_413"}`)}, nil
				})
			wantCalls := 1
			if code == "payload_too_large" {
				wantCalls = 2
			}
			if calls != wantCalls || rejection == nil || rejection.HTTPStatus != 413 || rejection.Code != "request_scoped" ||
				!strings.Contains(rejection.Message, "request_id=req_413") {
				t.Fatalf("calls=%d; rejection=%+v", calls, rejection)
			}
		})
	}
}
