package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestCredentialHTTPClientEmptyInherits(t *testing.T) {
	client, err := credentialHTTPClient("")
	if err != nil {
		t.Fatalf("empty proxy_url returned error: %v", err)
	}
	if client != nil {
		t.Fatalf("empty proxy_url returned non-nil client: %v", client)
	}
}

func TestCredentialHTTPClientInvalidProxyRedactsSecret(t *testing.T) {
	const secret = "super-secret-proxy-pass"
	_, err := credentialHTTPClient("ftp://user:" + secret + "@127.0.0.1:10808")
	if err == nil {
		t.Fatal("expected error for unsupported proxy scheme")
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("error leaked proxy secret: %v", err)
	}
}

func TestCredentialHTTPDoAndStreamUseProxy(t *testing.T) {
	var proxyHits atomic.Int32
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHits.Add(1)
		if r.Header.Get("X-Test") != "yes" {
			t.Errorf("missing forwarded header X-Test")
		}
		if r.URL.Path == "/stream" {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprint(w, "data: {\"ok\":1}\n\ndata: [DONE]\n\n")
			return
		}
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"echo":` + fmt.Sprintf("%q", string(body)) + `}`))
	}))
	defer proxySrv.Close()

	// Non-streaming request routes through the credential proxy.
	resp, err := credentialHTTPDo("", proxySrv.URL, http.MethodPost, "http://upstream.invalid/nonstream", http.Header{"X-Test": {"yes"}}, []byte("hello"))
	if err != nil {
		t.Fatalf("credentialHTTPDo: %v", err)
	}
	if resp.StatusCode != http.StatusOK || string(resp.Body) != `{"echo":"hello"}` {
		t.Fatalf("unexpected non-stream response: status=%d body=%s", resp.StatusCode, resp.Body)
	}

	// Streaming request routes through the same cached proxy client and drains cleanly.
	status, _, src, err := credentialHTTPDoStream("", proxySrv.URL, http.MethodPost, "http://upstream.invalid/stream", http.Header{"X-Test": {"yes"}}, []byte("hi"))
	if err != nil {
		t.Fatalf("credentialHTTPDoStream: %v", err)
	}
	defer func() { _ = src.close() }()
	if status != http.StatusOK {
		t.Fatalf("stream status = %d, want 200", status)
	}
	var collected strings.Builder
	for {
		chunk, errRead := src.read()
		if errRead != nil {
			t.Fatalf("stream read: %v", errRead)
		}
		collected.Write(chunk.Payload)
		if chunk.Error != "" {
			t.Fatalf("stream chunk error: %s", chunk.Error)
		}
		if chunk.Done {
			break
		}
	}
	if !strings.Contains(collected.String(), `data: {"ok":1}`) || !strings.Contains(collected.String(), "data: [DONE]") {
		t.Fatalf("unexpected stream output: %q", collected.String())
	}
	if hits := proxyHits.Load(); hits != 2 {
		t.Fatalf("proxyHits = %d, want 2", hits)
	}
}
