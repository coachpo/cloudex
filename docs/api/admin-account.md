# 管理员账号

[初始化](../../apps/api/internal/httpapi/auth.go)成功即建立会话。修改账号须验证当前密码，新密码留空则保留原密码。修改成功后旧会话失效，调用者须接受新 Cookie。
