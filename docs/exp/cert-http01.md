# 经验之谈：ACME HTTP-01 与 Nginx

### 整站 `return` 在 location 匹配前执行：只加 ACME location 仍然过不了验证

- **现象**：生成配置包含 `/.well-known/acme-challenge/` 且 `nginx -t` 通过，但强制 HTTPS 跳转或拒绝 HTTP 的存量站点仍然不给验证文件；刚 reload 就探测也可能打到旧 worker。
- **根因**：`server` 层的 rewrite/return 先于 location 运行，`^~` 仅影响 location 匹配；`nginx -s reload` 返回也不代表新 worker 已就绪。
- **规避/解决**：面板模板将整站跳转/拒绝放进 `location /`，单独提供只读挑战路径。通过固定回环地址和已校验的 Host 检查实际响应，重载后有界重试；配置与旧模板完全匹配才自动补齐。回环通过不等于公网通过，仍需检查 A / AAAA、CDN、反代及 TCP 80。
- **来源**：2026-12-22，`core/internal/service/{site,cert_http01,cert_http01_nginx_test}.go`，真实 Nginx 分别验证 redirect、deny、both、静态站及整站跳转。

### ACME 客户端拿到新证书不等于已部署，不能让续签直接覆盖线上文件

- **现象**：签发成功后站点仍可能服务旧证书；Nginx 部署失败后的下一次 `--renew` 返回 2（尚未到期），并不会再次向 CA 下单。
- **根因**：acme.sh 在域名配置中记录 `Le_Webroot`、续签时间和 `--install-cert` 的输出路径。ACME 客户端状态和 Nginx 当前部署状态独立推进。
- **规避/解决**：HTTP-01 用独立的 `--cert-home`（下级目录名不包含 `.` 或 `:`，本次验证的旧 cron 不扫描该目录），`--install-cert` 只输出到私有暂存目录。校验暂存证书与私钥后替换，`nginx -t` 或重载命令失败则回滚；客户端跳过新订单时仍检查暂存部署，相同文件不重复重载。
- **来源**：2026-12-22，`core/internal/service/{cert_http01,cert_http01_test}.go`；acme.sh 3.1.9、Nginx 1.28.3 与 Pebble 2.8.0 在回环高位端口验证了 SAN、同一 webroot 续签、默认 cron 隔离及失败后继续服务旧证书。

### 不同 acme.sh 版本对 EC 256 的新签发默认不同

- **现象**：相同签发计划在测试 CA 之前就报 `--keylength ec-256 is no longer recommended`，没有发起 HTTP-01 验证。
- **根因**：实测的 acme.sh 3.1.9 对新签发默认拒绝 EC 256，只有显式 `--force` 才允许；这与站点或 CA challenge 路由无关。
- **规避/解决**：仅 HTTP-01 无指定账户时默认 EC 384；若明确选择 EC 256 账户，新签发才显式传 `--force`。分别保留 EC 与 RSA 的续签目录选择。没有随功能变更 DNS-01 的默认签发参数。
- **来源**：2026-12-22，`core/internal/service/cert_issuing.go`，本地 CA 分别验证默认 EC 384 及显式 EC 256 的签发和续签。

### `nginx -p` 不会改写发行包编译时设置的绝对临时目录

- **现象**：临时配置路径和 prefix 都已隔离，`nginx -t` 仍尝试访问 `/var/lib/nginx/body` 并失败。
- **根因**：Ubuntu 打包的 Nginx 使用绝对路径作为编译默认值，不受测试 `-p` 重定向。
- **规避/解决**：集成测试同时覆盖 body/proxy/fastcgi/uwsgi/scgi 临时目录、PID 和日志；端口只绑定高位回环，不创建系统路径。可用 `YPANEL_TEST_NGINX` 指向解包后的真实二进制运行 `TestHTTP01Nginx`。
- **来源**：2026-12-22，`core/internal/service/cert_http01_nginx_test.go`，Ubuntu Nginx 1.28.3 实测。

### 历史测试 CA 的随附证书不一定通过新版 TLS 库的严格校验

- **现象**：本地 Pebble 已在回环端口监听，读取 ACME directory 仍报 `Missing Authority Key Identifier`，尚未开始域名验证。
- **根因**：Pebble 测试素材随带的旧服务端证书缺少新版 Python TLS 默认严格校验要求的证书扩展。该握手使用的是 ACME 服务端 HTTPS 证书，不是 Pebble 为站点签发的证书。
- **规避/解决**：在临时目录生成带相应扩展的测试 CA 和 localhost 服务端证书，让测试进程按该 CA 验证 HTTPS；验证站点证书仍使用 Pebble 签发根。无需关闭 TLS 验证或修改系统信任库。
- **来源**：2026-12-22，本地回环 ACME 联调，Pebble 2.8.0 与 Python 3.14 / OpenSSL 测试环境。
