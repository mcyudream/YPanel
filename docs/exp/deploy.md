# 经验之谈：构建与部署

### Git 全局 URL 重写会让原始 GitHub 地址仍被转到代理

- **现象**：origin 使用代理地址时推送缺少代理认证；把 push 目标临时写成 github.com 后，错误仍指向代理域名。
- **根因**：全局 `url.<代理前缀>.insteadOf=https://github.com/` 会对显式传入的原始地址再次做匹配；GitHub 凭据不会自动当作代理域名凭据使用。
- **规避/解决**：先检查 URL 重写配置；需直连同一 GitHub 仓库发布时，可给单次命令设置专用别名：`git -c url.https://github.com/.insteadOf=ypanel-publish: push --atomic ypanel-publish:<owner>/<repo>.git main refs/tags/<tag>`。只改变本次地址解析，不改远端或全局配置，也不把 GitHub token 写进代理 URL。推送后用 GitHub API 核对分支和标签指向。
- **来源**：2026-10-30，v0.9.43 发布；本机 Git URL 配置及推送结果实测。

### 覆盖运行中的二进制报 "Text file busy"

- **现象**：deploy 推送新二进制失败 `bash: /opt/ypanel/ypanel: Text file busy`。
- **根因**：Linux 不允许覆盖正在被执行的文件。
- **规避/解决**：部署脚本先 `systemctl stop ypanel` 再推送，最后 `systemctl enable --now || restart`。
- **来源**：2026-10-06，scripts/deploy.sh。

### Windows 交叉编译面板单二进制：纯 Go SQLite 是前提

- **现象**：需要从 Windows 开发机产出 linux/amd64 单二进制。
- **根因**：CGO（mattn/go-sqlite3）交叉编译需要目标平台 C 工具链，Windows 上折腾成本高。
- **规避/解决**：`github.com/glebarez/sqlite`（纯 Go，基于 modernc.org/sqlite，MIT）+ `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w"`；pty（creack/pty）等平台相关包用构建标签隔离（`//go:build linux` + 非 linux 桩），Windows 开发机可正常 `go build ./...` 做类型检查。
- **来源**：2026-10-06，M0 选型。

### 密码类敏感值一律"运行时从 docs/local.md 解析进环境变量"，不落脚本与命令行

- **现象**：部署需要 SSH 密码与初始 admin 密码；直接写命令行会留在 shell 历史/会话记录。
- **根因**：AGENTS.md 敏感信息规则：禁止提交、禁止在回复/日志复述。
- **规避/解决**：`export SSHPASS=$(grep '<标记>' docs/local.md | head -1 | awk -F'|' '{print $N}' | tr -d ' \r')`；注意 local.md 同表多行含相同关键字时要 `head -1`（本仓曾因 YPanel 行也含 IP 导致解析出两行、密码变 13 位）。sshctl 从 SSHPASS 读密码，argv 不落敏感值。
- **来源**：2026-10-06，scripts/deploy.sh + tools/sshctl。

### 单元测试目标机信息（systemd）

- **现象**：首次部署即 systemd 常驻，健康检查用远端 curl 而非开发机直连（面板只对本机 0.0.0.0:8880 暴露，内网可达）。
- **规避/解决**：`journalctl -u ypanel -n 30 --no-pager` 是排障第一入口；agent 日志与 core 同进程同 stdout（合并部署），JSON 行格式统一 grep。
- **来源**：2026-10-06，测试机部署验收。

### 服务器 docker.io 直连不可达：配置 registry-mirrors

- **现象**：容器化安装数据库时 `failed to resolve reference docker.io/...: connection refused`。
- **规避/解决**：`/etc/docker/daemon.json` 配置 `registry-mirrors`（daocloud/1ms/1panel 等公共镜像），`systemctl restart docker`；YPanel 测试机已配置，更换测试机时需重做。
- **来源**：2026-10-06，M4 部署。

### compose 卷相对路径是相对 compose 文件目录，别与其他约定目录混用

- **现象**：nginx 容器"启动成功、进程活着、nginx -t 通过"，但容器内不监听任何端口、无任何错误日志；写进 `/opt/ypanel/nginx/conf.d` 的站点配置"凭空消失"。
- **根因**：compose 模板里卷写相对路径 `./conf.d`（解析为 compose 项目目录 `/opt/ypanel/compose/ypanel-nginx/conf.d`），而站点配置按面板约定写到 `/opt/ypanel/nginx/conf.d`——容器挂载的是空目录，nginx 无任何 server 块故不监听，且 nginx 对"无 server"合法静默。
- **规避/解决**：面板管理的 compose 卷**一律绝对路径**；"进程活着但不干活"先核对容器内实际挂载（docker inspect .Mounts）与文件落点是否一致。
- **来源**：2026-10-06，M5 站点管理。

### agent 升级重装不能带一次性配对码重启，要用凭据续启

- **现象**：推新 ypagent 二进制后按原参数 `-core ... -code XXX` 重启，日志报"配对失败：配对码无效、已使用或已过期"，systemd 反复重启。
- **根因**：配对码是一次性消费的；首次配对成功后凭据已落盘 `/etc/ypanel/agent.json`，再带 `-code` 启动会重新走配对流程必然失败。
- **规避/解决**：升级时直接无参启动（`ypagent -addr 0.0.0.0:9528`），自动读取已存凭据；systemd 单元按此编写（测试机 ypagent.service 已是凭据续启模式）。另注意 sqlite3 CLI 直读运行中 GORM（WAL）库会看到混合状态，排障以 API 视角为准。
- **来源**：2026-10-06，M19 部署（ypagent.service）。

### 并行会话共用工作区时的构建互踩：dist EPERM 与 embed 竞态

- **现象**：① vite build 报 `vite:prepare-out-dir EPERM ... dist/assets`（rmSync 失败），反复重试偶发成功；② deploy 出的二进制 health 正常但页面显示「前端产物未构建」（embed 里的 index.html 缺失）。
- **根因**：多个会话同时跑 `pnpm build`/`build.sh`：① 一方构建进程或杀毒/索引扫描持有 dist 文件句柄，另一方的 emptyDir rmSync 撞 EPERM；② build.sh 的「rm -rf core/internal/web/dist → cp → go build」窗口内，另一方的 rm 清空了目录，go:embed 编译进不完整产物。
- **规避/解决**：构建用独立输出目录绕开文件锁（`pnpm exec vite build --outDir dist-m23 --emptyOutDir`）再拷贝；go build 前用特征串验证 embed 完整（如 `grep -ac "页面特征文案" bin/ypanel`）；部署后除 /health 外再 curl 一发 `/`（应返回 `<!DOCTYPE html>`）确认前端真正可用。
- **来源**：2026-10-07，M23 与商店多源会话并行构建期间两次互踩。

### vite build 复用旧输出目录可能产出陈旧模块图：源码改了、构建成功、产物却是旧代码

- **现象**：修改路由/组件后用同一输出目录（--outDir dist-m23）重新构建，进程成功（6521 modules transformed）、产物时间戳是新的，但 grep 产物发现**源码修改没体现**（meta 里没有新加的 menu:!1）；换成全新目录名构建一次就对。
- **根因**：与 prepare-out-dir 的 EPERM 清理失败相关——输出目录清理被文件锁干扰后，rolldown/vite 的模块图或输出清单与磁盘实际状态不一致，后续构建复用了陈旧模块内容（具体缓存层未深究，现象稳定复现）。
- **规避/解决**：① 连续构建时每次换全新 outDir（带时间戳）再拷贝进 core/internal/web/dist；② 部署前**必须 grep 产物特征串**验证本次修改真的进了二进制（如 menu:!1、新增文案），不能只看「构建成功」。
- **来源**：2026-10-07，M23 菜单收敛（sites/certs menu:false）构建两次产物均为旧代码，换目录后一次通过。

### rolldown 构建 OOM 与 corepack shim 损坏（Windows 构建机）

- **现象**：`vite build` 在 rendering chunks 阶段报 `memory allocation of N bytes failed`（rolldown/Rust 崩溃，exit -1073740791）；崩溃后下次 `pnpm` 直接 `Cannot find module .../corepack/dist/pnpm.js`。
- **根因**：同机并行进程（另一会话的 vite dev/构建）吃满内存，rolldown 默认并行线程内存峰值大；corepack 的 pnpm shim 在崩溃中被损坏。
- **规避/解决**：构建加 `RAYON_NUM_THREADS=2`（或 1）限制 rolldown 并行即可通过；corepack 损坏用 `corepack install -g pnpm` 修复。部署脚本注意 `build.sh | tail` 这类管道会掩盖退出码——用 `PIPESTATUS` 或 `set -o pipefail`。
- **来源**：2026-10-08 应用中心批次多轮构建（scripts/build.sh）

### 临时排除半成品文件完成构建（并行会话同仓）

- **现象**：并行会话持续产出新的半成品 Go 文件（缺 import/未定义符号），阻塞整个 package 编译，而其文件几分钟内还在变化。
- **规避/解决**：把半成品文件 `mv` 出包目录（或改后缀）→ 立即构建 → 构建完成马上 `mv` 回原位（秒级窗口，冲突风险低）。仅用于解耦验证与部署，不要提交排除后的状态。
- **来源**：2026-10-08 core 构建（vpn.go 排除部署）

### 内网 DNS（dnsmasq）的 53 端口两坑：resolved stub 占用与公网侧开放解析器

- **现象/风险**：① dnsmasq 绑 0.0.0.0:53 时报 EADDRINUSE（ss 显示 127.0.0.53:53 被占）；② 公网侧若为全端口 NAT 转发（本机拓扑：除 8006 外全部转发到 web 节点），绑 0.0.0.0 会把 53 暴露成开放解析器，被扫到即被滥用于 DNS 放大攻击。
- **根因**：① systemd-resolved 的 stub 监听器固定绑 127.0.0.53:53，与通配绑定同端口互斥；② 用户边界 NAT 无 53 过滤。
- **规避/解决**：conf 强制 `listen-address=<内网IP>` + `bind-interfaces`（只绑私网地址，天然绕开 stub 冲突且不暴露公网），面板校验拒绝 0.0.0.0/::与公网地址。**预检必须按绑定目标判定冲突**：Linux 同端口仅「通配绑定（0.0.0.0/*/::）」与「同地址精确绑定」互斥——resolved stub 只绑特定地址 127.0.0.53，与内网 IP 的精确绑定可共存；首版预检一刀切拦截所有非 dnsmasq 的 53 监听，真机首部即被 stub 误拦（2026-10-08 热修正：通配/同地址才拦截，其余特定地址监听降级为提示）。host 网络容器下 `ss -p` 可见 dnsmasq 进程名，重部署场景按进程名放行自身占用。
- **来源**：2026-10-08 M27 内网 DNS 设计（core/internal/service/dnsmasq.go，真机部署实测后如有补充再更新本条）

### 隔离目录构建部署：/health 版本串是新的、前端却是旧的

- **现象**：为绕开并行会话的半成品文件，用临时目录拷贝仓库构建部署；连续三轮部署 `/health` 版本串都对，但浏览器跑的前端始终是旧代码（新卡片渲染不出）。
- **根因**：临时副本里的 `core/internal/web/dist`（go:embed 源）是拷贝时刻的快照；后续在真实工作区重建的前端产物只更新了真实工作区的 dist，没有同步进临时副本，go build 一直把旧前端嵌进去。
- **规避/解决**：① 部署后除 `/health` 外必须比对入口 chunk：`curl /` 取 `index-*.js` 与本地 `dist/assets/index-*.js` 比对（特征串 grep 二进制也行，但 minify 后中文文案才是稳定特征）；② 临时目录方案下，每次前端重建后要 `cp -r dist 临时副本/core/internal/web/dist` 再 go build；③ 并行会话修完自己的文件后，尽快回归真实工作区构建，避免快照漂移。
- **来源**：2026-10-08，M27 三轮「部署成功但前端没更新」（版本串 m27c/d/e 嵌的都是 m27b 前端）。

### Windows 构建嵌入 dist 被并行进程锁定：robocopy /MIR 方向语义与处置

- **现象**：`rm -rf core/internal/web/dist` 报 Device or resource busy（并行会话的 ypanel-full.exe 等进程持有）；robocopy 清目录时误把方向写反（`robocopy dist tmp_empty /MIR` 是 dist→tmp），随后 `cp -r src dist` 因目标已存在落成 `dist/dist/` 嵌套，embed 编译报 "contains no embeddable files"。
- **根因**：robocopy /MIR 语义是「把**第一个**参数镜像到**第二个**参数」（源→目标），与直觉的"清理工具"用法相反；`cp -r src dest` 在 dest 存在时会嵌套一层。
- **规避/解决**：同步产物统一用 `robocopy <src> <dst> /MIR`（源在前目标在后，cmd 下 `>nul & exit /b 0` 吞掉 0-7 的成功退出码防 bash 误判失败）；被锁的空目录无需删除，/MIR 可向其中写入文件；同步后必须 `ls dest/assets | wc -l` 与源对账再编译。go:embed 报 "no embeddable files" 先查目录是否嵌套/为空，再查并行锁。
- **补充（cmd //c 包装的两个变体坑，2026-10-08）**：① Git Bash 下 `cmd //c "robocopy x y //MIR"` 会把 `//MIR` **字面**传给 robocopy（报「无效参数 #3」）——cmd //c 的引号参数不走 MSYS 斜杠转换，双斜杠并不是转义手段；正确做法 `MSYS_NO_PATHCONV=1 cmd //c "robocopy \"$SRC\" \"$DST\" /MIR ..."`，src/dst 先 `cygpath -w` 转 Windows 绝对路径（NO_PATHCONV 下相对路径按当前 cwd 原样拼接，曾把源拼成 `web/.../web/apps/...` 双层路径）。
- **来源**：2026-10-08，M30 部署构建（与并行会话共仓环境的 embed 同步）。

### 双会话并行部署同一台机器：半写产物被 systemd 拉起 → Exec format error

- **现象**：142 的 ypanel 服务循环 `Failed to execute /opt/ypanel/ypanel: Exec format error`，登录接口无响应。
- **根因**：两个会话同时向 /opt/ypanel/ypanel 推送各自构建并 restart——一方 `put` 写到一半，另一方（或自身流程）触发 restart，systemd 在不完整/错误格式的文件上 EXEC 失败。
- **规避/解决**：推送后必须 `file /opt/ypanel/ypanel` 验证 ELF + `curl /health` 校验**版本号字符串**（只看 active 不够）；产物用独立本地文件名（bin/ypanel-<tag>）防本地互踩；发现被覆盖立即重推。根治需部署锁（远端 flock），暂以"推完即验"缓解。
- **来源**：2026-10-08，M31 部署与并行会话互踩。

### 隔离构建剥离并行会话半成品：sed 整行删除会殃及同行其它字段

- **现象**：M51 内网浏览器部署后，本地构建/验收全绿，142 上「创建代理会话」接口 500 panic（nil pointer）；且此前一轮协议层 curl 预检却是全绿的（跑在旧二进制上），极具迷惑性。
- **根因**：并行会话把我的 `WebGW: webgwSvc` 与其半成品 `Dashboard: dashboardSvc` 合并进了 Deps 字面量**同一行**；隔离构建用 `sed '/Dashboard/d'` 剥离半成品时把整行删掉——编译照样通过（引用点一并被删），运行期 WebGW/Src2/Creds/LogCentral 全部 nil。
- **规避/解决**：剥离并行半成品用**字段级替换**不用整行删除（`s/, Dashboard: dashboardSvc,/,/`，注意逗号锚定与保留——替换后同行其余键仍在）；替换后 grep 断言自己的接线键还在（`grep -c "WebGW: webgwSvc"`）再编译；「本地全绿、部署后个别接口 panic」先 diff 隔离副本与真仓的关键装配行，再怀疑代码本身。
- **来源**：2026-10-09，M51 内网浏览器（1050-m42 修复）。

### Windows 上初始化"分发类"git 仓库：首推前必须先加 .gitattributes 锁 LF

- **现象**：`git init` 后直接 add，全仓库报 `LF will be replaced by CRLF` 警告；Windows 上 `core.autocrlf=true` 时克隆检出的 compose/yaml 全变 CRLF，Linux 端（面板浅克隆读包）行为不确定。
- **根因**：autocrlf 只管"检出时转 CRLF"，仓库内容虽存 LF，但跨平台分发的仓库（如 YPanel-AppStore 应用源，面板直接读检出文件）检出字节随平台漂移。
- **规避/解决**：首推前放 `.gitattributes`（`* text=auto eol=lf`，二进制由 auto 检测跳过）+ `git add --renormalize .`；未推送前可直接 `git commit --amend` 并入首提。
- **来源**：2026-10-09，YPanel-AppStore 仓库初始化（GitHub/Gitee 双推）。

### 商店源编辑 URL 后同步仍走旧地址：yp-git 克隆缓存不随 URL 失效

- **现象**：面板「源管理」把 yp-git 源从 `file:///opt/ypanel/store-seed` 改为 Gitee 地址，点同步"成功"，应用清单还是旧的。
- **根因**：`StoreService.UpdateSource` 改 URL 时不清理 `data/store-sources/src-<id>` 克隆缓存，`gitCheckout` 见 `.git` 存在只做 `fetch origin`——origin 仍指向旧地址（store.go）。
- **规避/解决**：临时绕过 = 改 URL 后删服务端 `data/store-sources/src-<id>` 再同步（142 已如此处理）。**已修（2026-10-09）**：`gitCheckout` 复用缓存前先 `git remote set-url origin <最新地址+token>`（store.go，URL 与 token 轮换同修；clone 时 bake 进 .git/config 的旧地址/旧 token 是根因），回归测试 `TestGitCheckoutFollowsURLChange`（红绿验证：无修复时检出内容停留旧源）。
- **来源**：2026-10-09，YPanel 官方源切换 Gitee（142 实测复现）。

### 公开发布体系首建（2026-10-09）：GitHub/Gitee 双仓 + CI Release + 自更新 + 一键脚本

- **背景**：仓库 github.com/mcyudream/YPanel + gitee.com/mcyudream/ypanel（均新开空仓）。工作区 466 个未提交文件按域拆 7 笔提交（shared/agent/core/web/ops/docs/ci）；提交后发现根目录杂物误入（.workbuddy/.zcode/devcode* worktree 残留/m28-dist/tmp/design/散件截图）——**git filter-branch --index-filter 从全部 64 笔历史抹除 + refs/original 清理 + reflog expire + gc --prune=now + 双远端 force push**（新仓无协作者时安全；GitHub 网页可能有 CDN 缓存残留，稍后自行消失）。.gitignore 锚定根目录补条目防再犯。
- **坑一：npx vite 解析到 npm-cache 独立包**——`npx vite build` 在 node_modules/.bin 解析失败或环境异常时会**静默回退**到 `~/AppData/Local/npm-cache/_npx/` 下载的独立 vite/rolldown，版本与 workspace 不匹配 → rendering chunks 阶段 exit 127 静默崩溃、无错误输出。构建一律用 **`pnpm exec vite build`**（强制 workspace 本地依赖）；隔离验证用 git worktree + 独立目录 pnpm install。
- **坑二：vite alias 指向仓库外兄弟目录（../yudream-web-os）导致 CI 不可构建**——桌面工作台 webos 库是本地 monorepo 无远端，CI checkout 只有 YPanel 本体 → `UNLOADABLE_DEPENDENCY`。修复=**vendor 进仓库**（web/vendor/yudream-web-os/，仅 5 包 src+package.json 约 428KB），vite.config.ts/js 双写 + tsconfig.app.json paths 三处同步改指仓内路径；上游修复后手动同步覆盖 vendor。
- **坑三：workflow 步骤默认在 repo 根执行**——go.mod 在 core//agent/ 子目录，Build binaries 步骤必须 `working-directory: core`（本地模拟时手动 cd 过、写 workflow 时漏掉）。CI 调试三技巧：①Actions 日志 API 需认证——`git credential fill` 取本机已存 token 拉 logs；②tag 触发的 workflow 改完要**删远端 tag 重打**（v0.9.0 重打了三次）；③`pnpm --filter './apps/*' -r exec vite build` 在 CI 正常工作。
- **坑四：安装脚本必须输出安全入口段**——M49 SecurityGate 对 login 也要求入口（?entry=/X-Safe-Entry/cookie 三选一，否则 404 空 body），首启自动生成 8 位入口只打在 journalctl。quick_start.sh 安装完成后从 `journalctl -u ypanel` 解析 `安全入口已自动生成` 的 entry 值拼进「访问地址」输出，否则用户装机后进不了面板（142 真机同款坑重演）。
- **自更新链路**：GitHub/Gitee releases/latest 双源并行探测（gitee 无 release 时 404 属预期，配 GITEE_TOKEN secret 后 CI 镜像发布自动启用）→ agent 主机侧 curl 下载+sha256sums 校验+解包 → 复用本地 apply 通道（备份 ypanel.bak → 替换 → systemctl restart，detached 脚本）。真机验证 v0.9.0→v0.9.1 无损升级 ✓。
- **Gitee Release 镜像步三坑（CI 里 continue-on-error 会吞错，必须拉步骤日志看）**：① step 的 `if` 读不到 step 自身 env（`GITEE_TOKEN` 要在 **job 级** env 注入）；② `RID=$(... | grep -o ...)` 无匹配时 grep 返回 1，`set -e` 直接杀步骤（管道尾必须 `|| true`）；③ Gitee 建 Release `POST /repos/{o}/{r}/releases` 的 **target_commitish 必填**（tag 已存在也不可省，缺了报 `{"messages":["target_commitish is missing"]}`），且 **JSON body 含未转义中文直接 400 HTML 页**（body 保持 ASCII）。GitHub repo secrets 写入：GET actions/secrets/public-key → PyNaCl SealedBox 加密 → PUT（PublicKey 传 base64 解码后的 32 字节 raw）。发行包只出 CI 一份，Gitee 与 GitHub 同源——拉 GitHub Release 资产上传 attach_files 即镜像。
- **来源**：2026-10-09 发布体系首建（GitHub run 37909074629 绿；143 真机 v0.9.1 装机+自更新双验证）；Gitee 镜像当晚启用（v0.9.1 双平台同源附件实测可下载）

### M54 节点体系四坑（2026-10-09 晚）

- **gitee raw 分发有顽固缓存**：`curl raw/main/xxx.sh` 拉到的可能是旧版（带 `?t=` 时间戳也无效），「刚推的脚本远端不生效」排障先 `grep 特征串 本地拉到的文件`；临时手段 sftp 直推。
- **has_tty 检测 `[ -e /dev/tty ]` 不可靠**：paramiko/CI exec 会话无 controlling terminal，/dev/tty 节点存在却打不开（ENXIO）——`[ -e ]` 通过、实际 printf 就炸。必须实测打开：`{ printf '' >/dev/tty; } 2>/dev/null`。
- **GitHub runner 出口对 gitee attach_files 大文件上传不可行**：30MB 附件零字节挂满超时，而本地/国内机上传秒级。CI 只建 Release 骨架（180s 快败），**正式镜像 = 本地跑 deploy/mirror-release.sh <tag>**；替代下载通道：GitHub API artifact（`git credential fill` 取 token → GET /actions/runs/{id}/artifacts → zip 含全部产物，不走被墙的 objects CDN）。
- **sha256sums 条目按文件名匹配**：下载保存名写死（ypanel-linux.tar.gz）与 sums 带架构名（ypanel-linux-amd64.tar.gz）对不上必炸——文件名从 URL basename 保留。另 CheckAgentUpdate 类布尔判定字段注意每个分支显式赋值（漏置 else 分支的 true 导致恒 false）。
- **来源**：2026-10-09 M54（143 真机：面板自更新 v0.9.3 ✓ + node-143b v0.9.1→v0.9.3 一键升级 7s 切换心跳确认 ✓）

### 142 测试机端口/路径速记：9428 是 VictoriaLogs（vmui 挂根路径）、面板根路径 / 恒 404

- **现象**：142 上临时起服务挑 9428 会静默绑不上（docker-proxy 占用，nohup python3 无声失败），后续请求全打到 VictoriaLogs；vmui 的 Web UI 挂在**根路径**（`/` 返回 200 text/html），`/vmui/` 反而 400 "unsupported path requested"。面板自身 `curl /` 无论带不带 entry 头都是 404，但 `/assets/` 200、`/health` 200——根路径 404 是安全入口开启后的常态，不代表面板坏了。
- **规避/解决**：142 上做代理/网关类验收，临时目标服务用空闲高位端口（如 19528）；探测 VictoriaLogs 用根路径；判断面板存活用 `/health`，判断前端产物完整用 `/assets/` 下真实 chunk。
- **来源**：2026-10-10，M56 webgw 验收（9428 被占导致首轮验收打到 vmui 上，路径探测逐个澄清）。

### 磁盘满时段的 php 应用「源码覆盖」会产出 size 异常的坏文件：页面能跑但静态资产全是乱字节

- **现象**：Adminer（php 应用）页面有样式表 link、HTTP 200、大小「正常」，但浏览器 0 条规则完全无样式，同时页面顶部有 `PHP Warning: Trying to access array offset on null ... on line 1452`。初查极具迷惑性：curl 状态行 `200 text/css 47791B` 一切「正常」，差点归因于新上线的 webgw 注入层。
- **根因**：`adminer.php` 在凌晨磁盘保护触发时段（03:52 mtime）被源码覆盖写坏——size 从官方 476,603B 膨胀到 645,217B，中间混入约 168KB 垃圾块（头尾 PHP 代码完好，CSS 常量区损坏），PHP 运行到损坏区即 warning、内嵌资产输出乱字节。**与网关/代理完全无关**（直连容器 `od -c` 出的是同一份乱字节是铁证）。webgw 注入排查中「样式表 0 规则」等怪象全是该坏文件的伴生症状。
- **规避/解决**：①「HTTP 200 = 内容正确」不成立——排查静态资产问题必须 `od -c` 看前几十字节 body，别只看状态行；②跨层对比定位法：直连容器 body → 网关 body → 浏览器 body，谁的字节都一样就与中间层无关；③php 应用文件损坏用商店包内 `package/source/` 干净文件 md5 对照（`/opt/ypanel/data/store-sources/<src>/apps/<app>/<ver>/package/source/`），`docker cp` 覆盖即修复；④磁盘保护触发时段（02:30–03:55）内发生的文件写入一律怀疑损坏，重装应用比逐文件排查快。
- **来源**：2026-10-10，M56 浏览器层验收期用户报「adminer 没有 css」（app-adminer-test，磁盘 100%→保护触发→恢复时间线吻合）。

### 真机 E2E 全线「服务端 404」先怀疑测试脚本自身：urllib data=None 且未传 method= 一律发 GET

- **现象**：M58 NAT 接管 E2E 中，create/import（带 body）全部成功，而 disable/enable/delete（无 body）全部返回 `{"code":404,"message":"not found"}`（web.go NoRoute 兜底）。症状极具迷惑性：同模块无参路由正常、带 `:id` 路由全灭，差点定性成「gin 路由树冲突」，先后排查了二进制路由串、本地复刻 gin 树、进程身份、启动日志——服务端从头到尾没问题。
- **根因**：`urllib.request.Request(url, data, headers)` 在 `data=None` 且未显式传 `method=` 时按 data 推断方法，一律发 **GET**——POST/DELETE 调用实际全变成了 GET，落到 NoRoute。同理 `curl -X POST` 与 urllib 行为差异要分清。
- **规避/解决**：Python 测试脚本构造 Request 一律显式 `method=method`；E2E 见到 NoRoute 404 先用 `curl -X POST` 直打同 URL 对照（142 本机 curl 立刻成功即暴露脚本问题），再怀疑服务端。另：iptables `-S` 对 `-d a.b.c.d` 恒显示为 `a.b.c.d/32`，断言字符串按显示形态写。
- **来源**：2026-10-10，M58 NAT 接管 142 真机 E2E（假阴性 5 项，修正脚本后 20/20）。

### 磁盘保护压停容器后的标准恢复序：扩容 → 一键恢复 → 竞态补拉，容器不会全自愈

- **现象**：低水位触发保护后，unless-stopped 容器被停+改写重启策略（防复活）；处于触发态时**新起的容器也会被周期巡检压停**。恢复磁盘后按快照「一键恢复」拉起容器，仍有一批立刻变 Exited——restore 拉起与恢复前最后一个压制周期竞态，且 restore 只跑一次不会重试；触发后才装的容器（如磁盘满期间装的商店应用）不在快照里，永远没人拉。
- **规避/解决**：恢复三步：① 扩容/清盘使余量回到阈值上（等一个巡检周期确认 `diskguard/status` 各节点 `triggered:false`、事件 restored_at 已写）；② 面板磁盘保护页一键恢复（按快照还原重启策略并 start）；③ 补拉：`docker ps -a` 里仍 Exited 的面板管理容器（`app-*`/`db-acc-*`，排除一次性 init 容器与已卸载残留）手动 `docker start`——快照还原过策略，start 一次即可长期自起。触发态未解除时**不要**急着 start 容器（会被再压停一轮）。
- **来源**：2026-10-10，142 扩盘 24G→48G 后恢复全量容器实战（restore started 名单内半数被竞态停掉需补拉）。

### 并行会话发布资产时切分支会重置工作区：未提交修改会被无声清掉

- **现象**：M68 开发期间另一会话在**同一个仓库**发布 v0.9.34/0.9.35 资产（`assets/vX` 孤儿分支，仅含 release 包）；其 checkout 孤儿分支期间，工作区源码文件整体消失（`ls core/internal/service/` 只剩 3 个未跟踪文件），切回 main 后**所有未提交的文件内修改丢失**（新文件幸存，已跟踪文件的修改全部回到 HEAD）。中途还观察到「补丁刚打好、几分钟后再看又被回滚」的反复覆盖。
- **根因**：单仓库双用途（main=源码 / assets/vX=发布资产孤儿分支）。发布流程 checkout 孤儿分支 = 把工作区所有 main 跟踪文件删掉；切回 main 恢复的是 HEAD 内容——期间任何未提交修改无处可躲。这不是 git 异常，是流程性冲突。
- **规避/解决**：① 并行会话活跃期**禁止**依赖工作区保存成果——每个阶段完成立即 `git commit`（显式列文件，禁 `add -A`，防止把并行会话半成品带上 main）；② 被清后从 git 恢复：`git checkout -- <path>` 只救已跟踪文件，未跟踪新文件天然幸存；③ 修改动作前先 `git status` + 关键锚点 grep 验证在位（本次 driver.go 补丁被打掉后编译报 undefined 才发现）；④ 长期解法：发布资产挪独立仓库或 `git worktree`，与源码工作区物理隔离。
- **来源**：2026-10-13 M68 实施全程（第一批 23 文件 2600 行被迫重做后立即提交 d98e579 自保；v0.9.34→0.9.35 两次发布各清场一次）。

### Docker 宿主机 FORWARD 默认 DROP 拦截「NAT 端口转发→内网其他主机」——放行要挂 DOCKER-USER 且用子链

- **现象**：YPanel NAT 转发（nat 表 DNAT/MASQUERADE）下发成功，但「公网端口 → 内网另一台主机」的流量全部不通；`iptables -L FORWARD` 策略为 DROP。
- **根因**：DNAT 只改目的地址，转发是否放行取决于 **filter/FORWARD**；dockerd 启动会把 FORWARD 默认策略设为 DROP（ufw inactive 也会这样），面板原实现只下发 nat 表，FORWARD 无放行规则 → 必丢。
- **修复**（YPanel M69）：apply 脚本追加 filter 段——filter 表自建 `YPANEL_FWD_FLT` 子链挂进 **DOCKER-USER**（Docker 官方用户链，dockerd 重启/重排 FORWARD 不清它）；子链首条 `conntrack --ctstate RELATED,ESTABLISHED ACCEPT`（**回程目的地址已被 conntrack 还原，只放去程必丢回程**），随后每条启用规则 `-A -d 转发目标 --dport 目标段 -m comment ypanel-fwd-<ID> ACCEPT`；链随面板整链重建幂等管理；DOCKER-USER 不存在（无 Docker 的纯转发机）自动跳过整段。删除规则=子链重建自动清理，无需单独摘除。
- **运维坑**：systemd 兜底脚本手工往 FORWARD 插规则可用但会与面板接管重复；迁移顺序=面板升级（启动重放自动挂 DOCKER-USER）→ `systemctl disable --now` 兜底服务 → 按精确 spec 删兜底 FORWARD 规则 → 内网节点发 SYN 看 YPANEL_FWD_FLT 计数器增长确认接管。生产实测删除兜底瞬间零断流（conntrack 条即时承接回程）。
- **排查工具**：`iptables -L <链> -v -n` 计数器是转发链路验证的最强信号——先发包再看计数器增量，比连不通猜原因快得多。注意本机 `127.0.0.1` 测试不匹配带 `-i ens18` 的 DNAT 规则（本地生成走 OUTPUT/lo），要从另一台内网机器发 SYN。
- **来源**：2026-10-13 生产 NAT 转发排障（v0.9.38 发布，用户定位 + 面板实现三处修复）。

### Release 工作流成功不代表 GitLab 已镜像：缺密钥跳过、HTTP 错误被忽略都会假报成功

- **现象**：GitHub v0.9.43 已发布且工作流总体成功，GitLab 最新发行版仍是 v0.9.42；检查具体步骤才发现 GitLab 同步被跳过。
- **根因**：仓库没有 `GITLAB_TOKEN`，旧步骤用 `if` 静默跳过并设置 `continue-on-error`；实现还没有推送源码与标签，创建 Release 不带 `ref`、不检查 HTTP 状态，上传失败后继续，且误把 `/uploads/...` 当成站点根路径。仅补一个 Secret 不能保证旧流程完成镜像。
- **规避/解决**：配置项目专用的 `api` + `write_repository` 令牌；账号密码可用于 Git HTTPS 推送和网页登录，但不能直接充当 `PRIVATE-TOKEN`。GitLab 镜像独立于 Gitee，缺配置与 HTTP 错误必须失败；`deploy/mirror-gitlab-release.py` 只复制现有 GitHub 资产，检查两个架构和校验文件后，在临时 bare 仓库原子、非强制推送 main/tag，逐文件追加到 `assets/<tag>`，全部完成才登记 Release 链接，最后匿名下载三个附件逐个核验 SHA-256。补同步使用 `Mirror GitLab release` 的手动入口，不重跑构建、不移动版本标签。已有资产分支只允许补充缺文件，已有内容与源资产不一致时停止覆盖；中途失败可从已校验的文件子集继续。
- **传输补充**：GitHub runner 首次补同步时，三个源附件均在数秒内下载完成，但约 83 MB 的 GitLab Git 推送报 `curl 92 HTTP/2 ... PROTOCOL_ERROR`；HTTP/1.1 的 chunked 推送也长时间无响应。脚本改为逐文件推送，按 GitLab 主机限定 `http.version=HTTP/1.1`、`http.postBuffer=268435456`（单个资产小于该缓冲区，以固定 Content-Length 发送），并设置低速超时，不修改开发机全局 Git 配置。这里提高 postBuffer 仅用于规避该入口的 chunked 上传兼容问题，不能作为所有 Git 推送错误的通用修复；不能把 `Everything up-to-date` 尾行当成功，必须检查 Git 退出码及匿名下载摘要。
- **本机补传下载**：本次环境直连 GitHub Release / CI artifact 的单连接下载很慢，原始 CI artifact 支持 HTTP Range 分段并发下载。每段必须核对 `206`、`Content-Range` 和字节数，拼接后先校验 artifact API 给出的 ZIP SHA-256，再校验三个 Release 资产各自的摘要与 `sha256sums.txt`。本地补传复用与 GitHub main 提交一致的已提交 Git 对象，避免重复跨境拉取；不得用重新构建的文件替代同版本已发布资产。
- **复验（2026-10-31）**：v0.9.44 在同样的 HTTP/1.1、固定 Content-Length 配置下，GitHub runner 向该 GitLab 入口上传首个 43 MB 文件仍达 600 秒超时；这些参数不能保证跨境链路可用。源码和标签已同步也不代表发行附件已到位。补传仍使用 GitHub CI 原始 artifact，先校验 ZIP 及三个 Release 资产摘要，再从可用链路上传，最后匿名下载验收。
- **来源**：2026-10-30，v0.9.43 GitLab 发行镜像补齐（`.github/workflows/release.yml`、`.github/workflows/mirror-gitlab.yml`、`deploy/mirror-gitlab-release.py`）。


### Gitee 的 Git Token 用户名与仓库权限要分别核实

- **现象**：Git HTTPS 推送使用账号名时返回 `The token username invalid`；改用 `oauth2` 后面板仓库成功，同一个 Token 推商店仓库仍返回 `The token is not authorized to access this project`。
- **根因**：Token 的 Git 认证用户名约定与普通账号密码不同；能够调用 API 或写入一个仓库，不能证明可以写入另一个仓库。
- **规避/解决**：Token 用 credential helper 从环境变量读取，用户名用 `oauth2`，不嵌入 URL、不输出密钥；按目标仓库验证写权限。同步商店被 403 拒绝时明确报告权限阻塞，不能因为面板源码推送成功就声称三源已同步。
- **来源**：2026-10-31，v0.9.44 发布，临时 GitHub Actions 发布任务；Gitee Feedback I1BGZG。

### Gitee 先建 Release 会在旧 main 上生成标签，上传管道还能吞掉超时

- **现象**：v0.9.44 的 Gitee 镜像步骤显示成功，但两个二进制上传均超时；远端标签剥离后的提交为旧 main，后续正常推送正确标签被拒绝。
- **根因**：旧工作流创建 Release 时传 `target_commitish=main`，没有先同步源码与标签；API 自动在 Gitee 当时的 main 上创建了带注释标签。附件上传使用 `curl | head` 且没有 `pipefail`，管道末端成功掩盖了 curl 的失败。
- **规避/解决**：发布前先同步源码，核对标签剥离后的提交与源标签一致，再创建 Release；附件必须检查 HTTP 状态、响应结构、资产列表与下载摘要。已有标签指向不同提交时停止覆盖，未完成镜像应明确标记，不能当作有效发行版。不能只比较带注释标签对象的 SHA，也不能只看 Actions job 的 success。
- **来源**：2026-10-31，v0.9.44 发布；release.yml、GitHub Actions 日志、Gitee `ls-remote` 实测。

### Agent 安装和配对耦合会消耗配对码、误删旧凭据并掩盖真实错误

- **现象**：纯节点安装强制先提供面板地址与 10 分钟有效的配对码；重装前删除 `agent.json`，配对失败后原节点无法续启；任何 `-pair-only` 失败都进入旧版回退，再次请求同一个配对码。凭据写入失败仅记 warning，却仍向安装脚本返回成功。
- **根因**：安装、凭据交换与服务启动没有分别判断结果；用「文件存在」判断成功时混入旧文件，用「命令失败」判断旧版本时混入真实业务错误。配对 HTTP 未先检查状态，403 JSON 与空 token 也会被接受；原出口探测绕到公共 DNS 地址，与面板的实际路由可能不同。
- **规避/解决**：独立安装只注册带 `ConditionPathExists` 的服务；`ypagent pair` 在凭据持久化后才配置并启动服务。凭据先做落盘条件检查，再以同目录 0600 临时文件原子替换，失败保留旧凭据。安装即配对用独立临时目录，确认新文件生成后才替换；仅通过帮助中的能力检测选择旧版回退，业务失败不重试。HTTP 状态、业务码、非空 token 分别验证，禁止跟随重定向，设置超时；通配监听按到 core 的路由生成节点地址，显式地址用 `net.JoinHostPort` 支持 IPv6。帮助输出不能展示环境变量中的配对码或 PSK 默认值。验证使用 HTTP 测试服务、隔离目录和 systemctl 替身，不操作实际宿主服务。
- **来源**：2026-11-15，Agent 独立安装与后续配对（`deploy/quick_start.sh`、`agent/cmd/agent/{main,cli,pair_cli}.go`、`agent/internal/pair/pair.go`）；新增回归在旧逻辑上复现错误，修复后通过。

- **兼容补充**：凭据续启服务通过 `UnsetEnvironment` 清除 `YPANEL_AGENT_TOKEN/YPANEL_CORE_URL/YPANEL_PAIR_CODE`，避免旧单元或 EnvironmentFile 中残留的手工 PSK/一次性配对参数抢占凭据模式。安装时显式清空手工 PSK 环境变量再执行配对；独立手工 PSK 启动仍保持原来的优先级。

### systemd 的 ConditionPathExists 不接受命令行式路径引号

- **现象**：生成 `ConditionPathExists="/绝对路径/agent.json"` 后，`systemd-analyze verify` 打印 `path is not absolute, ignoring`，但进程仍返回 0；服务的待配对保护条件实际被忽略。
- **根因**：`ConditionPathExists` 把整行当作路径，外层引号会作为路径字符保留；`ExecStart` 则有自己的参数引号、`$` 变量及 `%` specifier 展开规则。只检查验证器退出码也不足以发现被忽略的指令。
- **规避/解决**：条件路径使用原始绝对路径并将 `%` 转义为 `%%`，不套参数引号；`ExecStart` 逐参数转义引号、反斜杠、`%` 和 `$`，不使用 shell 转义函数。拒绝控制字符；用包含空格、`%`、`$` 的临时路径执行 `systemd-analyze verify`，同时断言没有 `ignoring` 诊断。
- **来源**：2026-11-15，后配对的自定义数据目录与监听参数持久化（`agent/cmd/agent/pair_cli.go`、`pair_cli_test.go`），系统自带验证器实测。

### 安装源回退必须覆盖发包下载和校验，不能只看最新版 API

- **现象**：发版镜像的 latest API 能读到标签，但缺少目标架构附件或校验文件。仅在解析 API 失败时换源，安装仍会因附件 404 中断，或者误用另一源的校验文件。
- **根因**：Release 元数据与附件分别发布。GitLab 的最新发行版 API 还会返回重定向，版本资产使用 `/-/releases/<tag>/downloads/<file>`，与 GitHub/Gitee 路径不同。分别走两次 latest 资产链接也可能在发版切换时跨版本。
- **规避/解决**：每个候选源先锁定标签，用它的固定直链下载校验文件和目标架构包，再校验对应文件名的唯一摘要。任一步失败都不使用该包，自动模式再试下一源；固定版本时回退不得更换标签。安装与服务变更只在校验成功后执行。
- **来源**：2026-12-24，GitLab 安装源接入（`deploy/quick_start.sh`、`deploy/quick_start_test.py`）；GitLab 匿名双架构下载校验及缺附件、错摘要的隔离回归。
