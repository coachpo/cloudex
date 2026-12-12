# HTTP API

控制台的写请求和 WebSocket 握手必须携带与 `CLOUDEX_ORIGIN` 一致的 `Origin`。初始化和登录向未登录客户端开放，其他管理操作要求管理员会话。OAuth 回调与容器推理分别验证授权尝试和实例凭据。[健康检查](operations.md#健康检查与排障)不验证 Host 就绪。

## 路由与数据格式

方法、路径、鉴权分组和响应封装以[路由定义](../apps/api/internal/httpapi/router.go)为准。控制台的[请求与类型](../apps/web/lib/api.ts)区分有数据和无响应体的成功结果；[终端](workspace-access.md#web-terminal)使用独立的 WebSocket 协议。

## 按能力查找

- 控制台：[管理员账号](api/admin-account.md) · [SSH 公钥](api/ssh-keys.md) · [接入地址与 Codex 启动配置](api/settings.md)
- Host：[SSH 直连](api/ssh-host.md) · [调度与容量](api/host-scheduling.md) · [默认工作镜像](api/workspace-image.md) · [删除登记](api/host-removal.md)
- Workspace：[创建、操作回执与重试](workspace-lifecycle.md) · [初始授权](api/grant-binding.md) · [在途操作总数](api/operation-summary.md) · [删除与历史](workspace-lifecycle.md#删除与历史) · [保留卷清理](api/retained-volumes.md) · [仓库凭据](api/repository-credentials.md) · [Git 快照](api/git-snapshot.md) · [SSH 与终端准入](workspace-access.md)
- Codex：[授权管理](api/codex-grants.md) · [Workspace 绑定与凭据轮换](api/grant-binding.md) · [容器接入检查](api/gateway-check.md) · [推理网关](api/inference-gateway.md)
