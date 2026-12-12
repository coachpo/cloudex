# Host 调度与容量

[Host](../../apps/api/internal/httpapi/hosts.go) 设为 Cordon 或禁用后仍可调整[磁盘预留](../operations.md#主机磁盘预留容量)和[操作并发](../operations.md#主机操作并发上限)。

Agent 的 `connection_error` 只描述有效租约内的 Docker 故障。租约失效后保留最后一次盘点，不再报告该原因。SSH 直连的错误可以说明 Host 为什么离线。
