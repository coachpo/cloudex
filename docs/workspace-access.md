# SSH 接入与 Web Terminal

## SSH 接入信息

使用 SSH 直连 Host 时，客户端仍按 Workspace 的配置连接共享 Gateway。Gateway 经远端宿主机的 SSH 连接转发到目标容器的专用 bridge 地址。添加 Host 时填写的宿主机登录凭据只供控制面使用。Workspace 用户的公钥依然在**设置 → SSH 公钥**管理。[Host 连接条件](operations.md#ssh-直连)

只有 `ready` 表示 Gateway 已核验当前容器的 sshd，并能提供两层主机公钥、指纹和 SSH 配置。客户端仍须自行验证网络与登录。SSH 客户端分别验证 Gateway 和容器的主机密钥。修改控制台的 SSH 主机名后，重新复制配置即可沿用原主机密钥别名。Gateway 对新连接和新转发立即使用当前列表，容器内 sshd 读取下发的文件。在线 Host 上已暂停的容器也接收更新，解除暂停后即可使用当前公钥登录，无需重启。离线 Host 重连后接收当前列表；补发失败时，控制面在后续健康检查通过后重试。撤销公钥不结束已建立的 SSH 会话。[状态与返回内容](../apps/api/internal/control/ssh.go) · [客户端连接步骤](operations.md#通过-ssh-连接-workspace)

如果页面显示的 SSH 别名与客户端保存的不一致，重新复制配置并替换对应的两个 `Host` 块。主机密钥别名与客户端 `Host` 名分离，`known_hosts` 不因别名变化而更新。

## Web Terminal

终端要求有效的控制台会话、运行中的容器及可接纳交互连接的 Workspace。有排队或运行中的生命周期操作时拒绝新连接。[准入条件](../apps/api/internal/store/workspaces.go)

同一容器代次的终端在生命周期操作尚未派发时继续收发数据，取消排队操作后仍使用原 Shell。SSH 直连 Host 的 Docker 盘点暂时失败时，只要 SSH 连接仍在，已有终端也可继续使用。Host 就绪且 Workspace 没有待执行操作时，可以打开或重连终端。首次读取操作状态失败时，可以在终端页重试查询；获取状态后才会连接。加载终端期间条件变化时，浏览器等待条件恢复后再连接。

双向二进制消息传输 PTY 字节，调整终端尺寸和关闭 Shell 使用 JSON 文本消息。客户端须将较长输入分段发送，单条超限会关闭连接并结束 Shell。服务端每 25 秒发送一次 WebSocket ping，使闲置连接保持活动；pong 迟到不会结束连接。连接断开也会结束 Shell，控制面被强制停止时由终端租约收尾。重连会打开新 Shell。消息格式、单条上限和关闭行为见[服务端协议](../apps/api/internal/httpapi/terminal.go)、[超限测试](../apps/api/internal/httpapi/terminal_test.go)与[客户端分段示例](../apps/web/components/terminal.tsx)。
