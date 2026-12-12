# HTTP API

控制台的写请求和 WebSocket 握手必须携带与 `CLOUDEX_ORIGIN` 一致的 `Origin`。初始化和登录向未登录客户端开放，其他管理操作要求管理员会话。OAuth 回调与容器推理分别验证授权尝试和实例凭据。[健康检查](operations.md#健康检查与排障)不验证 Host 就绪。

## 路由与数据格式

方法、路径、鉴权分组和响应封装以[路由定义](../apps/api/internal/httpapi/router.go)为准。控制台的[请求与类型](../apps/web/lib/api.ts)区分有数据和无响应体的成功结果；[终端](workspace-access.md#web-terminal)使用独立的 WebSocket 协议。

- [账号](../apps/api/internal/httpapi/auth.go)：初始化成功即建立会话。修改账号须验证当前密码，新密码留空则保留原密码。成功后旧会话失效，调用者须接受新 Cookie。
- [SSH 公钥](../apps/api/internal/httpapi/ssh.go)：整体替换全局列表，空数组撤销全部公钥。下发失败时公钥也已保存并用于新连接的 Gateway 鉴权。[客户端别名与补发](workspace-access.md#ssh-接入信息)
- [接入地址与启动配置](../apps/api/internal/httpapi/settings.go)分组保存。每组 `PUT` 整体替换两项，`PATCH` 只写提供的字段，至少一项。空字符串清除对应设置，`null` 无效。写入原子生效，只回显本次提交的字段；并发修改同一字段时最后提交者生效。SSH 主机名为空时使用绑定地址，新签发的注册材料使用当前 Agent 公开地址。
- 修改[默认工作镜像](../apps/api/internal/store/settings.go)立即影响模板和新建的 Workspace。Host 最近一次盘点的目标是默认镜像和归属该 Host 的未删除 Workspace 使用的镜像。更新默认值后，尚未报告新镜像不代表它不存在。完整 Docker 清单另行查询。[切换镜像](operations.md#默认工作镜像) `ready: false` 仅在未标记 `probe_failed` 时表示镜像缺失。Agent 检查失败不代表 Host 失联。在线且允许放置时，[放置错误](../apps/api/internal/httpapi/router.go)同为 `409`：`HOST_IMAGE_CHECK_FAILED` 表示检查失败；`HOST_INCOMPATIBLE` 既可能尚无报告，也可能已确认缺失。[判定用例](../apps/api/internal/httpapi/hosts_test.go)
- [Host](../apps/api/internal/httpapi/hosts.go)：Cordon 或禁用后仍可调整[磁盘预留](operations.md#主机磁盘预留容量)和[操作并发](operations.md#主机操作并发上限)。
- [Workspace](../apps/api/internal/httpapi/workspaces.go)：创建、操作回执和重试见[生命周期契约](workspace-lifecycle.md)。最近操作列表有条数上限，不能用于计算[在途总数](../apps/api/internal/store/workspaces.go)；总数包含全部排队和运行中的操作，包括保留卷清理。

## Codex 启动配置

配置读取与写入的字段名不同，不能把整个设置响应原样回送。控制台[只提交改动的文件](../apps/web/app/%28console%29/settings/page.tsx)，避免覆盖其他标签页的编辑。[并发写入](../apps/api/internal/httpapi/settings_test.go)

文件大小、禁止字符和顶层保留键以[保存校验](../apps/api/internal/httpapi/settings.go)为准。配置须兼容启动器的 TOML 1.0 和[固定客户端 schema](../apps/api/internal/codexconfig/schema/)，不接受年份零。校验失败时错误指出文件、字段或保留键，两份文件均保持原值。[网关下发](#workspace-推理网关)

## 删除 Host

[删除](../apps/api/internal/httpapi/hosts.go)只接受远程 Host 的登记 ID，不受连接和调度状态限制。内置 `local`、仍有未删除 Workspace 或未完成操作的 Host 不能移除。结果待确认而重新排队的操作仍算未完成。

删除同时清除该登记的凭据、缓存、容量和已删除 Workspace 的关联记录，包括容器记录、操作历史、幂等回执及预留；提交成功后关闭管理连接。其他 Host、全局设置、共享 Codex 授权与远端机器及 Docker 资源均保留。[级联边界](adr/0007-host-removal.md)

原操作 ID 查询返回 `404`，原 Workspace 的操作列表返回空数组，原幂等键无法取回已删除的操作。名称可用于新的 Agent 或 SSH 登记，新登记获得新的 Host ID。登记名称必须唯一，比较时忽略 ASCII 字母的大小写。

事务失败保留原登记、连接与关联记录；响应丢失时先按原 ID 查询登记，再决定是否重试。不存在或已移除的登记返回 `404`。[删除与回查](../apps/api/internal/httpapi/host_delete_test.go)

## 保留卷

[保留卷清单](../apps/api/internal/store/retained_volumes.go)反映控制面保存的删除决定，包含零磁盘预留的 Workspace，不代表卷仍在 Docker 上。以最新清理操作判断失败原因与是否可取消。

[清理](../apps/api/internal/httpapi/retained_volumes.go)须确认原 Workspace ID，支持幂等键。收到 `202` 后通过 `Location` 查询操作；归属 Host 确认项目卷和 SSH 主机密钥卷均已清除或不存在后，才释放剩余磁盘预留并从清单移除记录。失败后可重新提交。

清理只在尚未派发时[可取消](../apps/api/internal/httpapi/retained_volumes_test.go)，成功后保留卷和预留。若派发抢先，即使操作重新排队也会拒绝取消。取消回执丢失时，重读清单或查询原操作。

无保留记录、目标 Host 未登记或归属不符时返回 `404`，清理已排队或执行时返回 `409`。用同一幂等键重试仍能取回原回执，包括清理成功后。

## SSH 直连 Host

[直连接口](../apps/api/internal/httpapi/ssh_hosts.go)区分探测、登记、更新和重连。响应可含地址、用户名和已固定的主机公钥，密码、私钥和私钥口令只写。

- 在用户认证前探测普通主机公钥，须通过独立可信渠道核对指纹。只提供证书的 Host 无法探测，提交证书也不能用于登记。
- 登记时仅向已核验的主机提交登录凭据。登录验证还会检查 Docker，并可能创建缺失的工作网络。密钥变化与认证或 Docker 失败须分开处理。
- 更新凭据须使用原地址、原用户名、核对后的主机公钥和完整新凭据。登记 ID 不变，控制连接重建。
- 重连已在线的 Host 只返回当前状态。先前上线后降级时，在原连接上复查 Docker、保留已有会话；离线或首次盘点未成功时重新建连。[连接恢复](operations.md#ssh-直连)
- 若原登记固定的是证书，控制面按主机密钥变更处理并停止自动重连。通过可信渠道核对普通公钥后再更新凭据。[公钥核验](../apps/api/internal/hostssh/client.go)

## Workspace 仓库凭据

令牌只写；读取只提供配置状态和用户名。[凭据接口](../apps/api/internal/httpapi/repository_credential.go) · [重试和撤销](workspace-lifecycle.md#仓库凭据)

## Workspace Git 快照

[快照接口](../apps/api/internal/httpapi/workspaces.go)读取当前运行容器的[Git 快照](workspace-lifecycle.md#git-快照)。收到 `503` 时，`GIT_SNAPSHOT_FAILED` 表示快照命令失败或结果无法读取，不同于 Host 失联的 `HOST_UNREACHABLE` 和其他运行时调用失败的 `RUNTIME_UNAVAILABLE`。[错误分类](../apps/api/internal/httpapi/git_test.go)

## Codex 授权和绑定

[授权管理](../apps/api/internal/httpapi/grants.go)和[客户端类型](../apps/web/lib/grants.ts)区分授权、授权尝试和实例绑定。管理接口不回传上游令牌或换码材料；账号显示字段不能替代已验证的注册、subject 和适用的上游 workspace。

- 查询授权只读取已保存的信息和引用关系，不访问上游或刷新令牌。运行实例是否就绪须查绑定。
- 发起授权时指定渠道。重新授权还要提供原授权 ID，身份必须与原授权一致。默认为浏览器登录，设备码只适用于 Codex。[ChatGPT 重授权提示](codex-gateway.md#授权身份和刷新)
- 只有发起授权的管理员会话能查询和保存待确认的身份。设备码尝试由控制面轮询，最长有效 15 分钟。
- 原会话手动提交回调 URL 时，地址与 `state` 必须匹配本次尝试。手动与[回环回调](operations.md#配置两条网络路径)共用一次性 `state`；换码成功后仍须查询身份并确认。
- 原会话可取消未过期的设备码尝试并停止轮询。确认保存期间不能再次保存或取消。
- 本地保存失败且未提交时，在有效期内重试原确认即可；成功、身份已存在或授权代次已变化等终态会结束尝试。[身份与刷新](codex-gateway.md#授权身份和刷新)
- 断开先终止本地使用权，再尝试远端撤权。须区分远端已确认与结果未知。
- 删除仍有引用的授权会返回冲突及受影响的 Workspace，先解除绑定。
- 更新或解除绑定都须用读取时的 `ETag` 作为 `If-Match`。解除绑定也会推进版本。同一目标重试返回当前绑定；旧版本要改变目标时返回冲突。
- 绑定前检查目标授权的目录和推理权限。可在[创建 Workspace](../apps/api/internal/httpapi/workspaces.go)时随放置保存初始绑定，也可事后绑定。
- 换绑或轮换都使旧实例凭据失效。轮换本身不改变授权及绑定版本。
- [从容器检查网关](../apps/api/internal/httpapi/gateway_probe.go)只访问控制面启动配置，不发起上游推理。`200` 不是连通证明；按[诊断状态](../apps/api/internal/runtime/gateway_probe.go)判断。[接入检查](codex-gateway.md#接入检查)

## Workspace 推理网关

[网关路由](../apps/api/internal/codexgateway/gateway.go)用绑定到当前运行实例的 Bearer 鉴权。模型目录按授权和固定客户端筛选。启动配置只读控制面保存的原文，不缓存，未配置的文件返回空字符串。

WebSocket 先完成上游握手并再次确认准入，才允许下游升级。提交生成前明确拒绝升级时返回 `426`；HTTP 路径通过 SSE 交付结果，工具续轮须带完整历史。客户端应保持本次启动的运行标识。遇到 `submission_outcome_unknown` 时请求可能已送达，不能自动重放。仅 `response.completed` 确认推理完成。模型能力错误应检查请求中的模型与字段，认证和限流按当前授权处理。[传输、回退和错误契约](codex-gateway.md#流式转发)
