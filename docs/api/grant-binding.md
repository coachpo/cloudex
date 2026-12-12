# Workspace 授权绑定与凭据轮换

- 更新或解除[绑定](../../apps/api/internal/httpapi/grants.go)都须用读取时的 `ETag` 作为 `If-Match`。解除绑定也会推进版本。同一目标重试返回当前绑定；旧版本要改变目标时返回冲突。
- 绑定前检查目标授权的目录和推理权限。可在[创建 Workspace](../../apps/api/internal/httpapi/workspaces.go)时随放置保存初始绑定，也可事后绑定。
- 换绑或轮换都使旧实例凭据失效。轮换本身不改变授权及绑定版本。
