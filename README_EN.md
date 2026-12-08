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

- Sends inference requests as Factory's own CLI does (`User-Agent: factory-cli/1.20.0`, `X-Factory-Client: cli`, `X-Client-Version`) and rewrites across Messages, Responses, Chat Completions, and Gemini routes the fixed client metadata Factory's usage policy check refuses (identity lines, environment paragraph, model line, compaction summaries, quoted fixed phrases) and the tool names it refuses; replies and streams give the caller back its own tool names and arguments. A request refused for a declared tool name (403 `content_policy_rejected`) is sent once more with every tool renamed; refused again, the policy rejection is returned as it is, with its status and available request ID. Account and catalog endpoints use the plugin's own identity. Uses the CPA SDK's supported conversions between Messages, Responses, Chat Completions and Gemini.
- Recognizes conversation headers, including `x-opencode-session`, and body session keys. Session affinity does not guarantee a cache hit.
- Fetches [public model metadata](https://docs.factory.com/models.md) without account credentials, caching the last valid catalog in memory and using a bundled snapshot on cold start. The quota panel can query the account's Standard and Droid Core usage windows.
- Estimates text token counts locally rather than reporting a billable token count. Anthropic requests above `max_body_bytes` (default 4,000,000; 0 disables proactive trimming) may omit older attachments. For HTTP 413 the plugin can retry once with a smaller body. Omitted attachments are not visible to the model.

## Building

Run `go vet ./...`, `go test -race ./...` and `./build.sh --native`. To build Linux packages with Docker, use `./build.sh --linux-amd64 dist/linux-amd64` or `./build.sh --linux-arm64 dist/linux-arm64`. Linux builds target GLIBC 2.35. Releases contain Linux and macOS libraries for amd64 and arm64. Native plugins share the gateway's process privileges; verify the source and artifact before loading it.

Based on `dyingsunlight/cpa-plugin-factory-droid`. [MIT license](LICENSE).
