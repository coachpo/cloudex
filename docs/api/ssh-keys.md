# SSH 公钥

[更新公钥](../../apps/api/internal/httpapi/ssh.go)会整体替换全局列表，空数组撤销全部公钥。下发失败时公钥也已保存并用于新连接的 Gateway 鉴权。[客户端别名与补发](../workspace-access.md#ssh-接入信息)
