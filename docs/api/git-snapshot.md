# Workspace Git 快照

[快照接口](../../apps/api/internal/httpapi/workspaces.go)读取当前运行容器的[Git 快照](../workspace-lifecycle.md#git-快照)。收到 `503` 时，`GIT_SNAPSHOT_FAILED` 表示快照命令失败或结果无法读取，不同于 Host 失联的 `HOST_UNREACHABLE` 和其他运行时调用失败的 `RUNTIME_UNAVAILABLE`。[错误分类](../../apps/api/internal/httpapi/git_test.go)
