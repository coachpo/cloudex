# 架构

> **读取时机**：处理涉及生命周期、SSH 凭据或备份恢复的任务之前
> **适用路径**：`apps/api/internal/control/**`、`apps/api/internal/runtime/**`、`apps/api/internal/agentlink/**`、`apps/api/internal/store/workspaces.go`、`apps/api/internal/store/reservations.go`、`apps/api/internal/store/ssh*.go`、`apps/api/internal/hostssh/**`、`apps/api/internal/hostmanager/**`、`apps/api/internal/remote/**`、`apps/api/internal/httpapi/workspaces.go`、`apps/api/internal/httpapi/ssh*.go`、`apps/web/components/lifecycle.tsx`、`apps/web/components/host-ssh-form.tsx`、`docker/workspace-control.py`、`docker/workspace-sshd.sh`、`docker/sshd_config`、`compose.yaml`、`compose.agent.yaml`；其他涉及生命周期、SSH 凭据或备份恢复的任务按主题

Cloudex 由一个控制面管理多台 Docker Host。Agent 模式由 Host 主动连接控制面，SSH 直连模式由控制面登录 Host，通过远端 Docker CLI 访问该机的 Docker socket。两种模式都使用 Host 的本地 socket，工作容器和控制台共享单个可信管理员的信任边界。[领域术语](docs/glossary.md)

## 模块与数据流

仓库有两个单元：[apps/api](apps/api) 是 Go 模块，构建控制面和 Host Agent；[apps/web](apps/web) 是 Next.js 控制台。工作镜像由 [docker](docker) 目录构建，不属于单元。默认 Compose 在控制面宿主运行控制面、本机 Agent 和控制台，远程 Host 运行 Agent 或由控制面经 SSH 直连。[控制面 Compose](compose.yaml) · [远程 Agent Compose](compose.agent.yaml)

| 模块 | 职责与边界 |
|---|---|
| [Web 控制台](apps/web) | 提供 Host 管理、Workspace 放置与生命周期、SSH 接入、终端和 Git 快照。浏览器向同源控制面发起请求。 |
| [控制面入口](apps/api/cmd/server)与 [HTTP API](apps/api/internal/httpapi) | 接收 REST 和终端 WebSocket 请求，将页面请求转给 Next.js。同一进程提供共享 SSH Gateway。 |
| [调度](apps/api/internal/control)与[存储](apps/api/internal/store) | SQLite 保存 Workspace 的归属、资源预留、待执行操作和最后观测。控制面向归属 Host 派发操作，并按 Host 独立核对 Docker 实况。 |
| [Codex 网关](apps/api/internal/codexgateway)与[上游适配器](apps/api/internal/codexupstream) | 控制面持有授权、集中刷新并按实例凭据解析 Workspace 当前绑定。网关向已通过准入的实例提供全局 Codex 启动配置，并在同一控制面进程内协调绑定提交、流转发和撤销。上游适配器按授权渠道选择注册、目录、路由和协议。 |
| [Host Agent](apps/api/cmd/host-agent)、[Agent 通信](apps/api/internal/agentlink)与[容器运行时](apps/api/internal/runtime) | 以每台 Host 专属的证书建立 mTLS 连接，与控制面交换命令、心跳和数据流。Agent 核验受管容器归属后操作本机 Docker。 |
| [Host 连接管理](apps/api/internal/hostmanager)与[SSH 传输](apps/api/internal/hostssh) | 按归属 Host 选择接入方式。对 SSH 直连 Host，控制面校验登记时确认的主机公钥，通过 SSH 访问 Docker API，定期采集容量、镜像和连接状态。 |
| [SSH Gateway](apps/api/internal/remote)与[工作镜像](docker/Dockerfile.workspace) | Gateway 验证外层公钥，只允许向目标 Workspace 的 SSH 跳转。经归属 Host 的 Agent 或 SSH 通道转发到已核验的容器地址。容器内 OpenSSH 负责 `coder` 的公钥登录、文件传输和 Desktop App Server，认证限制见 [sshd 配置](docker/sshd_config)。 |

## Workspace 的归属与连接

创建时由管理员选择 Host。控制面接受放置后预留资源，并异步执行操作。同一 Workspace 的变更串行。控制面保留未确认操作和最后观测，待归属 Host 恢复连接后核对。[Workspace 生命周期](docs/workspace-lifecycle.md)

原生 SSH 与 Codex Desktop 的连接彼此独立。浏览器终端经控制台会话鉴权后连接容器 PTY。三种入口共用容器的 home 和 Workspace 工作树。home 随容器丢弃，工作树和 SSH 主机身份保存在独立的 Workspace 卷中。[SSH 接入与 Web Terminal](docs/workspace-access.md)

## 接口与决定

- [HTTP API](docs/api.md)给出路由、请求格式和领域契约的入口。
- [双渠道 Codex 网关](docs/codex-gateway.md)说明授权、模型目录、启动配置、流式推理和换绑契约。
- [Codex 网关验收](docs/codex-gateway-e2e.md)覆盖两渠道传输与部署拓扑。[控制台验收](docs/console-e2e.md)覆盖浏览器访问与操作。
- [ADR 0006](docs/adr/0006-dual-channel-codex-gateway.md)记录可丢弃容器、授权、实例凭据和转发权的决策。
- [ADR 0007](docs/adr/0007-host-removal.md)记录 Host 移除时的历史取舍与资源归属边界。
- [ADR 0008](docs/adr/0008-codex-startup-settings.md)记录全局 Codex 启动配置的下发边界。
- [ADR 0002](docs/adr/0002-workspace-repository-credential.md)记录 HTTPS 仓库令牌的使用范围、可见性与撤销边界。
