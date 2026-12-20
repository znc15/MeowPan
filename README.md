<div align="center">

# MeowPan

**个人与团队的自托管网盘**

统一管理本地文件和云端存储，支持网页、WebDAV 与 Windows 同步。

**[下载](https://github.com/znc15/MeowPan/releases/latest)**　[快速开始](#快速开始)　[同步客户端](https://github.com/znc15/MeowPan/blob/main/desktop/README.md)　[更新日志](CHANGELOG.md)

</div>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/readme/workspace-dark.webp">
  <img src="assets/readme/workspace-light.webp" width="100%" alt="MeowPan 文件工作区：按文件夹整理展览资料，在网格中预览八幅版画">
</picture>

**一场画展，两个链接**

- **发画册**：勾选多幅版画，点「更多 → 分享」，用「添加文件」把其他目录的展签也放进合集。日后在「我的分享 → 管理内容」增减作品，链接不变。
- **收稿件**：选中「读者来稿」文件夹，点「分享 → 收集文件」。访客只能上传，看不到他人的稿件。你可以在「我的分享 → 查看投稿」下载检查，再决定是否接收。

## 快速开始

从 [Releases](https://github.com/znc15/MeowPan/releases/latest) 下载对应系统和处理器的**服务端包**，例如 `meowpan-v2.0.0-linux-amd64.tar.gz`。程序内置网页、API 和后台任务，默认使用 SQLite。

| 系统 | 如何选择架构 |
| --- | --- |
| macOS | Apple 芯片选 `arm64`，Intel 选 `amd64` |
| Windows | Intel / AMD 选 `amd64`，ARM 设备选 `arm64` |
| Linux | 服务器和 NAS 常用 `amd64`、`arm64` 或 `armv7` |
| FreeBSD | `amd64` 或 `arm64` |

解压后，在程序所在目录运行：

**macOS / Linux / FreeBSD**

```bash
url=http://127.0.0.1:8080
MEOWPAN_BASE_URL=$url ./meowpan
```

**Windows PowerShell**

```powershell
$url = 'http://127.0.0.1:8080'
$env:MEOWPAN_BASE_URL = $url
.\meowpan.exe
```

打开 [http://127.0.0.1:8080](http://127.0.0.1:8080/) 注册。**首个账号自动成为管理员**，请在开放访问前完成初始化。

**已有网盘？** Windows x64 用户可下载 `meowpan-sync-` 开头的客户端包，选择完整同步或 NTFS 按需下载。[查看同步指南](https://github.com/znc15/MeowPan/blob/main/desktop/README.md)

## 主要功能

- **搜索与整理**：跨目录搜索并保存筛选条件。批量改名或移动后，可从操作记录整批撤销。
- **上传与续传**：上传整个文件夹并保留目录结构。支持分片上传、断点续传，可在队列查看进度、速度和剩余时间。
- **离线下载**：将 HTTP 链接、磁力链接或种子交给下载节点，完成后转存到网盘。
- **预览与编辑**：连续浏览图片、PDF 和音视频，编辑文本、预览压缩包。接入 ONLYOFFICE 后可在线编辑文档。
- **权限与分享**：按用户或用户组授权，为链接设置提取码、截止时间和下载权限，随时撤销分享。
- **空间分析**：查找重复文件和历史版本，按需还原或清理，分别查看回收站和上传预留占用。
- **站点管理**：管理用户组、配额、会员和订单，查看存储健康状态、任务队列与审计记录。

## 部署与开发

可先用本地磁盘，再按用户组或文件夹分配不同的存储策略。一个用户组可使用多种存储，新文件可按权重自动选盘。

<details>
<summary><strong>支持的 16 种存储驱动</strong></summary>

- **本地与远程**：本地磁盘、远程 MeowPan 节点。
- **对象存储**：S3 兼容存储、阿里云 OSS、腾讯云 COS、华为云 OBS、Cloudflare R2、Backblaze B2、七牛云 Kodo、又拍云 USS。
- **云盘与协议**：WebDAV、OneDrive / SharePoint、Google Drive、Dropbox、Box、Yandex Disk。

可按策略设置分片大小、并发数和续传有效期。支持直传的存储也可改由服务器中转。

</details>

<details>
<summary><strong>生产部署与升级</strong></summary>

- **站点地址**：默认监听 `127.0.0.1:8080`。在反向代理上启用 HTTPS，将 `MEOWPAN_BASE_URL` 和 `MEOWPAN_ALLOWED_ORIGINS` 设为实际访问地址。
- **生产配置**：设置 `MEOWPAN_ENV=production` 和 `MEOWPAN_COOKIE_SECURE=true`。首次上线前配置独立的 `MEOWPAN_MASTER_KEY`，妥善保管并在升级时沿用。
- **数据目录**：默认数据库为 `data/meowpan.db`。可通过 `MEOWPAN_DATA_DIR` 更改数据目录，或用 `MEOWPAN_DATABASE_URL` 接入 PostgreSQL 15+。
- **独立网页**：需要分开部署前后端时，下载 `-web.tar.gz` 结尾的静态资源包，在同一域名下将 API 请求反向代理到服务端。
- **升级**：先阅读[更新日志](CHANGELOG.md)，暂停写入和后台任务，一并备份数据库、文件和密钥。新版启动时自动迁移数据库。分开运行的 API 和 worker 应使用同一版本。

</details>

<details>
<summary><strong>从源码运行与构建</strong></summary>

使用 Node.js 22 和 Go 1.27.4，在仓库根目录安装前端依赖，然后分别在两个终端启动服务。

```bash
npm --prefix app ci
npm run dev:server  # 终端一
npm run dev:web     # 终端二
```

打开 [本地开发站点](http://localhost:5183/)。运行 `npm run check` 检查代码与接口契约，运行 `npm run build:all` 在 `dist/release/` 生成内嵌网页的服务端程序。

</details>

[前端接入](https://github.com/znc15/MeowPan/blob/main/api/v2-upgrade.md)　[管理端 API](https://github.com/znc15/MeowPan/blob/main/api/admin-console.md)　[OpenAPI 3.1](https://github.com/znc15/MeowPan/blob/main/api/openapi.yaml)

<sub>界面示例中的版画选自葛饰北斋《富岳三十六景》，图像来自 <a href="https://www.metmuseum.org/hubs/open-access">The Met Open Access</a>（CC0）。</sub>
