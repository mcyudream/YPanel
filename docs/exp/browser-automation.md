# docs/exp/ — 浏览器自动化与无头渲染（Edge headless / CDP / 面板 UI 自动化）

### Edge headless `--screenshot` 相对路径写入被拒（拒绝访问 0x5）

- **现象**：`msedge.exe --headless=new --screenshot="cover.png" file:///...` 报 `Failed to write file cover-v1.png: 拒绝访问`，Exit code 2。
- **根因**：headless command handler 对相对路径的解析/写入目录与 shell cwd 不一致。
- **规避/解决**：`--screenshot` 一律用 Windows 绝对路径；输入用 `file:///D:/...` URL。
- **来源**：2026-10-11 推广短视频封面渲染（docs/plan/20261011_015147_YPanel推广短视频/03-Cover）

### CDP WebSocket 握手 403 Forbidden

- **现象**：python `websocket-client` 连 `ws://127.0.0.1:9222` 报 `Handshake status 403`，提示需要 `--remote-allow-origins`。
- **根因**：新版 Chromium/Edge 的 CDP 默认拒绝带 Origin 头的跨源 WebSocket 连接。
- **规避/解决**：启动参数加 `--remote-allow-origins=*`（本地渲染/自动化场景可接受）。
- **来源**：2026-10-11 同上（06-Render/render.py）

### headless 长连接连续截帧会在数百帧后挂死；"定期主动重启"是反模式

- **现象**：CDP 单连接逐帧 `Runtime.evaluate(seek)` + `Page.captureScreenshot` 渲染 3491 帧，首轮在 159 帧处永久阻塞（ws.recv 无响应）；加 30s 超时与"每 400 帧主动重启"后，每次重启点又连续 3-5 次 `CDP 端口不可达`。
- **根因**：①长连接合成器偶发挂死（无超时则整卡）；②`kill` 后 user-data-dir 的 Singleton 锁释放慢，立刻重启新实例会起不来，连杀连启形成风暴。
- **规避/解决**：ws 设 30s 超时，异常才重启；重启后必须轮询 `GET /json/version` 真正就绪再连（最长 60s）；断点续渲（按 frames/ 已有帧数继续，GSAP `seek(t)` 是绝对时间、帧间独立）；同帧连败 5 次复制前一帧补位跳过。修复后 9-10 帧/秒零重试跑完。
- **来源**：2026-10-11 同上（06-Render/render.py v2）

### ffmpeg 一条命令多 `-ss` 多输出：输出帧全来自第一段

- **现象**：`ffmpeg -ss 1 -i V out1.png -ss 33 -i V out2.png -ss 75 -i V out3.png` 三张输出内容相同（都是第一段的帧），误判为视频渲染错位，差点重渲。
- **根因**：多输出命令里输入选项/输出选项作用域解析与直觉不符，用 `md5` 对比中间帧文件后才定位到是抽帧命令问题。
- **规避/解决**：抽帧逐条命令跑；验证"视频是否错位"先对比源帧文件哈希再怀疑渲染。
- **来源**：2026-10-11 同上

### 142 测试机面板 admin 会话约 60-90s 被顶掉

- **现象**：浏览器自动化登录 YPanel 后逐页截图，约 1-2 分钟后被登出跳 `#/login?redirect=...`；AI 长请求期间尤其容易掉。
- **根因**：疑似与其他已登录会话互踢/短时效 token（未深究），表现为单会话存活极短。
- **规避/解决**：把「重登（fill 两框+坐标点登录）→ 点导航 → 截图」合并为一个动作链一气呵成；每页一条链；登出态先判断 URL 含 `/login` 再重登。
- **来源**：2026-10-11 面板截图（08-Assets/shots）

### YPanel SPA 上 Playwright locator `click()` 稳定超时（fill 正常）

- **现象**：`getByRole(...).click()` / `getByText(...).click()` 均 3s 超时（含 force:true），但 `fill()`、DOM 快照、`get_visible_dom()` 都正常；登录按钮两次超时后用坐标点击一次成功。
- **根因**：IAB 桥接的 locator click 可信度在该 SPA（reka-ui 组件库）上不可靠，actionability 检查过不去。
- **规避/解决**：优先 `dom_cua.click({node_id})`（`get_visible_dom()` 拿 ref，且必须在同一次连接批次内点击，跨调用 ref 会漂移）；无 ref 时 `cua.click({x,y})` 坐标点击（配合截图定位）。会话中途被顶掉后 tab 渲染面可能冻结（截图超时/`could not be restored`），关掉重开新 tab 最快。
- **来源**：2026-10-11 面板截图

### IAB 旧标签对象跨轮失效：tabs.get 报 could not be restored for activation，只能关掉重开

- **现象**：隔了多轮 cell 后对缓存过的 tab id 调 `tabs.get(id)`，报 `browser tab '...' could not be restored for activation`（列表里 id 还在），get 恢复不了；对它的一切操作全挂。
- **规避/解决**：先 `tabs.list()` 重新发现，对**每个** id 依次 try-get 找到第一个可恢复的；都不行就 `tabs.close()` 旧的 + `tabs.new()` 重开（登录态在 localStorage/服务端，重开仅需重登）。长验收会话把 tab id 存字符串变量并每 cell 重新 list 校验。
- **来源**：2026-10-11 深夜，M62 会话状态徽标验收（三个旧 tab 全部恢复失败）。

### 本地 CDP 验收先确认页面目标，模拟登录要走前端实际存储流程

- **现象**：连上了无头 Chrome 的调试 WebSocket，但导航报 `net::ERR_ABORTED`；选对页面后，提前写入原生 `localStorage.token`，应用仍跳回登录页。
- **根因**：`/json/list` 首项可以是内置扩展的后台页，并不是待验收的页面；应用启动后代理存储并根据构建环境给键加前缀，注入的原生键不是账号 store 读取的键。
- **规避/解决**：在临时 Chrome profile 中按 `type: page` 和预期 URL 选目标；模拟环境用回环 HTTP stub 返回登录和权限响应，实际通过登录表单进入页面，由应用自己写存储。不要依赖现有浏览器会话或真实测试凭据。
- **来源**：2026-12-22，经典首页磁盘切换生产产物的独立浏览器验收。
