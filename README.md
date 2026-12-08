# Factory provider for CLIProxyAPI

简体中文 · [English](README_EN.md)

`factory-droid` 是运行在 [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI) 网关内的社区插件，不是 OpenCode 客户端插件，也不是 Factory 官方客户端。它为授权的 Factory 接口提供协议转换，以 `factory/<模型 ID>` 对外提供服务。能否调用由 Factory 账号、组织权限和服务条款决定；看到模型不代表获得调用权限。

## 安装与授权

使用支持原生插件的 CPA 构建（验收版本 8.1.15）。Linux 的 `_no-plugin` 包不能加载动态库。将以下配置合并到现有 `plugins` 节点，用管理面板从本仓库的商店源安装 `factory-droid`。不要覆盖已有插件配置或同时加载同 ID 的其他实现。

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

客户端（包括 OpenCode）只需要网关的地址和客户端密钥。Factory 凭据留在网关的 CPA 凭据存储中，通过管理面板导入类型为 `factory` 的已授权 Factory API Key；不要把 key 写进插件配置、聊天或版本库。设备码登录仅适用于持有 Factory 授权 OAuth 客户端 ID 的运营者（`oauth_client_id`）。插件不自带官方 CLI 的客户端 ID，也不读取本机钥匙串。**安装插件不会自动登录或开通额度。**

## 行为与边界

- **请求与拒绝**：推理请求以 droid 客户端的身份发送（`User-Agent: factory-cli/1.20.0`、`X-Factory-Client: cli`、`X-Client-Version`），并在 Messages、Responses、Chat Completions、Gemini 四条路由上改写 Factory 使用策略检查会拒绝的固定客户端元数据（身份行、环境段、模型行、压缩摘要、被引用的固定短语）和被拒绝的工具名；回复与流中的工具名、工具参数会还原成调用方自己的名字。工具名被拒（403 `content_policy_rejected`）且请求声明了工具时，会把全部工具改名后再发一次；再次被拒则原样返回策略拒绝，保留状态码和可用的请求 ID。账号与目录接口使用插件自身身份。
- **OpenCode 与其他客户端**：支持 Messages、Responses、Chat Completions 和 Gemini 格式之间由 CPA SDK 提供的转换；会话头（包括 `x-opencode-session`）或请求体中的会话键用于关联同一会话。会话关联不保证缓存命中。
- **目录与额度**：从 [Factory 公共模型页](https://docs.factory.com/models.md) 获取目录，不附加用户凭据；读取失败保留最近的有效内存目录，冷启动可用内置快照。管理面板可以按凭据查询 Standard / Droid Core 的剩余额度。
- **计数与附件**：`count_tokens` 在本地估算文本，不是官方计费值，也不计图片像素。可用 `max_body_bytes` 配置 Anthropic 历史附件裁剪阈值（默认 4,000,000 字节；0 关闭主动裁剪）。上游返回 HTTP 413 时，只有可缩减旧附件才再发送一次；模型看不到被省略的内容。

## 构建与校验

```sh
go vet ./...
go test -race ./...
./build.sh --native
./build.sh --linux-amd64 dist/linux-amd64
./build.sh --linux-arm64 dist/linux-arm64
```

后两条命令使用 Docker 和 Ubuntu 22.04（GLIBC 2.35）。[Releases](https://github.com/tuoyikuan/cpa-plugin-factory-droid/releases) 提供 Linux 和 macOS 的 amd64 / arm64 包及 `checksums.txt`。插件与网关共享进程权限，应核对来源和校验和后再加载。

源自 `dyingsunlight/cpa-plugin-factory-droid`。[MIT 许可证](LICENSE)。
