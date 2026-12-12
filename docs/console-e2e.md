# 控制台与 Workspace 端到端验收

按[验证改动](../CONTRIBUTING.md#验证改动)选择场景。修改容器生命周期、卷或登录链路时，选用对应的 [Docker 验收](#docker-验收)；修改控制台反馈时，按下列流程验证实际交互，用[模拟故障](#模拟故障与恢复)覆盖响应丢失、乱序和并发。浏览器夹具不能证明真实容器行为。

浏览器实测使用完整本地控制面、浏览器和可丢弃的 Docker Host。先按[验证入口](../CONTRIBUTING.md#项目验证入口)构建，再按[安装步骤](operations.md#安装与入口)启动。推理接入见 [Codex 网关验收](codex-gateway-e2e.md)。

## Docker 验收

仅在独立、可丢弃的测试 Docker daemon 上执行。在同一 daemon 构建标准工作镜像，再从仓库根目录运行生命周期验收。

```sh
docker build -f docker/Dockerfile.workspace -t cloudex/workspace:local .
(cd apps/api && CLOUDEX_TEST_DOCKER=1 go test -v ./internal/httpapi -run '^TestDocker(WorkspaceLifecycle|HostRemovalPreservesVolumes)$')
```

[生命周期验收](../apps/api/internal/httpapi/integration_test.go)覆盖实际容器的操作、终端、Git、仓库凭据，以及删除 Host 时对 Workspace 已保留卷的处理。[SSH 验收](../apps/api/internal/httpapi/ssh_integration_test.go)验证双跳登录、暂停时更新公钥并在同一容器解除暂停后登录、跨 Workspace 转发隔离、PTY、App Server、重建后身份和撤销。测试进程须能访问测试 bridge。SSH 验收只初始化协议，不使用真实 OpenAI 登录或模型调用。

Docker VM 无法直达 bridge 时，在 bridge 内执行。若同名网络已存在，停止本组操作；只移除本次验收创建的网络。

```sh
docker network create cloudex-gateway-test
docker build --target build -f docker/Dockerfile.api -t cloudex-gateway-test .
docker run --rm --network cloudex-gateway-test -v /var/run/docker.sock:/var/run/docker.sock \
  -e CLOUDEX_TEST_SSH=1 -e CLOUDEX_TEST_SSH_NETWORK=cloudex-gateway-test -e CLOUDEX_TEST_DOCKER=1 \
  cloudex-gateway-test go test -race -v ./...
docker network rm cloudex-gateway-test
```

[SSH 直连 Host 验收](../apps/api/internal/httpapi/ssh_host_integration_test.go)需要一个通过 SSH 可达且使用独立测试 daemon 的 Host。先在该 daemon 准备标准工作镜像，设置专用的 `CLOUDEX_TEST_SSH_NETWORK`、`CLOUDEX_TEST_HOST_ADDRESS`（含端口）、`CLOUDEX_TEST_HOST_USERNAME` 和独立核对的 `CLOUDEX_TEST_HOST_PUBLIC_KEY`。认证使用 `CLOUDEX_TEST_HOST_PASSWORD` 或 `CLOUDEX_TEST_HOST_PRIVATE_KEY`，加密私钥可附 `CLOUDEX_TEST_HOST_PASSPHRASE`。进入 `apps/api` 执行：

```sh
CLOUDEX_TEST_SSH_HOST=1 go test -count=1 -v ./internal/httpapi -run '^TestSSHHostWorkspaceAccess$'
```

## 创建回执丢失后重试

从新建表单提交带首尾空白的唯一名称。当代理收到真实 API 的 `202` 时，记下 `Location`、`workspace_id` 和 `operation_id`，仅切断向浏览器返回的响应。在第二个标签页确认 Workspace 已创建。在原页面等报错后以去除空白的同一名称重试，第二次请求直达 API。可用 Playwright 在首次拦截时执行 `route.fetch()` 取得后端回执，再执行 `route.abort()` 丢弃下行。

两次 POST 须使用相同的非空 `Idempotency-Key`、规范化名称和相同创建参数，第二次返回相同的 Workspace 和操作 ID。操作结束后，Workspace 列表中该名称只出现一次，操作历史只有一次 Create。检查新容器可以实际访问。[创建接口](../apps/api/internal/httpapi/workspaces.go) · [幂等事务](../apps/api/internal/store/workspaces.go)

## 键盘、反馈与工作区访问

以下使用英文 UI 标签定位控件。除明确注入的异常或展示数据外，使用真实 API。用浏览器无障碍树、活动元素、网络事件和页面尺寸记录判定证据。验证键盘可达时，从前一可聚焦元素按 Tab 进入。

| 场景与前置数据 | 操作 | 预期结果与判定证据 |
|---|---|---|
| U1 浏览列表与小屏布局。准备达到[名称和分支校验](../apps/api/internal/httpapi/workspaces.go)长度上限的连续 Host/Workspace 名和分支，查看非空列表、Host 详情、新建页、设置、Logs 和 Git | 在 320×720、1100×720 下逐页检查 `document.documentElement.scrollWidth`。在新建页查看预填名称，点击 Generate a random name 后编辑名称并移开焦点。从全新加载的 Workspaces 按 Tab、Enter；再用 Tab 进入 Filter by state，操作筛选。320×400 打开长名 Host 的 Disable host 对话框并按 Escape；在 Settings 从 Save account 按 Tab 到 Default workspace image，先将后者滚到靠近底栏。 | 页面宽度不超过视口。新建页预填 `<形容词>-<名词>`，骰子生成不同的名称，输入后保留手动编辑。首个 Tab 显示 Skip to main content，Enter 后焦点为唯一 main。筛选组有可访问名称、改变选中状态，焦点环未被滚动边缘裁掉。对话框长标题在框内换行，初始焦点 Keep host，Esc 后回 Disable host，Host 状态不变；底栏上方可见完整的聚焦输入框。 |
| U2 接入 Host。准备仅供测试的 SSH Host 地址与已核对的指纹，另备未完成注册的非本机 Agent Host | 从 Hosts 用 Enter 打开 Add host，Tab 进入连接方式，左右键切 Agent/Direct SSH。填测试地址，Get host fingerprint，点 Check fingerprint again，再 Cancel。另打开 Agent 表单签发注册令牌、完成面板；从可重发令牌的 Host 详情及 SSH Host 的更新凭据入口分别打开并关闭。 | 打开时焦点进面板标题；方向键改变单选且焦点留在选项；重新检查回到获取指纹按钮，取消返回 Add host。签发后焦点到 Connect the host agent 标题，证据避开令牌值。详情页关闭后回触发按钮；若登记状态已使触发项消失，则回 Host 标题。核对每步活动元素与当前展开状态。 |
| U3 从 Access 页复制 SSH 信息。运行中、已有公钥，Gateway ready | 分别复制 known_hosts 和 SSH config，比对剪贴板与页面文本。禁止写剪贴板（或仅令浏览器的 writeText 拒绝），再试两按钮并手动选择文本。保持页面挂载，仅在下一次 access GET 的响应中改变相应文本；再让下一次刷新返回带唯一测试消息的 409，随后放行真实 GET 并重试。 | 成功能读回完整内容；写入失败时出现“请选择下方文本手动复制”对应提示，文本仍可复制。文本改变后旧结果消失；已有数据时刷新失败仅有一个对应 alert，恢复后显示当前状态。记录四次复制结果和刷新前后的状态区域。 |
| U4 在真实终端重连。Workspace 运行，WebSocket 可用 | 进入 Terminal 并输出一条唯一标记。从 Terminal input 按 Shift+Tab，再用 Enter 激活 Reconnect；观察新连接，返回输入区执行 `pwd` 和第二条标记。 | Shift+Tab 恰好到 Reconnect。真实 WS 重新建立、状态回 Connected，第二次命令确实回显结果（例如用 `printf '%s%s\n' e2e- reconnected`），确认新 PTY 可交互。 |
| U5 查看并离开长输出。准备可滚动的日志、工作树状态和已跟踪文件差异 | 在测试工作树提交一个多行样本文件后修改全部行，再创建足量未跟踪样本使 status 可滚动；日志用多次 SSH 连接生成，长度不足时可单独以 120 行合成 logs GET 验证呈现，并注明替身。用 Tab 分别进入 Container logs、Working tree、Git patch，再 PageDown。随后在浏览器网络层暂挂一个已发出的 Git GET，点击 Logs，观察请求取消再解除挂起。 | 三个有名称的 region 都可键盘进入；各自 scrollTop 增加、内容可读。离页触发 Git 请求 aborted/requestfailed，Logs 显示自己的数据，迟到结果不覆盖当前视图。保存焦点、滚动前后值和请求时间线。 |
| U6 访问错误地址。已有有效 Workspace ID | 在地址栏分别直接进入 /unknown 和 /workspaces/{有效ID}/unknown，查看文档请求状态，在两页各用键盘激活返回 Workspaces 的链接。 | 两页均有一个 main、可读的 Page not found，返回链接实际打开 /workspaces 并显示列表。整页未知路径 HTTP 404；Workspace 的未知子页因流式路由已发头，文档 HTTP 200。 |
| U7 保存 SSH 公钥。准备两把有效测试公钥 | 保存第一把公钥，继续编辑成另一把，暂不保存。 | 首次保存显示成功，继续编辑后旧成功提示消失。独立 GET 仍为最后一次保存的公钥。 |
| U8 选择主题并离开[菜单](../apps/web/tests/theme-menu.browser.js)。登录页、新浏览器上下文 | 分别模拟系统浅/深并选择 System，再在系统深/浅下显式选择 Light/Dark，每次重载。打开主题菜单分别以 Tab、Shift+Tab、Esc 退出。 | 四组 body 背景依次为[全局样式](../apps/web/app/globals.css)中浅色、深色、浅色、深色主题的 `--canvas`。Tab 关闭并进 Username，Shift+Tab 离开菜单，Esc 关闭后焦点回主题按钮；记录计算样式和焦点。 |
| U9 控制面异常回包。新开已登录的设置页 | 仅对真实页面读取 /settings 的那次 GET 用代理返回 HTTP 200、JSON 字符串 `"unexpected response"`；观察错误后放行正确响应并重试。 | 页面显示控制面未返回有效响应的错误，可恢复显示设置值。保留响应类型、状态和页面错误；若出现未捕获 TypeError、空白页或把异常值当保存结果均失败。 |
| U10 保存 Codex 配置 | 从设置目录进入 Codex 配置，使用 Tab 进入两个文本框。先提交含保留键的 TOML，再改为有效内容并保存，最后清空两份文件并重载。分别用桌面和 320px 视口查看。 | 校验错误指出保留键并保留草稿。成功保存提交原文，清空重载后两项均为空。桌面文本框等宽，窄屏上下排列且页面无水平溢出。 |

## 模拟故障与恢复

按[隔离浏览器夹具](../apps/web/CONTRIBUTING.md#隔离浏览器夹具)运行以下 Playwright 用例，用模拟 API 注入故障。

- [生命周期操作的失败反馈、重试、重复点击、焦点、删除和就绪后的 SSH 接入复查](../apps/web/tests/lifecycle-feedback.browser.js)
- [创建回执、两个标签页编辑设置与终端连接](../apps/web/tests/console.browser.js)。对 Codex 配置和全局指令分别验证只修改其中一项的提交。写入请求只带用户修改的字段；在提交时交错保存其他字段也不会被覆盖。
- [在途操作总数](../apps/web/tests/operations-summary.browser.js)
- [创建时显式绑定、拒绝与断开后的回执重试](../apps/web/tests/workspace-grant.browser.js)
- [取消回执错配、丢失和删除后的只读历史](../apps/web/tests/workspace-operations.browser.js)
- [换代时的 Git、容器详情、实时指标和失败恢复](../apps/web/tests/workspace-observations.browser.js)
- [Host 删除回执丢失](../apps/web/tests/host-removal.browser.js)
- [空保留卷清单刷新、同名记录核对、清理与取消清理](../apps/web/tests/retained-volumes.browser.js)
- [Codex 授权保存失败与重试、设备码复制、网关接入检查](../apps/web/tests/grants.browser.js)

## 当前验收记录

### 2026-12-12 离线流程核对

基于 `23cc43859f204a5b650f8c47eb3767369fdd968d` 的未提交工作区。macOS arm64，Go 1.27.4、Node 24.21.0、Next.js 16.4.6、Playwright 1.65.0、Chromium 158.0.8127.18、Python 3.13。SQLite、工作镜像脚本测试数据和 Web 构建各用新建临时目录。Go 使用合成身份、替身运行时或回环测试端点；浏览器只加载本地 Next.js，API、终端和剪贴板均为模拟。

**下表每项均已检查调用链，所列用例本轮离线通过。** 浏览器用例省略 `.browser.js` 后缀。真实 Docker、SSH、Desktop、真实上游和服务器验收未运行；不更新最近通过提交或已评估至。

| 入口 → 处理与可观察结果 | 已有覆盖 | 本轮补充验证 |
|---|---|---|
| 登录与设置 → 管理 API、会话和设置存储。初始化登录、账号变更后旧会话失效，分字段保存保留其他编辑。 | `TestAdminSetupAndAccount`、`TestSessionAndOriginBoundaries`、`TestSettingsPatchPreservesConcurrentEdits`、`theme-menu` | `console` 完成初始化后加载列表再撤销模拟路由，没有未接管的后台 GET。 |
| Hosts → Agent 登记、心跳或 SSH 固定公钥；连接变化保留最后盘点，失联停止放置。 | `TestHostEnrollmentIsBoundSingleUseAndRenewable`、`TestAgentDockerFailureKeepsLastInventory`、`TestPinBeforeSendingPassword` | `TestAgentDiagnosticEndsWithLease` 覆盖禁用、到期和重新登记；`TestSSHHostRegistrationBoundaries` 拒绝非单行普通公钥。 |
| 新建 → 模板、镜像与容量检查，写入预留、可选仓库凭据、初始授权和操作。 | `TestWorkspacePlacementDistinguishesFailedImageProbe`、`TestReservationsAtomicallyLimitConcurrentPlacement`、`TestRepositoryCredentialsAreWriteOnly`、`TestLifecycleWritesGitCredentialBeforeFirstStart` | `workspace-grant` 覆盖未绑定、拒绝、换授权换键、回执丢失和同键重试。[双渠道进程内核对](codex-gateway-e2e.md#受控执行记录) |
| Start / Stop / Rebuild / Reset → 派发、核验、结算。未确认时保留代次和预留；已核实的失败可查。 | `TestReplayStartAfterControllerRestart`、`TestFailedStopIsLeftToReconciliation`、`TestRestartedResetDoesNotPurgeTheNewProjectVolume`、`lifecycle-feedback` | `TestRecoverySettlesReacquiredCapacity` 验证干净失败后可重新放置、残留卷仍占用容量；`TestReplacementCannotAdoptAnotherContainerAfterInit`、`TestAgentCandidateCleanupPreservesExactTarget`、`TestCandidateCleanupRequiresExactContainer` 核对结算与清理的 Docker ID。 |
| Access、Terminal → 核验归属和准入；排队、降级和会话失效分别处理。 | `TestSSHAdmissionRejectsRouteThatChangedAfterDial`、`TestTerminalRejectsSessionRevokedDuringSetup`、`TestInventoryFailurePreservesSessionsAndResyncsOnRecovery`、`console` | `TestTerminalRechecksHostAfterInspection` 在检查期间降级，拒绝新 Shell；健康恢复后可打开。 |
| Git、Logs、Overview → 当前容器快照、输出和实时样本。 | `TestGitSnapshotFailureClassification`、`TestMetricsDistinguishesUnavailableSamplesFromDockerErrors`、`console` | `workspace-observations` 验证跨代取消、旧值隔离、错误重试、截断和样本失效。 |
| 操作列表、删除、保留卷和移除 Host → 取消未派发操作、按原 ID 查历史、清卷成功才释放磁盘，移除登记时检查依赖。 | `TestDeletedWorkspaceRemainsAvailableToOperationHistory`、`TestRetainedVolumePurgeAPI`、`TestDeleteHostRejectsDependencies`、`operations-summary`、`host-removal` | `workspace-operations` 拒绝错误取消回执、丢失后读回终态、已删除对象只读；`retained-volumes` 区分同名、同时间、零预留的两条记录。 |
| 托管授权 → 确认身份、绑定、准备实例凭据、启动配置、流式转发和断开。 | `grants`、`TestGrantDeviceCode`、`TestGrantManualCallbackBothChannels`、`TestGatewayCodexSettingsRequiresActiveCredentialAndReadsCurrentPair`、`TestGatewayUnknownSubmissionSurvivesRestartAndSSEFallback` | [授权、刷新与撤权证据](codex-gateway-e2e.md#受控执行记录) |

Web 使用本地已安装依赖的隔离副本执行 `npm run build`，类型检查通过，`node --test tests/*.test.mjs` 20/20 通过。[隔离运行器](../apps/web/tests/run-fixtures.mjs)分三组执行下列夹具，10/10 通过：

```sh
node tests/run-fixtures.mjs http://127.0.0.1:64706 workspace-grant workspace-observations workspace-operations retained-volumes
node tests/run-fixtures.mjs http://127.0.0.1:64707 grants host-removal operations-summary theme-menu
node tests/run-fixtures.mjs http://127.0.0.1:64705 console lifecycle-feedback
```

端口为本轮临时 UI 入口，复验使用[本地构建的实际地址](../apps/web/CONTRIBUTING.md#隔离浏览器夹具)。工作镜像和探测脚本分别通过 10 项、1 项 Python 单测。

Go 检查在 `apps/api` 使用本地工具链、`GOPROXY=off`，真实集成开关关闭。以下分组退出码均为 0；`internal/codexconfig` 本身没有测试文件，其校验由 HTTP 设置测试覆盖。双渠道初始绑定和正常续期回归补充断言后，分别再次通过针对性 `-race`。

```sh
go test -count=1 ./internal/control ./internal/store
go test -count=1 ./internal/runtime ./internal/agentlink -skip '^Test(DockerExecAttachRejectsPauseBeforeStart|GatewayCredentialHostRoutes)$'
go test -count=1 ./internal/httpapi -skip '^Test(Docker|SSHHostWorkspaceAccess)'
go test -count=1 ./internal/hostmanager ./internal/hostssh ./internal/remote ./internal/agentauth ./internal/codexconfig
go test -count=1 ./internal/hostssh ./internal/httpapi -run '^Test(SSHHostRegistrationBoundaries|PinBeforeSendingPassword|Probe.*)$'
go test -count=1 ./cmd/host-agent ./internal/agentlink -run '^Test(ServeLinkReplacesConnectionAfterReenrollment|AgentCandidateCleanupPreservesExactTarget)$'
go test -count=1 ./cmd/server -run '^Test(WorkspaceInitialGrantAndReplay|GrantDeviceCode|GrantManualCallback.*|AgentDockerFailureKeepsLastInventory|AgentHeartbeatConfigure|DeleteHostDisconnectsRegisteredAgent|ConfiguredOriginAllowsCanonicalLoginWithSecureCookie|BrowserOrigin.*|GrantGatewaySettings|LocalGatewayConfiguration|ConfiguredGatewayStillRequiresHTTPS)$'
go test -count=1 ./cmd/server -run '^Test(ResetAdmin.*|AgentConfigReconcilesWithoutBlockingHeartbeats|AgentImageSetReconcilesIndependentlyOfLimitAndReadiness|AgentShutdown)$'
go test -race -count=1 ./internal/{control,store,runtime,agentlink,httpapi,codexgateway} ./cmd/server -run '^Test(ReplacementCannotAdoptAnotherContainerAfterInit|RecoverySettlesReacquiredCapacity|FailedCreateSettlesReservation|RebuildAndResetReacquireUsingRecordedImage|AgentDiagnosticEndsWithLease|CandidateCleanupRequiresExactContainer|AgentCandidateCleanupPreservesExactTarget|TerminalRechecksHostAfterInspection|TerminalRechecksLifecycleAdmissionAfterInspect|GatewayNormalRefreshRestoresEarlyRefreshAfterBackoff|GatewayRefreshesOnceAfterUpstreamRejectsToken|GatewayDisconnectStopsOnlyAffectedGrant|WorkspaceInitialGrantAndReplay)$'
go vet ./internal/... ./cmd/server ./cmd/host-agent
```

网关与适配器首次合跑 `go test -count=1 ./internal/codexgateway ./internal/codexupstream` 时，适配器通过；新增的多次刷新夹具重复返回同一刷新令牌，网关按约定拒绝，输出 `The grant needs to be authorized again.`。夹具改为每次成功兑换都返回新令牌后，`go test -count=1 ./internal/codexgateway` 通过。

**修复前的关键失败输出**（均为隔离测试）：

| 场景 | 输出 |
|---|---|
| 同代容器替换、恢复预留未归还 | `replacement result = succeeded "", want ownership failure`；`empty recovery blocked the next placement: not enough cpu capacity on selected host` |
| Agent 租约结束、终端准入、主机公钥 | `status="offline" error="Docker unavailable"`；`opened a new shell on a degraded Host`；`status=503`，预期 `status=400 code=INVALID_REQUEST` |
| 正常续期后的提前刷新、远端撤权未确认 | `reads=1, refreshes=2 want 3`；`disconnect without a revocable token: reason="" revocations=1`；`revoking a possibly superseded token: reason="" revocations=2` |
| Git 跨代、授权选项 | `Reset kept the previous generation's Git read alive`；`Different users in the same workspace had indistinguishable labels` |
| 取消及清卷 | 错配回执后等待错误提示超时（`Timeout 4000ms exceeded`）；找不到带原 Workspace ID 的清理按钮（`Timeout 13000ms exceeded`）。 |

浏览器夹具调试还暴露了模拟盘点缺少数组（`Cannot read properties of undefined (reading 'join')`）、内存剪贴板未跨页共享（`Opening the verification page did not write the device code`）、弹窗重复注入（`Cannot redefine property: clipboard`），以及从非登录页启动主题用例导致等待 `Username` 超时。最终运行器使用独立上下文、跨标签页的内存剪贴板和正确的登录入口，保留页面异常与未接管请求的失败断言。

### 隔离浏览器

2026-12-12，以下六项最近通过提交均为 `5e6fb7bebc7e79edd849d7b61fc8aec10eaa9b6a`。macOS arm64，Node 24.21.0，`make build` 退出 0。按 [Web 镜像](../docker/Dockerfile.web) 布置静态资源，从 `apps/web` 运行 `HOSTNAME=127.0.0.1 PORT=59479 node .next/standalone/server.js` 启动 Next.js 16.4.6。在 Playwright 1.65.0、Chromium 158.0.8127.18 中分别用独立页面执行以下 `apps/web/tests/*.browser.js` 的 `async page => …`。隔离模拟 API，6/6 通过，进程退出 0；未访问真实 Host、登录服务或系统剪贴板。

- `lifecycle-feedback`：SSH 就绪后前 28 秒不轮询，跨过 30 秒周期后刷新；Host 降级、离线、快速重入 Access、排队、取消、换代及短暂故障均提前核验。连续两次 Enter 都发出接入 GET 并保留 Retry 焦点。未测容器日志量。
  - 同一夹具还验证：重复 Start 只提交一次，焦点依次在 Stop、Stop、Start、Stop；缺镜像时保留 Running 和失败原因，成功 Rebuild 清旧提示。删除回执丢失和 `404` 先到均不恢复旧数据，未知 ID 与历史读取失败可区分。
- `operations-summary`：在途计数独立于最近列表，错误显示未知，恢复后从 2 归零，仍展示 5 条最近活动。
- `host-removal`：回执丢失后重新确认，不重复 DELETE；移除 Host 后不再提供该调度目标。
- `retained-volumes`：空清单能收到新记录；丢失回执重用同一键，已知失败或取消再提交换键，覆盖取消竞态、焦点和 320px 宽度。
- `grants`：首次保存 `500` 后不重复登录，内存剪贴板验证复制与拒绝反馈；Access 打开时不探测，手动检查两次，依次显示 TLS 排查提示和鉴权成功。授权链接回到同一 Workspace。
- `theme-menu`：仅以模拟 `auth/setup` 读取验证 Tab、Shift+Tab 与 Escape 的关闭及焦点。不是 U8 的完整后端和配色验收。

`console.browser.js` 在同一构建的独立执行中通过夹具断言，但撤销路由后仍有 5 个同源 GET 被隔离检查拦截，进程退出 2，不登记通过提交。未提交工作区的复验见[离线流程核对](#2026-12-12-离线流程核对)。

### 未提交工作区的其他证据

以下基线不是通过提交；真实 Docker、SSH 和原生剪贴板结果不能由上述模拟场景替代。

2026-12-12，基于 `b85fd4013342a03e63373725bd0b97fae2b60fd6` 的未提交工作区，在 Chromium 158.0.8127.18 和本地 Next.js 生产构建上通过 `console.browser.js`。

2026-12-11，基于 `37627024ddf7389530122399939340f47d9cf68e` 的未提交工作区，在 Chromium 158.0.8127.18 和本地 Next.js 生产构建上通过 `console.browser.js`，设置请求保留交错写入的另一字段。

2026-12-11，基于 `37627024ddf7389530122399939340f47d9cf68e` 的未提交工作区，在 Chromium 157.0.8103.15 和本地 Next.js 生产构建上通过 `console.browser.js`、`lifecycle-feedback.browser.js`、`retained-volumes.browser.js`。模拟回执断开与不完整的 `202` 时，创建与 Rebuild 重试保持各自的原幂等键；创建只在收到有效回执后跳转。模拟另一标签页更新设置时，本页保留未保存的 Agent 地址，并提交最新的 SSH 主机名。

2026-12-11，基于 `60a876ee1a297e8628b61dcaec0c8903901487cf` 的未提交工作区，在 Chromium 157.0.8103.15 和本地 Next.js 生产构建上通过 `console.browser.js`。终端首次活动查询返回 `409` 时未拨号，Retry 查询返回 `200` 后建立一条可交互连接，后续查询错误不打断已有连接。

2026-12-11，基于 `cb632de045ee21d4d0b45b78f25f8cea99d32f69` 的未提交工作区，在本地 Next.js 和 Chromium 153.0.8010.12 的 320px、1100px 视口通过 Start / Stop、Rebuild / Reset 的生命周期反馈用例及 Access 的 Start 同因去重用例。两种轮询顺序均只显示一份相同原因；两处 Retry 在暂停轮询时均发出接入 GET。浏览器使用模拟 API；控制面的 Start / Stop 失败与重新核验另由 `internal/control` 的针对性 Go 测试验证，未运行真实 Docker 故障拓扑。

2026-12-10，在基于 `f6030a5df945492adb88d19056a045e28fe839e8` 的未提交工作区，Chromium 158.0.8127.108 经本地控制面和 SSH 直连访问独立 Docker 29.5.2 的真实 PTY。分别向浏览器注入未派发的 Rebuild、SSH Host 盘点降级及操作已取消的响应。同一 WebSocket 在三个阶段均收发，同一 Shell 的变量在取消后仍能读回。`TestDockerWorkspaceLifecycle` 在写入 `rebuilding` 后重启 worker，Rebuild 和 Reset 均因缺镜像记录失败，同时保留原 Docker ID 和工作树，并重新开放终端。

基于 `f6030a5df945492adb88d19056a045e28fe839e8` 的未提交工作区，在 Chromium 158.0.8127.108、本地控制面和独立 Docker 29.5.2 上通过 SSH 直连验证终端与保留卷清理。只将浏览器收到的 Host GET 改为 `degraded` 后，原 WebSocket 仍打开，同一个 Shell 保留变量并按新命令输出结果。删除测试 Workspace 保留两卷后，Host 详情确认清理，清单记录移除，控制面报告可用磁盘从 0 恢复至 4096 字节。

同一基线的工作区在独立 Docker 29.5.2 上，`TestDockerHostRemovalPreservesVolumes` 让测试 Host 的租约失效后排队并取消清理。恢复 Host 租约后两个 Docker 卷及 1024 字节预留均仍存在，移除 Host 返回 `204`。`TestRetainedVolumePurgeAPI` 另确认派发和重新排队后取消均返回 `409`。

Chromium 158.0.8127.108 和本地 Next.js 在同一工作区通过终端浏览器夹具。模拟 Host 和 WebSocket 验证了单连接收发、重连按钮的键盘行为、实际断开、换代重连、派发后的重新排队及 Host 禁用。暂挂实际 xterm 脚本的回归确认，脚本在降级期间完成加载时不发起 WebSocket 请求，Host 恢复就绪后只打开一次。

同一工作区在独立 Colima Docker 29.5.2 上，`TestDockerWorkspaceGatewayCheck` 使用正式工作镜像和受控 HTTPS 网关验证了真实容器请求、证书失败、路由重定向和鉴权拒绝。

U10 在基于 `c6457666143b04b35254367bb6bf512ce4de29b8` 的未提交工作区通过浏览器夹具验收。Chromium 153 和本地 Next.js 使用模拟设置 API 核对键盘顺序、草稿保留、原文保存和清空重载。桌面两栏各 459px，320px 视口两栏上下排列且无水平溢出。完整控制面和 Docker 拓扑本轮未运行。

以下结果以 `44d7793e37b248dcb349ea24072be33fb77d4f11` 为基线，由未提交工作区构建。验收环境为本机 `colima-cloudex-real-e2e` context 的 `cloudex` Compose 项目。尚无已验收提交。

| 范围 | 本轮证据 |
|---|---|
| U1 新建页 | Chromium 158 实测预填 `high-birch`，骰子换为 `cool-ridge`，手动编辑和清空均保留。320px 下 `scrollWidth` 为 320。 |
| SSH 别名显示 | Chromium 158 从实际 Access 页读到「SSH 别名」和 `cloudex-http-gateway-check`。 |
| U3 SSH 复制 | Chromium 158 的 Playwright 夹具分别读回完整的两种 SSH 文本。模拟拒绝时两处均显示手动复制提示，文本可选中，刷新后旧反馈清空。模拟刷新失败出现单个错误，恢复后错误消失。 |
| Codex 设备码复制 | Chromium 158 的 Playwright 夹具中，选区和两种复制操作均读回 `TEST-1234`，新标签打开夹具验证页，模拟拒绝时显示 `Select the device code to copy it manually.`。有界面的 Chromium 153 在 320px 下对 `TEST-0001` 至 `TEST-0010` 重复验证，10 次均复制对应代码并打开夹具验证页。 |
