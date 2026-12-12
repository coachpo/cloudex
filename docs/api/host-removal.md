# 删除 Host

[删除](../../apps/api/internal/httpapi/hosts.go)只接受远程 Host 的登记 ID，不受连接和调度状态限制。内置 `local`、仍有未删除 Workspace 或未完成操作的 Host 不能移除。结果待确认而重新排队的操作仍算未完成。

删除同时清除该登记的凭据、缓存、容量和已删除 Workspace 的关联记录，包括容器记录、操作历史、幂等回执及预留；提交成功后关闭管理连接。其他 Host、全局设置、共享 Codex 授权与远端机器及 Docker 资源均保留。[级联边界](../adr/0007-host-removal.md)

原操作 ID 查询返回 `404`，原 Workspace 的操作列表返回空数组，原幂等键无法取回已删除的操作。名称可用于新的 Agent 或 SSH 登记，新登记获得新的 Host ID。登记名称必须唯一，比较时忽略 ASCII 字母的大小写。

事务失败保留原登记、连接与关联记录；响应丢失时先按原 ID 查询登记，再决定是否重试。不存在或已移除的登记返回 `404`。[删除与回查](../../apps/api/internal/httpapi/host_delete_test.go)
