# 双渠道 Codex 网关

一份授权可供多个 Workspace 显式绑定。同一部署内的两个 Workspace 可以使用不同渠道。添加授权只建立该身份的记录。限流、权限失败和路由不可用只影响对应授权或请求，管理员可明确选择换绑。[配置与使用](operations.md#codex-网关) · [管理 API](api/codex-grants.md)

## 渠道协议

授权端点、回环地址和上游请求头以[客户端约定](../apps/api/internal/codexupstream/client.go)和各渠道适配器为准。两种浏览器登录都使用 PKCE、一次性 `state` 和精确匹配的回调地址。

- [Sign in with Codex](../apps/api/internal/codexupstream/codex.go) 使用固定版第一方注册，单独标识 Cloudex。验证 ID token 后还要核对 access token 的用户与 workspace，按可信发现结果分别确定目录和推理目标。专属路由缺失或不可信时停止对应环节。
- [Sign in with ChatGPT](../apps/api/internal/codexupstream/chatgpt.go) 以安装为单位标识持有凭据的主机。首次动态注册取得的 client ID 用于重授权、刷新与撤销。核验 nonce、注册、subject、目标资源和实际授权范围；未回显的上游 workspace 保持未知。取得登录身份不等于获得推理权限。

[固定版 Codex 源码](https://github.com/openai/codex/tree/3d86e43b075adeba2193ec5c22ac92f55afd82e6) · [ChatGPT 注册与登录](https://developers.openai.com/siwc/token-sharing-open-source/sign-in) · [ChatGPT 模型与推理](https://developers.openai.com/siwc/token-sharing-open-source/models-and-inference)

模型须同时满足授权目录和固定客户端的编码能力，每次提交仍须核验。ChatGPT 的 HTTP 推理要求不存储响应、使用流和完整输入历史；function/custom 工具使用 namespace 或 `additional_tools`。[预览限制](https://developers.openai.com/siwc/token-sharing-open-source/preview-limitations) · [模型适配](../apps/api/internal/codexupstream/catalog.go)

## 启动配置

[启动器](../docker/workspace-codex.py)先读取当前授权的模型目录，再读取两份全局设置。每次启动使用独立的配置与指令快照；清除后，新进程不继承旧指令，已运行的进程仍使用各自的快照。同一授权代次在容器内共享会话历史。

配置指定的模型不在可用目录中时，默认使用目录第一项。启动器保留已有的环境过滤规则，并把网关令牌加入 Shell 排除项。未绑定 Workspace 的 App Server 可以建立协议连接，但不能发起推理。[设置接口](api/settings.md#codex-启动配置) · [运维](operations.md#配置-codex-启动文件) · [ADR 0008](adr/0008-codex-startup-settings.md)

### 接入检查

[从容器检查网关](../apps/api/internal/runtime/gateway_probe.py)使用当前实例凭据读取启动配置，检查 DNS、连接、适用的 TLS 与代理路由及鉴权。凭据保留在容器内，控制台仅显示诊断和排查入口。模型目录和推理可用性须另用实际 Codex 会话验证。[管理 API](api/gateway-check.md)

## 授权身份和刷新

授权创建后，渠道与身份固定。ChatGPT 重授权时，如果保存了已验证的邮箱，授权链接会用它作为 `login_hint`。邮箱不作为身份依据。重授权确认同一注册、同一 subject，以及适用的上游用户和 workspace 后替换整份授权。选择了其他身份时，本次结果作废。成功替换递增授权代次 `grant_epoch`，已有绑定保留，旧会话上下文失去续写资格。

- [令牌生效时间](../apps/api/internal/codexupstream/identity.go)容许控制面时钟落后两分钟。遇到尚未生效的令牌时，先校准控制面主机或 VM 的时钟。
- 上游返回 `401` 时不重放被拒绝的请求。下一次请求可提前刷新一次，不受最早刷新时间限制，仍遵守临时失败退避。由提前刷新得到的令牌，或刷新失败后仍在使用的令牌，再被拒绝时不再提前刷新。之后正常到期刷新得到的新令牌可独立触发一次提前刷新。
- 同一授权的并发请求共享刷新。正常刷新不终止原身份的流，新握手和新请求使用新令牌。临时失败保留授权；明确失效或可能已经兑换却未确认持久化时要求重新授权。迟到的刷新结果不得覆盖已替换或断开的授权。[刷新边界](../apps/api/internal/codexgateway/tokens.go) · [ChatGPT 会话时效](https://developers.openai.com/siwc/token-sharing-open-source/profiles-and-sessions) · [ChatGPT 刷新错误](https://developers.openai.com/siwc/token-sharing-open-source/errors-and-recovery#refresh-errors)

## 换绑和上下文

`binding_revision` 的事务提交是切换生效点。换绑提交后，旧凭据、旧 WebSocket、在途 SSE 与已排队的生成或工具结果均失去转发权。提交前已交给网络的字节仍可能抵达旧上游，远端计算结果可能未知。

多个 Workspace 共用授权时，换绑只影响所选 Workspace。原授权的工具调用和响应 ID 不能带到新授权；其余 Workspace 仍按原授权的实际状态工作。

Codex 启动器按授权 ID 和授权代次选择容器内的会话空间。同一容器切回同一份授权的同一代次后，重启客户端或重新连接 Desktop 可以打开该授权下原来的会话。重授权使用新的会话空间，容器重建会丢弃原容器的会话文件。

运行实例凭据仅存于容器的临时挂载，控制面持久化其摘要与安装状态。持有实例凭据的进程能在撤销前使用该绑定的推理能力；访问位置无法单凭 Bearer 证明。[实例生命周期](workspace-lifecycle.md#codex-授权和运行实例)

## 流式转发

WebSocket 续写只接受同一连接中的 `previous_response_id`，工具结果还须匹配调用和逻辑会话。HTTP/SSE 须回传完整历史。切回原授权后，同一容器、授权代次和会话下可恢复已获上游完成确认的成对工具调用和结果。旧绑定的未完成调用、孤立结果和其他授权或 Workspace 的引用会被拒绝。中断客户端转发不代表上游已确认中断。

Codex 的[续轮状态](../apps/api/internal/codexgateway/gateway.go)对客户端是不透明的，限于签发时的凭据与线程。已关联具体 turn 的状态不能跨 turn 使用。控制面重启或映射过期后，带旧值的请求不附带该状态继续转发。

生成尚未提交时，上游明确拒绝 Upgrade、返回无效升级响应，或 ChatGPT 握手返回 `403 subscription_sharing_route_not_supported`，网关会用 `426` 让固定版客户端以同一授权和同一模型回退 HTTP/SSE。其他权限失败和限流保留上游语义。已写出生成，或因断线、进程退出而无法确定是否写出时，网关记录该次提交，防止客户端自动改用另一传输重复发出请求。客户端明确引用上一轮交付的响应或工具调用才能推进相关续写。同一 turn 内的压缩收到 `response.completed` 后结束其上下文窗口，只允许一次进入下一窗口的续写。压缩未完成，或重放压缩及其后的续写时，网关仍按提交结果未知拒绝。[固定版 Codex 请求元数据](https://github.com/openai/codex/blob/3d86e43b075adeba2193ec5c22ac92f55afd82e6/codex-rs/core/src/responses_metadata.rs)

上游成功响应缺少 `Content-Type` 时，网关先在有限字节和时限内确认首个 Responses SSE 事件，再以 `text/event-stream` 向客户端转发事件。仅用 SSE 事件名标识的 Responses 事件会补齐客户端所需的 JSON `type`。无法确认流格式时保留提交结果未知的状态。HTTP 和流内错误保留上游错误种类、适用字段和重试信息。只有 `response.completed` 表示完成。流内失败、未完成、中断或提前断流分别保留实际状态，缺少上游 usage 时将用量视为未知。[固定版 Codex 回退逻辑](https://github.com/openai/codex/blob/3d86e43b075adeba2193ec5c22ac92f55afd82e6/codex-rs/core/src/responses_retry.rs) · [上游错误与恢复](https://developers.openai.com/siwc/token-sharing-open-source/errors-and-recovery)

## 上游公开支持边界

- **Sign in with Codex。** 官方文档覆盖在本人远端机器运行官方客户端的登录方式。App Server 文档说明已有本地或开源应用可继续使用其认证，建议迁移到 SIWC，商业或托管服务不在其许可范围内。公开资料对新第三方网关直接复用第一方 Codex 注册、长期持有多个授权并直连 Codex 后端的正式支持未确认。[官方远端登录](https://learn.chatgpt.com/docs/auth#login-on-headless-devices) · [App Server 认证说明](https://learn.chatgpt.com/docs/app-server#auth-endpoints)
- **Sign in with ChatGPT。** SIWC Terms §3.1 覆盖本人控制的远端 runtime，要求本人授权及只用于已连接应用，并限制套餐池化和规避限额。§1 则要求持久化认证令牌保存在本人控制的本地环境，排除远端或托管环境。自托管 VM 指南描述了在浏览器机器完成登录，经 SSH 转移受保护凭据，由 VM 负责刷新。Cloudex 的浏览器回环转发和远端控制面长期保存方式仍需 OpenAI 确认这些规则在该部署形态下的适用范围。[SIWC Terms §1、§3.1](https://openai.com/policies/sign-in-with-chatgpt-terms/) · [自托管 VM 指南](https://developers.openai.com/siwc/token-sharing-open-source/self-hosted-vms)
