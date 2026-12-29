# 个人外观接口

- `GET /api/v1/auth/appearance` 读取当前账号的 `settings`、`revision` 和 `imageVersion`。初始配置的 `revision` 为 `0`，经典标签栏默认关闭。
- `PUT /api/v1/auth/appearance` 接收 `multipart/form-data`。字段 `appearance` 是包含 `settings` 和读取时 `revision` 的 JSON。选用上传背景时可附加 `image`，只修改其他选项可沿用当前图片。接口返回完整保存结果。修订号冲突返回业务码 `1003`。切换到其他背景类型会移除之前的上传文件。
- `GET /api/v1/auth/appearance/image/:version` 返回当前账号指定版本的原图。图片只接受 PNG、JPEG 与 WebP，最多 8 MiB、2400 万像素，单边最多 8192 像素。浏览器用鉴权请求读取图片并创建随会话回收的本地对象 URL。外链图片由浏览器加载。
- 配置和图片跟随账号存于面板数据库。删除账号时清理外观。CSS 上限 32 KiB，以样式表文本应用于当前账号的界面。
- 在地址的井号前加入查询参数 `appearance=default`，可用默认外观打开面板并修改或恢复账号设置。示例 `https://panel.example/?appearance=default#/`。
