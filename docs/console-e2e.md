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

在本地控制台页面运行以下 Playwright 用例，用模拟 API 注入故障。

- [生命周期操作的失败反馈、重试、重复点击、焦点、删除和就绪后的 SSH 接入复查](../apps/web/tests/lifecycle-feedback.browser.js)
- [创建回执、两个标签页编辑设置与终端连接](../apps/web/tests/console.browser.js)。对 Codex 配置和全局指令分别验证只修改其中一项的提交。写入请求只带用户修改的字段；在提交时交错保存其他字段也不会被覆盖。
- [在途操作总数](../apps/web/tests/operations-summary.browser.js)
- [Host 删除回执丢失](../apps/web/tests/host-removal.browser.js)
- [空保留卷清单刷新、清理与取消清理](../apps/web/tests/retained-volumes.browser.js)
- [Codex 授权保存失败与重试、设备码复制、网关接入检查](../apps/web/tests/grants.browser.js)

## 当前验收记录

以下结果来自未提交的工作区，所列基线不是已通过验收的提交。

2026-12-12，基于 `b85fd4013342a03e63373725bd0b97fae2b60fd6` 的未提交工作区，在 Chromium 158.0.8127.18 和本地 Next.js 生产构建上通过 `lifecycle-feedback.browser.js` 和 `console.browser.js`。使用模拟 API 验证 SSH 就绪后前 28 秒不轮询、跨过 30 秒周期后刷新；Host 降级后离线、快速返回 Access、排队、取消和换代均提前触发核验，临时失败后恢复快速刷新。未实测容器日志量。

2026-12-11，基于 `37627024ddf7389530122399939340f47d9cf68e` 的未提交工作区，在 Chromium 158.0.8127.18 和本地 Next.js 生产构建上通过 `console.browser.js`、`operations-summary.browser.js`、`retained-volumes.browser.js` 和 `host-removal.browser.js`。设置请求保留交错写入的另一字段；在途计数独立于最近列表，请求错误显示未知，恢复后归零；保留卷空清单不刷新页面也能显示后来产生的记录。

2026-12-11，基于 `37627024ddf7389530122399939340f47d9cf68e` 的未提交工作区，在 Chromium 157.0.8103.15 和本地 Next.js 生产构建上通过 `console.browser.js`、`lifecycle-feedback.browser.js`、`retained-volumes.browser.js`。模拟回执断开与不完整的 `202` 时，创建与 Rebuild 重试保持各自的原幂等键；创建只在收到有效回执后跳转。模拟另一标签页更新设置时，本页保留未保存的 Agent 地址，并提交最新的 SSH 主机名。

2026-12-11，基于 `37627024ddf7389530122399939340f47d9cf68e` 的未提交工作区，在 Chromium 158.0.8127.18 和本地 Next.js 生产构建上通过 `lifecycle-feedback.browser.js` 的重复点击与焦点场景。修复前，`202` 之后、操作列表刷新之前的第二次点击会再次提交 Start；Start 或 Stop 完成后焦点落到 `body`。修复后只提交一次，焦点依次落在 Stop、对话框关闭后的 Stop、Start 和再次替换后的 Stop。

2026-12-11，基于 `37627024ddf7389530122399939340f47d9cf68e` 的未提交工作区，在 Chromium 158.0.8127.18 和本地 Next.js 生产构建上通过 `lifecycle-feedback.browser.js` 的删除场景，以及 `console.browser.js`、`host-removal.browser.js`、`retained-volumes.browser.js` 和 `grants.browser.js`。修复前，Workspace 读取先返回 `404` 时页面停在旧数据上不跳转；回执失效后删除完成也不显示 Workspace deleted.。修复后两种顺序均离开旧视图，之后的读取失败也不恢复旧记录；未知 ID 显示 Page not found，历史读取失败时显示错误和 Retry。浏览器使用模拟 API。

2026-12-11，基于 `cbdabfbf035272ff42273b8aa5f18a2af1ca0bb4` 的未提交工作区，在 Chromium 157.0.8103.15 和本地 Next.js 生产构建上通过 `lifecycle-feedback.browser.js`。同因 `200 → 409 → 200` 往返中，连续按 Enter 都发出接入 GET，两次响应后焦点均留在 Retry。既有 Start/Stop 去重与重载用例仍通过。

2026-12-11，基于 `60a876ee1a297e8628b61dcaec0c8903901487cf` 的未提交工作区，在 Chromium 157.0.8103.15 和本地 Next.js 生产构建上通过 `console.browser.js` 和 `grants.browser.js`。终端首次活动查询返回 `409` 时未拨号，Retry 查询返回 `200` 后建立一条可交互连接，后续查询错误不打断已有连接。Codex 授权首次保存返回 `500` 后，同一尝试保留已核对的身份，第二次保存成功，无需再次登录。

2026-12-11，基于 `cb632de045ee21d4d0b45b78f25f8cea99d32f69` 的未提交工作区，在本地 Next.js 和 Chromium 153.0.8010.12 的 320px、1100px 视口通过 Start / Stop、Rebuild / Reset 的生命周期反馈用例及 Access 的 Start 同因去重用例。两种轮询顺序均只显示一份相同原因；两处 Retry 在暂停轮询时均发出接入 GET。浏览器使用模拟 API；控制面的 Start / Stop 失败与重新核验另由 `internal/control` 的针对性 Go 测试验证，未运行真实 Docker 故障拓扑。

2026-12-10，基于 `f6030a5df945492adb88d19056a045e28fe839e8` 的未提交工作区，在 Chromium 158.0.8127.108 和本地 Next.js 通过生命周期反馈夹具。修复前，Settings 收到 `202` 且轮询读到同一 Reset 失败后，缺镜像提示未出现。修复后，原页报告缺镜像原因，Workspace 仍显示 `Running`。同页页首发起成功的 Rebuild 后清除旧提示，Access 页页首仍分别展示 Rebuild 的立即拒绝和异步失败。

2026-12-10，在基于 `f6030a5df945492adb88d19056a045e28fe839e8` 的未提交工作区，Chromium 158.0.8127.108 经本地控制面和 SSH 直连访问独立 Docker 29.5.2 的真实 PTY。分别向浏览器注入未派发的 Rebuild、SSH Host 盘点降级及操作已取消的响应。同一 WebSocket 在三个阶段均收发，同一 Shell 的变量在取消后仍能读回。`TestDockerWorkspaceLifecycle` 在写入 `rebuilding` 后重启 worker，Rebuild 和 Reset 均因缺镜像记录失败，同时保留原 Docker ID 和工作树，并重新开放终端。

基于 `f6030a5df945492adb88d19056a045e28fe839e8` 的未提交工作区，在 Chromium 158.0.8127.108、本地控制面和独立 Docker 29.5.2 上通过 SSH 直连验证终端与保留卷清理。只将浏览器收到的 Host GET 改为 `degraded` 后，原 WebSocket 仍打开，同一个 Shell 保留变量并按新命令输出结果。删除测试 Workspace 保留两卷后，Host 详情确认清理，清单记录移除，控制面报告可用磁盘从 0 恢复至 4096 字节。同版浏览器也通过了保留卷清理的回执丢失夹具。

同一基线的工作区在 Chromium 158.0.8127.108 通过取消清理的派发竞态和回执丢失夹具。独立 Docker 29.5.2 上，`TestDockerHostRemovalPreservesVolumes` 让测试 Host 的租约失效后排队并取消清理。恢复 Host 租约后两个 Docker 卷及 1024 字节预留均仍存在，移除 Host 返回 `204`。`TestRetainedVolumePurgeAPI` 另确认派发和重新排队后取消均返回 `409`。

Chromium 158.0.8127.108 和本地 Next.js 在同一工作区通过终端浏览器夹具。模拟 Host 和 WebSocket 验证了单连接收发、重连按钮的键盘行为、实际断开、换代重连、派发后的重新排队及 Host 禁用。暂挂实际 xterm 脚本的回归确认，脚本在降级期间完成加载时不发起 WebSocket 请求，Host 恢复就绪后只打开一次。

同一工作区在 Chromium 158.0.8127.108 和本地 Next.js 通过 `grants.browser.js`。Access 页只发出两次手动网关检查，先显示 TLS 排查提示，再确认鉴权成功。授权链接打开同一个 Workspace 的绑定设置。独立 Colima Docker 29.5.2 上，`TestDockerWorkspaceGatewayCheck` 使用正式工作镜像和受控 HTTPS 网关验证了真实容器请求、证书失败、路由重定向和鉴权拒绝。

U10 在基于 `c6457666143b04b35254367bb6bf512ce4de29b8` 的未提交工作区通过浏览器夹具验收。Chromium 153 和本地 Next.js 使用模拟设置 API 核对键盘顺序、草稿保留、原文保存和清空重载。桌面两栏各 459px，320px 视口两栏上下排列且无水平溢出。完整控制面和 Docker 拓扑本轮未运行。

以下结果以 `44d7793e37b248dcb349ea24072be33fb77d4f11` 为基线，由未提交工作区构建。验收环境为本机 `colima-cloudex-real-e2e` context 的 `cloudex` Compose 项目。尚无已验收提交。

| 范围 | 本轮证据 |
|---|---|
| U1 新建页 | Chromium 158 实测预填 `high-birch`，骰子换为 `cool-ridge`，手动编辑和清空均保留。320px 下 `scrollWidth` 为 320。 |
| SSH 别名显示 | Chromium 158 从实际 Access 页读到「SSH 别名」和 `cloudex-http-gateway-check`。 |
| U3 SSH 复制 | Chromium 158 的 Playwright 夹具分别读回完整的两种 SSH 文本。模拟拒绝时两处均显示手动复制提示，文本可选中，刷新后旧反馈清空。模拟刷新失败出现单个错误，恢复后错误消失。 |
| Codex 设备码复制 | Chromium 158 的 Playwright 夹具中，选区和两种复制操作均读回 `TEST-1234`，新标签打开夹具验证页，模拟拒绝时显示 `Select the device code to copy it manually.`。有界面的 Chromium 153 在 320px 下对 `TEST-0001` 至 `TEST-0010` 重复验证，10 次均复制对应代码并打开夹具验证页。 |
