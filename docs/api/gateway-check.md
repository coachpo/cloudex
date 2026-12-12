# 容器接入检查

[从容器检查网关](../../apps/api/internal/httpapi/gateway_probe.go)只访问控制面启动配置，不发起上游推理。`200` 不是连通证明；按[诊断状态](../../apps/api/internal/runtime/gateway_probe.go)判断。[接入检查](../codex-gateway.md#接入检查)
