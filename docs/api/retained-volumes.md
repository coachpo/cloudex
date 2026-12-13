# 保留卷

[保留卷清单](../../apps/api/internal/store/retained_volumes.go)反映控制面保存的删除决定，包含零磁盘预留的 Workspace，不代表卷仍在 Docker 上。以最新清理操作判断失败原因与是否可取消。

[清理](../../apps/api/internal/httpapi/retained_volumes.go)须确认原 Workspace ID，支持幂等键。收到 `202` 后通过 `Location` 查询操作；归属 Host 确认项目卷和 SSH 主机密钥卷均已清除或不存在后，才释放剩余磁盘预留并从清单移除记录。失败后可重新提交。

清理只在尚未派发时[可取消](../../apps/api/internal/httpapi/retained_volumes_test.go)，取消成功后保留卷和预留。若派发抢先，即使操作重新排队也会拒绝取消。取消回执丢失时，重读清单或查询原操作。

无保留记录、目标 Host 未登记或归属不符时返回 `404`，清理已排队或执行时返回 `409`。用同一幂等键重试仍能取回原回执，包括清理成功后。
