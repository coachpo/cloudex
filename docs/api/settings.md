# 接入地址与 Codex 启动配置

[接入地址与启动配置](../../apps/api/internal/httpapi/settings.go)分组保存。每组 `PUT` 整体替换两项，`PATCH` 只写提供的字段，至少一项。空字符串清除对应设置，`null` 无效。写入原子生效，只回显本次提交的字段；并发修改同一字段时最后提交者生效。

SSH 主机名为空时使用绑定地址，新签发的注册材料使用当前 Agent 公开地址。

## Codex 启动配置

配置读取与写入的字段名不同，不能把整个设置响应原样回送。控制台[只提交改动的文件](../../apps/web/app/%28console%29/settings/page.tsx)，避免覆盖其他标签页的编辑。[并发写入](../../apps/api/internal/httpapi/settings_test.go)

文件大小、禁止字符和顶层保留键以[保存校验](../../apps/api/internal/httpapi/settings.go)为准。配置须兼容启动器的 TOML 1.0 和[固定客户端 schema](../../apps/api/internal/codexconfig/schema/)，不接受年份零。校验失败时错误指出文件、字段或保留键，两份文件均保持原值。[网关下发](inference-gateway.md)
