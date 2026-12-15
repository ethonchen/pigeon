## Linux 收信版

从 Release 下载对应架构的文件并对照 SHA256SUMS 校验。Intel / AMD NAS 选 amd64，ARM64 选 arm64。备份数据目录，停止旧进程，给新文件加执行权限，再沿用原参数和数据目录启动。

### Cloudflare Temp Email

添加账户时选择 Cloudflare Temp Email。填写 Dreamhunter2333/cloudflare_temp_email 的现有邮箱地址、后端 Worker 根地址（如 https://mail.example.com，不带 /api）、该地址的 JWT（不含 Bearer 前缀）。站点设置了访问密码才填写 X-Custom-Auth。不要填写管理员密钥。

首次同步会分页导入当前邮件，之后按 ID 增量收取。正文和附件保存在本地，远端过期不会清除本地缓存。星标和已读状态仅在本地更新。此入口不支持发信、移动或远程删除。仅连接你信任的 HTTPS Worker。

### Gmail · Sign in with Google

Google 已停用普通密码直接登录 IMAP。此模式在 Google 页面登录，不需要应用专用密码。原有 IMAP / SMTP 模式仍可用应用专用密码。

1. 在 Google Cloud 配置 OAuth 同意屏幕和 Web 应用客户端。配置 IMAP 所需的 https://mail.google.com/ 权限，它允许读写和删除邮件。此版本的 Google 登录入口禁用 SMTP，IMAP 操作仍可修改远端邮件。测试模式需添加测试用户，刷新令牌可能在 7 天后失效。
2. 在客户端登记完整重定向 URI，必须是 Pigeon 首页并带末尾斜杠。NAS 可用 HTTPS 反代并保留 Host，或用 SSH 本地端口转发后通过 http://localhost:端口/ 访问。
3. 给 Pigeon 进程设置以下环境变量并重启，使用登记的地址打开首页。密钥只保存在服务端，切勿提交到仓库。

```sh
PIGEON_GOOGLE_CLIENT_ID=YOUR_CLIENT_ID
PIGEON_GOOGLE_CLIENT_SECRET=YOUR_CLIENT_SECRET
PIGEON_GOOGLE_REDIRECT_URI=https://pigeon.example.com/
```

4. 添加账户时选择 Gmail · Sign in with Google，填邮箱，在 Google 页面选择同一账号并授权。Pigeon 使用原有加密存储保存刷新令牌，通过 XOAUTH2 连接 Gmail。请持续保留上述环境变量。
