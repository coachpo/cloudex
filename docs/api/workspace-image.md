# 默认工作镜像

修改[默认工作镜像](../../apps/api/internal/store/settings.go)立即影响模板和新建的 Workspace。Host 最近一次盘点的目标是默认镜像和归属该 Host 的未删除 Workspace 使用的镜像。更新默认值后，尚未报告新镜像不代表它不存在。完整 Docker 清单另行查询。[切换镜像](../operations.md#默认工作镜像)

`ready: false` 仅在未标记 `probe_failed` 时表示镜像缺失。Agent 检查失败不代表 Host 失联。在线且允许放置时，[放置错误](../../apps/api/internal/httpapi/router.go)同为 `409`：`HOST_IMAGE_CHECK_FAILED` 表示检查失败；`HOST_INCOMPATIBLE` 既可能尚无报告，也可能已确认缺失。[判定用例](../../apps/api/internal/httpapi/hosts_test.go)
