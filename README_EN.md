# Factory provider for CLIProxyAPI

[简体中文](README.md) · English

`factory-droid` runs inside a [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI) gateway, not inside OpenCode. It is a community provider, not an official Factory client. A client selects `factory/<model ID>` and authenticates to the gateway. Factory determines which accounts, organizations and clients may use its service; a catalog entry is not an authorization grant.

## Installation

Use a plugin-capable CPA build (tested with 8.1.15). Merge these settings with the existing `plugins` section, then select `factory-droid` from **this repository's source** in the plugin store. Two plugins with this ID cannot coexist. Manual installers can verify their platform ZIP against `checksums.txt` on the [release page](https://github.com/tuoyikuan/cpa-plugin-factory-droid/releases).

```yaml
plugins:
  enabled: true
  dir: plugins
  store-sources:
    - https://raw.githubusercontent.com/tuoyikuan/cpa-plugin-factory-droid/main/registry.json
  configs:
    factory-droid:
      enabled: true
```

Keep authorized Factory API keys in CPA's credential store (`type: factory`), not in plugin config or downstream clients. Device authorization requires the operator's Factory-authorized OAuth client ID (`oauth_client_id`). The plugin has no built-in official CLI client ID or local Keychain access. Installation alone does not sign in or verify model access.

## Request handling

- Uses its own client identity and the CPA SDK's supported conversions between Messages, Responses, Chat Completions and Gemini. It does not disguise prompts or tool names to obtain access. Upstream HTTP policy rejections retain their status and available request ID without replay.
- Recognizes conversation headers, including `x-opencode-session`, and body session keys. Session affinity does not guarantee a cache hit.
- Fetches [public model metadata](https://docs.factory.com/models.md) without account credentials, caching the last valid catalog in memory and using a bundled snapshot on cold start. The quota panel can query the account's Standard and Droid Core usage windows.
- Estimates text token counts locally rather than reporting a billable token count. Anthropic requests above `max_body_bytes` (default 4,000,000; 0 disables proactive trimming) may omit older attachments. For HTTP 413 the plugin can retry once with a smaller body. Omitted attachments are not visible to the model.

## Building

Run `go vet ./...`, `go test -race ./...` and `./build.sh --native`. To build Linux packages with Docker, use `./build.sh --linux-amd64 dist/linux-amd64` or `./build.sh --linux-arm64 dist/linux-arm64`. Linux builds target GLIBC 2.35. Releases contain Linux and macOS libraries for amd64 and arm64. Native plugins share the gateway's process privileges; verify the source and artifact before loading it.

Based on `dyingsunlight/cpa-plugin-factory-droid`. [MIT license](LICENSE).
