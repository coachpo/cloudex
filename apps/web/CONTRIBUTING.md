# 控制台验证

按[仓库验证入口](../../CONTRIBUTING.md#项目验证入口)准备依赖和 Next.js 类型后，在 `apps/web` 运行 `npm run typecheck` 和 `node --test tests/*.test.mjs`。

`tests/*.browser.js` 接收 Playwright 页面对象，不在上述单元测试内。按[控制台验收](../../docs/console-e2e.md)区分模拟 API、需要后端的登录页和真实 Workspace。

### 隔离浏览器夹具

使用独立的 Next.js 构建目录，不连接控制面。需要本地可用的 Playwright 和对应 Chromium；若 Playwright 不在项目依赖路径中，将其所在的 `node_modules` 目录传给 `NODE_PATH`。在 `apps/web` 构建后，按 [Web 镜像](../../docker/Dockerfile.web) 布置静态资源并在空闲回环端口启动 UI：

```sh
cp -R .next/static .next/standalone/.next/
HOSTNAME=127.0.0.1 PORT=59479 NEXT_TELEMETRY_DISABLED=1 node .next/standalone/server.js
```

在另一个终端的 `apps/web` 运行 `node tests/run-fixtures.mjs http://127.0.0.1:59479`。可在地址后追加夹具名（例如 `workspace-grant workspace-operations`）缩小范围。每个夹具使用独立浏览器上下文和内存剪贴板；未被夹具接管的 API 请求和 WebSocket 都会使检查失败。`theme-menu` 使用模拟的初始化状态。完成后停止 UI 进程。
