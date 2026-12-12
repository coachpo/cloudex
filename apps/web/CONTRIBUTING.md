# 控制台验证

按[仓库验证入口](../../CONTRIBUTING.md#项目验证入口)准备依赖和 Next.js 类型后，在 `apps/web` 运行 `npm run typecheck` 和 `node --test tests/*.test.mjs`。

`tests/*.browser.js` 接收 Playwright 页面对象，不在上述单元测试内。按[控制台验收](../../docs/console-e2e.md)区分模拟 API、需要后端的登录页和真实 Workspace。
