# 控制台端到端验收

使用完整本地控制面、浏览器和可丢弃的 Docker Host。先按[验证入口](../CONTRIBUTING.md#项目验证入口)构建，再按[安装步骤](operations.md#安装与入口)启动。推理接入见 [Codex 网关验收](codex-gateway-e2e.md)。

## 创建回执丢失后重试

从新建表单提交带首尾空白的唯一名称。当代理收到真实 API 的 `202` 时，记下 `Location`、`workspace_id` 和 `operation_id`，仅切断向浏览器返回的响应。在第二个标签页确认 Workspace 已创建。在原页面等报错后以去除空白的同一名称重试，第二次请求直达 API。可用 Playwright 在首次拦截时执行 `route.fetch()` 取得后端回执，再执行 `route.abort()` 丢弃下行。

两次 POST 须使用相同的非空 `Idempotency-Key`、规范化名称和相同创建参数，第二次返回相同的 Workspace 和操作 ID。操作结束后，Workspace 列表中该名称只出现一次，操作历史只有一次 Create。检查新容器可以实际访问。[创建接口](../apps/api/internal/httpapi/workspaces.go) · [幂等事务](../apps/api/internal/store/workspaces.go)

## 键盘、反馈与工作区访问

以下使用英文 UI 标签定位控件。除明确注入的异常或展示数据外，使用真实 API。用浏览器无障碍树、活动元素、网络事件和页面尺寸记录判定证据。验证键盘可达时，从前一可聚焦元素按 Tab 进入。

| 场景与前置数据 | 操作 | 预期结果与判定证据 |
|---|---|---|
| U1 浏览列表与小屏布局。准备达到[名称和分支校验](../apps/api/internal/httpapi/workspaces.go)长度上限的连续 Host/Workspace 名和分支，查看非空列表、Host 详情、新建页、设置、Logs 和 Git | 在 320×720、1100×720 下逐页检查 `document.documentElement.scrollWidth`。在新建页查看预填名称，点击 Generate a random name 后编辑名称并移开焦点。从全新加载的 Workspaces 按 Tab、Enter；再用 Tab 进入 Filter by state，操作筛选。320×400 打开长名 Host 的 Disable host 对话框并按 Escape；在 Settings 从 Save account 按 Tab 到 Default workspace image，先将后者滚到靠近底栏。 | 页面宽度不超过视口。新建页预填 `<形容词>-<名词>`，骰子生成不同的名称，输入后保留手动编辑。首个 Tab 显示 Skip to main content，Enter 后焦点为唯一 main。筛选组有可访问名称、改变选中状态，焦点环未被滚动边缘裁掉。对话框长标题在框内换行，初始焦点 Keep host，Esc 后回 Disable host，Host 状态不变；底栏上方可见完整的聚焦输入框。 |
| U2 接入 Host。准备仅供测试的 SSH Host 地址与已核对的指纹，另备未完成注册的非本机 Agent Host | 从 Hosts 用 Enter 打开 Add host，Tab 进入连接方式，左右键切 Agent/Direct SSH。填测试地址，Get host fingerprint，点 Check fingerprint again，再 Cancel。另打开 Agent 表单签发注册令牌、完成面板；从可重发令牌的 Host 详情及 SSH Host 的更新凭据入口分别打开并关闭。 | 打开时焦点进面板标题；方向键改变单选且焦点留在选项；重新检查回到获取指纹按钮，取消返回 Add host。签发后焦点到 Connect host agent 标题，证据避开令牌值。详情页关闭后回触发按钮；若登记状态已使触发项消失，则回 Host 标题。核对每步活动元素与当前展开状态。 |
| U3 从 Access 页复制 SSH 信息。运行中、已有公钥，Gateway ready | 分别复制 known_hosts 和 SSH config，比对剪贴板与页面文本。禁止写剪贴板（或仅令浏览器的 writeText 拒绝），再试两按钮并手动选择文本。保持页面挂载，仅在下一次 access GET 的响应中改变相应文本；再让下一次刷新返回带唯一测试消息的 409，随后放行真实 GET 并重试。 | 成功能读回完整内容；写入失败时出现“请选择下方文本手动复制”对应提示，文本仍可复制。文本改变后旧结果消失；已有数据时刷新失败仅有一个对应 alert，恢复后显示当前状态。记录四次复制结果和刷新前后的状态区域。 |
| U4 在真实终端重连。Workspace 运行，WebSocket 可用 | 进入 Terminal 并输出一条唯一标记。从 Terminal input 按 Shift+Tab，再用 Enter 激活 Reconnect；观察新连接，返回输入区执行 `pwd` 和第二条标记。 | Shift+Tab 恰好到 Reconnect。真实 WS 重新建立、状态回 Connected，第二次命令确实回显结果（例如用 `printf '%s%s\n' e2e- reconnected`），确认新 PTY 可交互。 |
| U5 查看并离开长输出。准备可滚动的日志、工作树状态和已跟踪文件差异 | 在测试工作树提交一个多行样本文件后修改全部行，再创建足量未跟踪样本使 status 可滚动；日志用多次 SSH 连接生成，长度不足时可单独以 120 行合成 logs GET 验证呈现，并注明替身。用 Tab 分别进入 Container logs、Working tree、Git patch，再 PageDown。随后在浏览器网络层暂挂一个已发出的 Git GET，点击 Logs，观察请求取消再解除挂起。 | 三个有名称的 region 都可键盘进入；各自 scrollTop 增加、内容可读。离页触发 Git 请求 aborted/requestfailed，Logs 显示自己的数据，迟到结果不覆盖当前视图。保存焦点、滚动前后值和请求时间线。 |
| U6 访问错误地址。已有有效 Workspace ID | 在地址栏分别直接进入 /unknown 和 /workspaces/{有效ID}/unknown，查看文档请求状态，在两页各用键盘激活返回 Workspaces 的链接。 | 两页均有一个 main、可读的 Page not found，返回链接实际打开 /workspaces 并显示列表。整页未知路径 HTTP 404；Workspace 的未知子页因流式路由已发头，文档 HTTP 200。 |
| U7 保存 SSH 公钥。准备两把有效测试公钥 | 保存第一把公钥，继续编辑成另一把，暂不保存。 | 首次保存显示成功，继续编辑后旧成功提示消失。独立 GET 仍为最后一次保存的公钥。 |
| U8 选择主题并离开菜单。登录页、新浏览器上下文 | 分别模拟系统浅/深并选择 System，再在系统深/浅下显式选择 Light/Dark，每次重载。打开主题菜单分别以 Tab、Shift+Tab、Esc 退出。 | 四组 body 背景依次为[全局样式](../apps/web/app/globals.css)中浅色、深色、浅色、深色主题的 `--canvas`。Tab 关闭并进 Username，Shift+Tab 离开菜单，Esc 关闭后焦点回主题按钮；记录计算样式和焦点。 |
| U9 控制面异常回包。新开已登录的设置页 | 仅对真实页面读取 /settings 的那次 GET 用代理返回 HTTP 200、JSON 字符串 `"unexpected response"`；观察错误后放行正确响应并重试。 | 页面显示控制面未返回有效响应的错误，可恢复显示设置值。保留响应类型、状态和页面错误；若出现未捕获 TypeError、空白页或把异常值当保存结果均失败。 |
| U10 保存 Codex 配置 | 从设置目录进入 Codex 配置，使用 Tab 进入两个文本框。先提交含保留键的 TOML，再改为有效内容并保存，最后清空两份文件并重载。分别用桌面和 320px 视口查看。 | 校验错误指出保留键并保留草稿。成功保存提交原文，清空重载后两项均为空。桌面文本框等宽，窄屏上下排列且页面无水平溢出。 |

## 模拟故障与恢复

以下 Playwright 用例用模拟 API 注入故障。核对请求顺序和浏览器可见反馈。

| 场景 | 操作 | 预期结果 |
|---|---|---|
| [Rebuild / Reset 失败反馈](../apps/web/tests/lifecycle-feedback.browser.js) | 在 Workspace Settings 确认 Reset，模拟 `202` 后同一操作因缺镜像失败，并保持 Workspace 为 `running`。夹具同时返回无关失败记录。在同页页首提交 Rebuild 并模拟成功，再从 Access 页页首分别模拟 Rebuild 提交时拒绝和接受后失败。 | 发起页显示本次操作的失败及缺镜像原因，Workspace 继续显示 `Running`。其他和更早的失败不出现。发起新操作后撤下旧提示，成功不产生错误提示，提交时的拒绝仍显示。 |
| [Start / Stop 失败反馈](../apps/web/tests/lifecycle-feedback.browser.js) | 在 Workspace Access 页分别发起 Start 和 Stop，模拟返回 `202` 后操作失败，Workspace 保持原状态，同时返回无关的同类失败。分别重试并模拟成功。在 Terminal 页另模拟无法确认 Start 结果，先让操作和 Workspace 报告相同原因，再让 Workspace 报告不同的观测结果。 | Access 页显示本次失败的原因，Start 失败仍为 `Stopped`，Stop 失败仍为 `Running`。无关错误不出现，重试清除旧提示。Terminal 页不重复显示同一原因，操作失败与之后不同的观测原因分别可见。 |
| [Access 的 Start 同因去重](../apps/web/tests/lifecycle-feedback.browser.js) | 在 Access 发起 Start。收到回执后，分别让操作失败和 Workspace/SSH 同因错误先到。保持旧接入响应时改变 Workspace 原因，再让接入报告另一个原因。另让接入请求本身返回带原 Start 文案的 `409`，使用 Retry 后恢复，并保留旧操作记录重载页面。 | 相同原因只显示一次；若操作列表仍显示排队，则不提前提示 Start 失败。接入状态和 Retry 保留，不同的 Workspace 和 SSH 原因分别可见。独立的 `409` 即使同文案仍在 SSH 区域显示。暂停正常轮询后，去重状态与 `409` 状态下的 Retry 均触发接入查询；成功响应清除 `409`。历史 Start 不影响重载后的 SSH 提示。 |
| [Access Retry 保持焦点](../apps/web/tests/lifecycle-feedback.browser.js) | 保持 Workspace 失败原因和同因的 Access `200` 状态。聚焦 Retry 后连续按两次 Enter，不重新聚焦；两次响应依次为同文案的独立 `409` 和原来的 `200 unavailable`。 | 两次均发出接入 GET，响应后焦点均留在 Retry。`409` 时独立错误单列；恢复后只显示一次同因，SSH 状态仍为 `Unavailable`。 |
| [就绪后的 Access 轮询](../apps/web/tests/lifecycle-feedback.browser.js) | 等待 SSH 就绪，用浏览器时钟核对 30 秒轮询。模拟 SSH Host 先降级但仍能连接、再离线；恢复后快速离开并返回 Access。另模拟另一客户端排队和取消 Rebuild，以及 Workspace 换代后首次接入查询失败。 | 稳定就绪以 30 秒轮询；Host 从降级转离线、返回 Access、排队、取消和换代均触发重新核验，不等慢轮询。临时失败后恢复快速刷新。 |
| [不完整的操作回执](../apps/web/tests/console.browser.js) · [生命周期重试](../apps/web/tests/lifecycle-feedback.browser.js) | 创建 Workspace 时先断开响应，再对重试返回缺少操作字段的 `202`，第三次返回有效回执。在 Access 页发起 Rebuild，先返回同样不完整的回执，再从错误提示重试。 | 创建表单留在原页并显示错误，只在收到有效回执后打开对应 Workspace 的 Access 页。Rebuild 也显示错误，重试收到有效回执后显示排队状态。各自的重试始终使用原请求的幂等键。 |
| [两个标签页编辑设置](../apps/web/tests/console.browser.js) | 在设置页编辑两项接入地址。模拟另一标签页依次把 SSH 主机名保存为本页草稿值、再保存为另一新值；在本页保存其余改动。对 Codex 配置和全局指令分别验证只修改其中一项的提交。 | SSH 主机名跟随服务端，Agent 地址未保存的编辑保留。写入请求只带用户修改的字段；在提交时交错保存其他字段也不会被覆盖。 |
| [在途操作总数](../apps/web/tests/operations-summary.browser.js) | 工作区列表的最近操作不包含仍在排队或运行的旧操作；总数响应包含它们。令总数请求暂时失败，再恢复并让旧操作结束。 | 在途总数计入较早的操作，请求失败时显示未知，恢复后刷新为 0。最近操作列表仍有独立的条数上限。 |
| [生命周期操作的重复点击与焦点](../apps/web/tests/lifecycle-feedback.browser.js) | 在 Access 页点击 Start，收到 `202` 后暂挂操作列表的读取，再强制点击一次 Start。放行读取后令 Start 完成，再用键盘打开 Stop 对话框并确认，令 Stop 完成。最后模拟另一客户端启动 Workspace。 | 只发出一次 Start 请求，不出现忙碌拒绝的提示。Start 完成后焦点在 Stop；对话框关闭后焦点回到 Stop；Stop 完成后焦点在 Start；再次被替换后焦点在 Stop。 |
| [删除后离开 Workspace 页](../apps/web/tests/lifecycle-feedback.browser.js) | 在 Settings 确认 Delete，不勾选清除卷，让 Workspace 读取先于操作列表返回 `404 NOT_FOUND`。再次删除时勾选清除卷，提交后转到 Access 页使本页回执失效，再令删除完成，之后令 Workspace 读取失败并触发窗口重新聚焦。随后直接打开不存在的 Workspace ID。最后打开另一个已删除的 Workspace，令其操作历史读取先返回 `503`，再使用 Retry。 | 两次 DELETE 的请求体分别为 `purge:false` 和 `purge:true`。本页发起的删除在 `404` 先到时立即回到 Workspaces，不出现请求失败的提示。回执失效时页面显示 Workspace deleted.，不再保留生命周期按钮和操作提示，也不再轮询该 Workspace；之后窗口重新聚焦引发的读取返回 `503`，页面仍不恢复已删除的记录。不存在的 ID 显示 Page not found 和返回 Workspaces 的链接。历史读取失败时显示该错误和 Retry，不判定为不存在；重试成功后显示 Workspace deleted.。 |
| [排队和 SSH 直连 Host 降级时保留终端](../apps/web/tests/console.browser.js) | 向已连接的模拟 Shell 写入变量，排队 Rebuild，然后将 Host 盘点状态改为 `degraded`。从终端按 Shift+Tab、Enter，再输入字符。取消排队后读回变量。另验证实际断开、容器换代、派发后重新排队及 Host 禁用。 | 原 WebSocket 在排队和降级时均可收发，取消后返回同一 Shell 中的变量。Shift+Tab 仍到达 Reconnect，Enter 不发新请求。实际断开显示 Disconnected，容器换代建立新连接，已派发的操作或 Host 禁用会关闭终端。 |
| [加载终端时重新核对 Host 状态](../apps/web/tests/console.browser.js) | 暂挂首次连接的 xterm 脚本。将 Host 盘点状态改为 `degraded`，随后放行脚本，再恢复 Host 就绪。 | 脚本加载后仍没有创建 WebSocket。Host 恢复就绪时只建立一次连接。 |
| [终端首次活动查询失败](../apps/web/tests/console.browser.js) | Workspace 与 Host 均就绪，首次读取 Workspace 操作列表时返回错误。点击 Terminal 中的 Retry 后放行成功响应。 | Terminal 显示请求错误而不是继续显示加载中；查询未成功前不创建 WebSocket，恢复后只建立一条可交互连接。 |
| [Host 删除回执丢失](../apps/web/tests/host-removal.browser.js) | 在 Host 详情确认删除，丢弃 DELETE 回执。分别让后续详情读取返回 `404`、返回原登记，或持续失败。 | `404` 时显示已移除，Hosts 列表和 Workspace 放置选项均移除该 Host。查到原登记时允许重试。读取失败时显示结果待确认，重新检查仅发读取请求。 |
| [空保留卷清单刷新](../apps/web/tests/retained-volumes.browser.js) | 在 Host 详情页先返回空清单，等页面保持打开后，模拟排队的 Workspace 删除完成并产生保留卷。 | 空清单不显示区块；产生保留卷后，不刷新或切换页面即可看到新记录。 |
| [保留卷清理](../apps/web/tests/retained-volumes.browser.js) | 在 320px 视口打开离线 Host 的零预留清单，取消一次清理确认。模拟请求回执丢失，分别让后续 GET 返回原记录和新操作，再让已登记的操作失败。 | 零预留项仍显示且页面无水平溢出。取消后焦点回触发按钮。结果未确认时，同一次请求使用原幂等键。读到操作失败后，再确认会发出新的请求，成功后清单项移除。 |
| [取消保留卷清理](../apps/web/tests/retained-volumes.browser.js) | 取消离线 Host 上尚未派发的清理，依次模拟派发抢先并重新排队、丢失取消回执且结果待确认、丢失取消回执但清单已显示取消。 | 只提交清单中的操作 ID。派发后撤下取消入口。读取结果未确认时允许重试，确认已取消后清除提示、保留卷行和预留，键盘焦点回到清理按钮。再次清理使用新的幂等键。 |
| [Codex 授权保存失败](../apps/web/tests/grants.browser.js) | 到达授权确认页，令保存返回带具体错误的 `409`。暂挂随后的状态查询，再以 `404` 结束查询。 | 暂挂期间立即显示原错误，允许取消，保存按钮停用。收到 `404` 后撤下保存按钮，原错误仍可见。 |
| [Codex 授权本地保存可重试](../apps/web/tests/grants.browser.js) | 核对身份后首次保存返回 `500`，状态查询仍返回同一已核对身份；再次保存。 | 页面显示保存错误并允许重试。同一次尝试提交两次确认，第二次成功，不重新发起上游登录。 |
| [Codex 设备码复制](../apps/web/tests/grants.browser.js) | 拦截授权创建、轮询和取消的请求，返回测试码，拦截验证页导航。单击设备码和复制按钮，模拟剪贴板写入被拒绝，再点击 Copy code and open verification page。 | 单击选中完整代码，复制按钮和验证链接均写入原设备码。写入被拒绝时显示手动复制提示。验证链接同时在新标签页打开夹具返回的 URL。 |
| [Codex 网关接入检查](../apps/web/tests/grants.browser.js) | 在 Access 页查看已安装的凭据，执行检查，先返回 `tls_failed`，再重试并返回 `reachable`。从本区打开授权设置。 | 打开页面不触发网关检查。每次手动检查只发出一个请求，依次显示 TLS 排查提示与鉴权成功。授权链接打开同一 Workspace 的绑定设置。 |

## 当前验收记录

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
