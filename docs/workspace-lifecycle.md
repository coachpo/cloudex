# Workspace 生命周期

## 创建与放置

创建时选择 Host，并提供 `Idempotency-Key`。可以初始化本地 Git 仓库，或按指定分支克隆 HTTPS 仓库，默认分支为 `main`。远程地址须与凭据分开，不能包含查询参数或片段。可选择初始化后是否保持运行。[创建接口](../apps/api/internal/httpapi/workspaces.go)

创建回执丢失时，在[原页面](../apps/web/components/new-workspace.tsx)保持参数和授权选择不变重试。改选授权再提交会发起另一笔创建；即使原授权已断开，也可以按[初始绑定契约](api/grant-binding.md)取回原回执。

容量预览反映最近一次观测。创建时 Host 须健康在线、允许放置、已备妥所选镜像，且有足够的可预留容量。容量不足时，响应给出短缺的资源、请求量和可用量。[放置条件](../apps/api/internal/store/reservations.go) · [错误响应](../apps/api/internal/httpapi/router.go)

可在新建页选择一份已保存的 [Codex 授权](api/grant-binding.md)。默认不绑定。选择授权后，预检失败会拒绝整次创建，不会改为创建未绑定的 Workspace。

## 生命周期操作

- 提交成功返回 `202`。通过 `Location` 查询操作结果。创建和生命周期请求支持幂等重试。同一键可取回原操作，复用键时请求参数须一致，创建时的[仓库令牌](#仓库凭据)除外。
- Reset 和 Delete 都须确认 Workspace ID。Reset 清理旧项目卷并为新工作树分配独立的卷标识，断线后重试清理仍指向旧卷。各操作对数据的影响见[数据保留](operations.md#数据保留)。
- Create、Rebuild 和 Reset 只登记本次操作初始化并核验过的 Docker ID。若初始化期间同代容器被替换，操作失败，失败清理不会移除替代容器。
- Create 失败且 Host 确认未留下容器或卷时，归还预留。对这样的 Workspace 执行 Rebuild 或 Reset 会按原镜像和资源重新申请容量。若再次失败，仍须确认没有留下资源才能归还本次申请的容量；Reset 核对的是当前卷版本。
- Rebuild 和 Reset 在触碰旧资源前，于归属 Host 检查 Workspace 保存的镜像引用。预检发现镜像缺失时，停止替换并将操作记为失败。若替换在开始后中断，回放遇到缺镜像时会核验登记的旧代次及其实际状态。旧代次仍可用且 Reset 尚未推进项目卷版本时，控制面恢复该代次的运行或停止状态，运行中的容器可重新接入。按操作详情中的引用在该 Host 准备镜像，再提交操作。
- Docker 暂停的 Workspace 可以 Stop，须解除暂停才能 Start。Start 在发往 Docker 前失败时，操作记为失败，期望和观测状态保留。若 Docker 可能已启动容器，控制面会重新核验当前代次与 SSH 就绪状态，已记录的失败仍可查询。
- Stop 失败时，期望状态记为停止，操作记为失败。控制面根据 Docker 的实际状态更新观测，Workspace 仍可继续操作。
- 只有尚未尝试的排队操作可以取消。取消尚未派发的 Create 会释放预留并解除初始绑定。以同一操作 ID 的 `cancelled` 回执确认取消；回执丢失时重新查询操作。Host 失联或执行结果待确认时，控制面可以重新派发同一操作，保留目标代次和预留。

## 仓库凭据

私有仓库可在创建时单独提交用户名和令牌。用相同幂等键重试，若仅令牌发生变化，则返回原操作并保留原令牌。首次 clone 和之后的 fetch、push 都可使用与 HTTPS 主机及端口匹配的凭据，匹配范围包括该主机上的其他仓库。[凭据范围与理由](adr/0002-workspace-repository-credential.md)

Agent 与 SSH 直连两种 Host 都在 Create、Rebuild 或 Reset 生成的新容器首次启动前应用当前仓库凭据设置。同一容器 Stop / Start 继续使用原凭据。需要立即失效时，到代码托管平台吊销令牌。删除 Workspace 或取消未派发的 Create 会清除控制面中的凭据。[凭据接口](api/repository-credentials.md)

## Codex 授权和运行实例

容器可在无推理绑定时用于 SSH、Git 和终端。对运行中的 Workspace 完成绑定或换绑后，控制面核验归属 Host 上的当前实例，签发并确认安装新的网关凭据。在 Host 离线或安装结果尚未核实时，绑定照常保存，推理显示待准备。[绑定和续写契约](codex-gateway.md#换绑和上下文)

已绑定有效授权的 Workspace 在创建、启动、重建或重置后进入运行状态时，控制面为本次启动核验并准备实例凭据。即使 Start 沿用同一个 Docker ID，也使用本次启动的凭据。Stop、Rebuild、Reset 与 Delete 被接受时即封禁旧凭据和流。失败后按实况重新核验并准备当前实例。控制面重启和 Host 恢复时，待确认的安装要与实际 Docker ID、本次启动及安装记录核对。Delete 删除 Workspace 的绑定。[存放与保留边界](adr/0006-dual-channel-codex-gateway.md)

## Git 快照

运行中 Workspace 的快照显示当前提交、工作树状态和已跟踪文件相对 `HEAD` 的补丁。快照不写入 Git 索引，不会让同时运行的 Git 命令因 `index.lock` 失败。未跟踪文件仅列出路径。状态和补丁共用输出上限，标记截断时，空补丁不代表没有已跟踪文件的改动。可在终端查看完整差异或排查读取失败。[快照格式与上限](../docker/workspace-control.py) · [接口与错误](api/git-snapshot.md)

## 实时指标

只有运行中的容器且 Docker 已提供样本时才有实时指标。调用方可从错误区分样本暂不可用、容器已不存在和 Host 失联。[指标接口](../apps/api/internal/httpapi/workspaces.go) · [运行时错误](../apps/api/internal/httpapi/router.go)

## 删除与历史

删除 Workspace 后，操作历史仍可按 Workspace ID 或操作 ID 查询，直到其归属 Host 被删除。控制台可从最近操作或 Host 的保留卷清单打开原 Workspace 的只读操作历史。列表只显示最近的操作；原 Workspace 详情和容器历史不再可用。

成功的 Delete 上的 `purge` 表示**删除当时**是否一并清卷。之后可在归属 Host [确认清理](api/retained-volumes.md)。归属 Host 核验卷标签，两个卷均已清除或不存在后才释放磁盘预留。清理失败保留记录和预留，重试时跳过已不存在的卷。
