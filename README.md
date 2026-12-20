# MeowPan

MeowPan 是支持 SQLite 和 PostgreSQL 15+ 的私有网盘。Go 服务可内嵌网页和 OpenAPI，也可独立运行 API 和后台任务。管理员统一配置存储，用户通过网页、WebDAV 或 [Windows 同步客户端](desktop/README.md) 访问文件。

在网页按 `Ctrl + K`（macOS 为 `⌘ + K`）可跨目录搜索文件、打开页面或执行常用操作。手机上点文件名即可预览，点复选框进入多选。列表的「显示列」可调整需要查看的属性。

- **连续预览**：打开图片、PDF、音视频或支持的文本文档，用左右方向键或横滑切换当前页的可预览文件。图片放大后可拖动查看细节。编辑文本时保留草稿，保存冲突时仍可复制内容。
- **搜索和常用搜索**：打开项目目录，在顶部搜索框输入关键词，切换到「含子目录」。点筛选按钮可组合文件类型、扩展名、修改日期、大小和存储策略。点「保存当前搜索」后，在其他设备登录同一账户也能从「常用搜索」打开最新结果。
- **传输队列**：暂停后点「继续」只补传缺少的分片。断网等待的上传会在重连后继续，手动暂停的任务保持暂停。多选文件或选择文件夹后点「打包下载」，可在队列中取消或重试。仅选择多个文件时也可选「分别下载」。
- **后台复制和转存**：选择目标目录时勾选「后台复制」或「后台保存」。单个项目包含至少 100 个文件或达到 64 MiB 时自动转到后台。提交成功后可以关闭网页。在传输队列或任务中心查看进度、暂停、继续或取消；完成后点「打开所在位置」。暂停会保留已复制的文件和预留空间，取消后重试会从头开始。
- **离线下载**：新建下载时粘贴链接或拖入种子文件。磁力链接和种子可选「转存网盘」或「仅保存在节点」，也可指定首选节点。在任务中心查看执行节点、已下载字节、转存结果，或暂停、继续和定位文件。管理员可在「后台任务 → 下载节点」批量检测连接并单独重试失败项。
- **分享合集**：勾选多个文件后，打开「更多 → 分享」，可以再从其他目录添加内容。访客用同一个链接预览、下载单项或打包整个合集。同名文件自动编号。「我的分享 → 管理内容」可以更换成员和预览、下载权限，保留原链接。分享文件夹会包含其中后续新增的内容。
- **保存到我的网盘**：打开分享链接，选择文件、文件夹或整个合集，点「保存到我的网盘」并选择目录。重名时自动保留两份。转存占用自己的空间，原链接撤销后仍可使用已保存的副本。
- **管理分享和回收站**：在「我的分享」点更多按钮，修改有效期、续期已过期的链接、添加或重置提取码。可按文件名、提取码保护和有效状态组合筛选。回收站支持跨页勾选并还原，改搜索词会清除已选项。

## 核心能力

- **批量整理**：勾选多个项目后，可选择「批量重命名」添加前后缀、查找替换或统一编号，预览新名称后提交。复制和移动时可以选择目标目录，遇到同名项目可保留两者或提示冲突。失败后只重试未完成的项目。窄屏下从「更多」打开这些操作。
- **文件与上传**：按目录分页浏览、搜索定位、自建分类和批量归类、分片续传、S3 兼容存储浏览器直传与代理回退。支持 Range 下载、回收站、版本下载与还原、WebDAV 文件锁。移入回收站后，可在 8 秒内点「撤销」还原成功移入的项目。
- **团队协作**：文件与目录授权，按用户、组或匿名访客分配权限。「与我共享」汇总授权项目，支持链接协作、匿名投稿审核、默认分享、再分享、收费访问和按相对路径下载的目录直链。
- **存储调度**：16 种驱动，覆盖本地、远程节点、8 类对象存储、WebDAV 和 5 类外部云盘。支持一组多策略、目录继承、按权重选盘、批量迁移与挂载导入。后台存储管理按策略显示已用、上传预留及可用容量，支持跨页检测和单独重试失败项。
- **文件应用**：ZIP 预览、压缩、批量解压，图片编辑、媒体信息、ePub 文本与 OBJ 线框预览，接入 ONLYOFFICE 后可用 WOPI 编辑文档。支持 HTTP(S) 离线下载、Aria2 与 qBittorrent 任务节点。
- **账户与运营**：多账户切换、两步验证、Google、GitHub、Entra、Logto、通用 OIDC、QQ 绑定登录及注册邮箱域管理。支持通知收件箱、邮件订阅、Webhook、全站登录提示、按用户组定时发布公告、举报回执、分享申诉与审计归档。
- **计费**：会员、容量包、兑换码、积分及收费分享分成。支持微信支付、支付宝、Stripe、自定义渠道及管理员确认线下到账。金额以人民币分计，容量使用十进制 GB/TB。
- **多端**：Windows x64 双向同步和 NTFS 按需下载。网页支持安装为 PWA，首页、主导航及设置等界面提供中英文切换。离线缓存仅覆盖应用外壳，文件离线使用可选 Windows 完整同步。

## 快速开始

### 1. 本地开发（双服务）

```bash
npm --prefix app ci
npm run dev:server   # Go API + Worker -> http://127.0.0.1:8080
npm run dev:web      # Vite 前端 -> http://localhost:5183（代理 /api、/dav、/d、/oauth、/metrics）
```

分别在两个终端启动服务，打开 [本地工作区](http://localhost:5183/)。**首个注册账号自动成为管理员**。新站点先在受控网络完成初始化，再开放访问。

### 2. 单二进制打包（内嵌前端与 OpenAPI）

```bash
npm run build:all        # 当前平台单二进制
npm run build:oci:arm64  # 甲骨文美西 ARM64 Ampere A1 单二进制
npm run build:oci:amd64  # 甲骨文美西 AMD64 单二进制
```

打包产物在 `dist/release/`。本机运行内嵌版时设置对外地址，让分享链接指向实际监听端口：

```bash
MEOWPAN_BASE_URL=http://127.0.0.1:8080 ./dist/release/meowpan-linux-arm64 --role=all --web-mode=embedded
```

Windows PowerShell 示例：

```powershell
$env:MEOWPAN_BASE_URL = 'http://127.0.0.1:8080'
.\dist\release\meowpan-windows-amd64.exe --role=all --web-mode=embedded
```

Windows 同步客户端单独构建：在 Windows x64 安装 .NET 8 SDK 后执行 `.\desktop\build.ps1`。将 `desktop/publish/MeowPan.Sync.exe` 置于网盘服务程序同一目录，或设置 `MEOWPAN_WINDOWS_SYNC_PATH` 为其绝对路径，重启服务后可从客户端下载页获取。

### 3. 前端独立部署（Cloudflare Pages / Vercel / Nginx）

```bash
# 后端纯 API 模式
MEOWPAN_WEB_MODE=api-only MEOWPAN_BASE_URL=https://pan.example.com MEOWPAN_ALLOWED_ORIGINS=https://pan.example.com MEOWPAN_COOKIE_SECURE=true MEOWPAN_COOKIE_SAMESITE=none ./meowpan

# 前端独立构建
cd app && VITE_API_BASE_URL=https://api.pan.example.com npm run build
```

生产环境使用 HTTPS，设置 `MEOWPAN_ENV=production`、`MEOWPAN_BASE_URL`、`MEOWPAN_COOKIE_SECURE=true` 和独立的 `MEOWPAN_MASTER_KEY` 或密钥环。同域反代参考 [Nginx 配置](deploy/oci/nginx-standalone-frontend.conf)，部署步骤见 [OCI 指南](deploy/oci/README.md)。

反向代理部署时，将 `MEOWPAN_BASE_URL` 与 `MEOWPAN_ALLOWED_ORIGINS` 设置为用户实际访问的 HTTPS 地址。若代理直连后端并用客户端地址覆盖 `X-Real-IP`，可将 `MEOWPAN_TRUSTED_PROXY` 设为代理的单个 IP（同机反代如 `127.0.0.1`）。这样访问记录与限流可区分客户端。未设置时服务端使用直连地址。

## 升级与可选服务

1. 暂停写入和后台任务，备份数据库、对象数据及配置密钥，保留原程序。新版首次启动会顺序执行数据库迁移。升级自 003 时应用 004 至 023；011 将已有历史版本计入用户配额，升级后先检查接近上限的账户。
2. API 和 worker 运行相同版本，共用数据库、对象和密钥。先检查 `/healthz`，再核对登录、文件下载、历史还原、分享撤销及配额。回退时恢复同一备份点的程序、库、对象和密钥。
3. 在后台分配用户组策略、登录方式与任务节点。按需配置 `MEOWPAN_IMPORT_ROOTS`（允许导入的绝对目录列表）、`MEOWPAN_WOPI_URL`（ONLYOFFICE 服务地址）和支付渠道。正式开放前用目标存储、身份源、邮件及支付渠道验证回调、到账和退款。

从 016 升级时，017 增加定向公告和按版本统计的已读记录，018 增加分享者可见的处理结论和申诉记录。原登录提示和举报回执继续可用。019 更新了存储容量统计索引，升级大库时请为建立索引预留磁盘空间和停机时间。020 增加分享合集成员表和回收站联动，保留旧分享链接。021 增加后台复制计划、文件进度和任务索引。分开部署时先停止旧 worker，升级 API 和 worker 后再开放写入。022 增加账户常用搜索，023 为目录排序、标签和子目录查询建立索引，大库升级需预留索引构建时间和空间。

[接口与配置说明](api/v2-upgrade.md) / [管理端 API](api/admin-console.md) / [OpenAPI 3.1](api/openapi.yaml) / [设计方案](MeowPan-Design-Plan.md)

## 统一工程检查

```bash
npm run check       # 只读检查：Prettier / ESLint / TypeScript / gofmt / go vet / OpenAPI 路由一致性 / Go 测试
npm run check:fix   # 自动格式化与安全修复后执行全量检查
```

### 文件浏览压测

在仓库根目录使用 Node.js 24 和 Go 执行：

```bash
node app/tools/browse-load.mjs --seconds 900
```

脚本在临时目录构建并启动独立 API 和 SQLite，创建 20 个账户、10 万条节点记录。每页 50 项，每个会话收到响应后等待 250 ms。请求中 60% 为带标签的目录列表，30% 为命中的名称搜索，10% 为跨账户关键词的空结果查询。输出分别列出万项目录和 1,500 项目录的 P50、P95、错误率及校验结果。加上 `--ref <提交号>` 可对指定版本运行同一组查询。
