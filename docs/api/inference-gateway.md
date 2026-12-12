# Workspace 推理网关

[网关路由](../../apps/api/internal/codexgateway/gateway.go)用绑定到当前运行实例的 Bearer 鉴权。模型目录按授权和固定客户端筛选。启动配置只读控制面保存的原文，不缓存，未配置的文件返回空字符串。

WebSocket 先完成上游握手并再次确认准入，才允许下游升级。提交生成前明确拒绝升级时返回 `426`；HTTP 路径通过 SSE 交付结果，工具续轮须带完整历史。客户端应保持本次启动的运行标识。遇到 `submission_outcome_unknown` 时请求可能已送达，不能自动重放。仅 `response.completed` 确认推理完成。模型能力错误应检查请求中的模型与字段，认证和限流按当前授权处理。[传输、回退和错误契约](../codex-gateway.md#流式转发)
