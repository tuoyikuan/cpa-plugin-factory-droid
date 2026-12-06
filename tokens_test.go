package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestHandleCountTokensFormats(t *testing.T) {
	claudePayload := []byte(`{
		"model":"factory/claude-opus-5-5",
		"system":[{"type":"text","text":"You are a helpful coding assistant."}],
		"messages":[
			{"role":"user","content":[{"type":"text","text":"Explain Go interfaces briefly."}]},
			{"role":"assistant","content":[{"type":"thinking","thinking":"Consider implicit satisfaction."},{"type":"text","text":"Go interfaces are satisfied implicitly."}]}
		],
		"tools":[{"name":"Read","description":"Read a file","input_schema":{"type":"object","properties":{"path":{"type":"string"}}}}]
	}`)

	reqBytes, _ := json.Marshal(executorRPCRequest{
		Model:   "factory/claude-opus-5-5",
		Format:  "claude",
		Payload: claudePayload,
	})
	raw, ok := handleCountTokens(reqBytes)
	if !ok {
		t.Fatalf("handleCountTokens(claude) failed: %s", string(raw))
	}
	var env rpcEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("unmarshal envelope: %v", err)
	}
	var rpcResp struct {
		Payload []byte `json:"Payload"`
	}
	if err := json.Unmarshal(env.Result, &rpcResp); err != nil {
		t.Fatalf("unmarshal result: %v", err)
	}
	var countResp struct {
		InputTokens int64 `json:"input_tokens"`
	}
	if err := json.Unmarshal(rpcResp.Payload, &countResp); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if countResp.InputTokens < 20 || countResp.InputTokens > 500 {
		t.Fatalf("unexpected claude token count: %d", countResp.InputTokens)
	}

	// Gemini format returns totalTokens + promptTokensDetails.
	geminiPayload := []byte(`{
		"systemInstruction":{"parts":[{"text":"Be concise."}]},
		"contents":[{"role":"user","parts":[{"text":"你好，请用一句话介绍自己。"}]}]
	}`)
	reqGem, _ := json.Marshal(executorRPCRequest{
		Model:   "factory/gemini-4-neon",
		Format:  "gemini",
		Payload: geminiPayload,
	})
	rawGem, ok := handleCountTokens(reqGem)
	if !ok {
		t.Fatalf("handleCountTokens(gemini) failed: %s", string(rawGem))
	}
	if err := json.Unmarshal(rawGem, &env); err != nil {
		t.Fatalf("unmarshal gem env: %v", err)
	}
	if err := json.Unmarshal(env.Result, &rpcResp); err != nil {
		t.Fatalf("unmarshal gem result: %v", err)
	}
	var gemResp struct {
		TotalTokens int64 `json:"totalTokens"`
	}
	if err := json.Unmarshal(rpcResp.Payload, &gemResp); err != nil {
		t.Fatalf("unmarshal gem payload: %v", err)
	}
	if gemResp.TotalTokens <= 5 {
		t.Fatalf("unexpected gemini token count: %d", gemResp.TotalTokens)
	}
}

func TestCountTokensSkipsBase64MediaData(t *testing.T) {
	hugeBase64 := strings.Repeat("AAAA", 200000) // 800 KB base64 image
	payload := []byte(`{
		"model":"factory/claude-opus-5-5",
		"messages":[{
			"role":"user",
			"content":[
				{"type":"text","text":"Describe this image."},
				{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + hugeBase64 + `"}}
			]
		}]
	}`)
	val, err := decodeJSON(payload)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	tokens := estimateRequestInputTokens(objectOf(val))
	if tokens > 100 {
		t.Fatalf("base64 media inflated token count: got %d, want < 100", tokens)
	}
}
