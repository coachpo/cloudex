# 在途操作总数

[最近操作列表](../../apps/api/internal/httpapi/workspaces.go)有条数上限，不能用于计算[在途总数](../../apps/api/internal/store/workspaces.go)；总数包含全部排队和运行中的操作，包括保留卷清理。
