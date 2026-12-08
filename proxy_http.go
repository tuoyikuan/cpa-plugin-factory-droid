package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/proxyutil"
)

// httpStreamSource abstracts reading and closing an upstream HTTP response
// stream, whether opened through the CPA host callback bridge or directly
// through a credential-scoped proxy transport.
type httpStreamSource struct {
	read  func() (hostHTTPStreamReadResponse, error)
	close func() error
}

const maxCachedProxyClients = 64

var credentialProxyPool = struct {
	mu      sync.Mutex
	order   []string
	clients map[string]*http.Client
}{clients: make(map[string]*http.Client)}

// credentialHTTPClient returns a cached *http.Client configured with the
// credential's explicit proxy_url, or (nil, nil) when no credential proxy is
// set and the caller should use the CPA host HTTP bridge instead.
func credentialHTTPClient(proxyURL string) (*http.Client, error) {
	trimmed := strings.TrimSpace(proxyURL)
	if trimmed == "" {
		return nil, nil
	}

	credentialProxyPool.mu.Lock()
	if client := credentialProxyPool.clients[trimmed]; client != nil {
		credentialProxyPool.mu.Unlock()
		return client, nil
	}
	credentialProxyPool.mu.Unlock()

	transport, mode, err := proxyutil.BuildHTTPTransport(trimmed)
	if err != nil {
		return nil, fmt.Errorf("factory: invalid credential proxy %s: %w", proxyutil.Redact(trimmed), err)
	}
	if mode == proxyutil.ModeInherit || transport == nil {
		return nil, nil
	}

	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			if len(via) > 0 && !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
				req.Header.Del("Authorization")
				req.Header.Del("X-Api-Key")
			}
			return nil
		},
	}

	credentialProxyPool.mu.Lock()
	defer credentialProxyPool.mu.Unlock()
	if existing := credentialProxyPool.clients[trimmed]; existing != nil {
		transport.CloseIdleConnections()
		return existing, nil
	}
	credentialProxyPool.clients[trimmed] = client
	credentialProxyPool.order = append(credentialProxyPool.order, trimmed)
	for len(credentialProxyPool.order) > maxCachedProxyClients {
		oldest := credentialProxyPool.order[0]
		credentialProxyPool.order = credentialProxyPool.order[1:]
		if evicted := credentialProxyPool.clients[oldest]; evicted != nil {
			if tr, ok := evicted.Transport.(*http.Transport); ok {
				tr.CloseIdleConnections()
			}
			delete(credentialProxyPool.clients, oldest)
		}
	}
	return client, nil
}

func newDirectHTTPRequest(method, targetURL string, headers http.Header, body []byte) (*http.Request, error) {
	var bodyReader io.Reader
	if len(body) > 0 {
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, targetURL, bodyReader)
	if err != nil {
		return nil, err
	}
	for k, vals := range headers {
		copied := make([]string, len(vals))
		copy(copied, vals)
		req.Header[k] = copied
	}
	return req, nil
}

// credentialHTTPDo executes an upstream HTTP request using the credential's
// proxy_url when configured, falling back to the CPA host bridge otherwise.
func credentialHTTPDo(callbackID, proxyURL, method, targetURL string, headers http.Header, body []byte) (hostHTTPResponse, error) {
	client, err := credentialHTTPClient(proxyURL)
	if err != nil {
		return hostHTTPResponse{}, err
	}
	if client == nil {
		return hostHTTPDo(callbackID, method, targetURL, headers, body)
	}
	req, err := newDirectHTTPRequest(method, targetURL, headers, body)
	if err != nil {
		return hostHTTPResponse{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return hostHTTPResponse{}, err
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return hostHTTPResponse{}, err
	}
	return hostHTTPResponse{
		StatusCode: resp.StatusCode,
		Headers:    resp.Header.Clone(),
		Body:       respBody,
	}, nil
}

// credentialHTTPDoStream opens an upstream HTTP stream using the credential's
// proxy_url when configured, falling back to the CPA host bridge otherwise.
func credentialHTTPDoStream(callbackID, proxyURL, method, targetURL string, headers http.Header, body []byte) (int, http.Header, httpStreamSource, error) {
	client, err := credentialHTTPClient(proxyURL)
	if err != nil {
		return 0, nil, httpStreamSource{}, err
	}
	if client == nil {
		resp, errStream := hostHTTPDoStream(callbackID, method, targetURL, headers, body)
		if errStream != nil {
			return 0, nil, httpStreamSource{}, errStream
		}
		streamID := resp.StreamID
		return resp.StatusCode, resp.Headers, httpStreamSource{
			read:  func() (hostHTTPStreamReadResponse, error) { return hostHTTPStreamRead(streamID) },
			close: func() error { return hostHTTPStreamClose(streamID) },
		}, nil
	}
	req, err := newDirectHTTPRequest(method, targetURL, headers, body)
	if err != nil {
		return 0, nil, httpStreamSource{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, httpStreamSource{}, err
	}
	buf := make([]byte, 32*1024)
	src := httpStreamSource{
		read: func() (hostHTTPStreamReadResponse, error) {
			n, errRead := resp.Body.Read(buf)
			if n > 0 {
				payload := bytes.Clone(buf[:n])
				if errors.Is(errRead, io.EOF) {
					return hostHTTPStreamReadResponse{Payload: payload, Done: true}, nil
				}
				if errRead != nil {
					return hostHTTPStreamReadResponse{Payload: payload, Error: errRead.Error(), Done: true}, nil
				}
				return hostHTTPStreamReadResponse{Payload: payload}, nil
			}
			if errors.Is(errRead, io.EOF) {
				return hostHTTPStreamReadResponse{Done: true}, nil
			}
			if errRead != nil {
				return hostHTTPStreamReadResponse{Error: errRead.Error(), Done: true}, nil
			}
			return hostHTTPStreamReadResponse{}, nil
		},
		close: resp.Body.Close,
	}
	return resp.StatusCode, resp.Header.Clone(), src, nil
}
