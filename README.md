# MeowPan

Material Design 3 私有云存储与多云盘统一工作台。支持 **Cloudreve 式单二进制内嵌前端** 与 **前后端独立部署** 双模式，支持 PostgreSQL 15+ 与纯 Go 内嵌 SQLite 双存储引擎，默认由**第一个注册的账号自动成为系统管理员**。

## 核心能力

- **安全与权限**：Argon2id 密码哈希（64 MiB / 3 迭代 / 1 线程）、登录会话轮换、Origin + CSRF 防护、原子配额预留与入账、首个注册用户（密码或 OAuth）自动初始化为系统管理员、[管理端 API](api/admin-console.md) 仅限管理员访问。
- **文件流转**：NFC 规范化唯一命名、可配置的断点续传分片（默认 8 MiB）、`If-Match` 乐观锁、Range 206 下载、沙箱隔离预览、一次性提取码外链分享与子树防逃逸、回收站子树隔离还原与异步物理清理。
- **12 类 Cloudreve 兼容存储策略**：本地存储、`S3` / 甲骨文 OCI Object Storage S3、阿里云 OSS、腾讯云 COS、华为云 OBS、Cloudflare R2、Backblaze B2、七牛云 Kodo、又拍云 USS、远程从机节点、WebDAV 存储、OneDrive 策略，支持管理端在线增删改与真实延迟探测。
- **6 类外部云盘连接工作区**：Google Drive（`drive.file` 最小权限、Picker、`/upload/drive/v3/files` 308 续传、先本地阻断后远端撤销）、Microsoft OneDrive、Dropbox、Box、Yandex Disk、WebDAV 个人网盘（坚果云 / Nextcloud / Alist / 群晖 NAS），AES-256-GCM 信封加密凭据与独立容量展示。
- **全套 MD3 + Radix UI Colors 动效与规范**：对角扫掠主题切换、全局 Material 水波纹、视图与卡片错峰入场、覆盖层入场、详情栏平滑折叠与方向滑入、Radix 语义状态色，全面遵守 `prefers-reduced-motion`。
- **美西甲骨文（OCI US-West）开箱部署**：原生支持 ARM64 Ampere A1 与 AMD64，提供多架构 `Dockerfile`、`docker-compose.oci.yml`（PostgreSQL 16 + Caddy 自动 HTTPS/HTTP3）与零 Docker `systemd` 一键安装脚本。

## 快速开始

### 1. 本地开发（双服务）

```bash
npm --prefix app install
npm run dev:server   # Go API + Worker -> http://127.0.0.1:8080
npm run dev:web      # Vite 前端 -> http://localhost:5183（自动代理 /api, /oauth, /metrics）
```

### 2. Cloudreve 式单二进制打包（内嵌前端与 OpenAPI）

```bash
npm run build:all        # 当前平台单二进制
npm run build:oci:arm64  # 甲骨文美西 ARM64 Ampere A1 单二进制
npm run build:oci:amd64  # 甲骨文美西 AMD64 单二进制
```

直接运行产物即可同时承载 Web 界面与 `/api/v1`：

```bash
./dist/release/meowpan-linux-arm64 --role=all --web-mode=embedded
```

### 3. 前端独立部署（Cloudflare Pages / Vercel / Nginx）

```bash
# 后端纯 API 模式
MEOWPAN_WEB_MODE=api-only MEOWPAN_ALLOWED_ORIGINS=https://pan.example.com MEOWPAN_COOKIE_SECURE=true MEOWPAN_COOKIE_SAMESITE=none ./meowpan

# 前端独立构建
cd app && VITE_API_BASE_URL=https://api.pan.example.com npm run build
```

详见 [美西甲骨文部署指南](deploy/oci/README.md) 与 [设计方案与开发计划](MeowPan-Design-Plan.md)。

## 统一工程检查

```bash
npm run check       # 只读检查：Prettier / ESLint / TypeScript / gofmt / go vet / OpenAPI 98/98 路由一致性 / Go 测试
npm run check:fix   # 自动格式化与安全修复后执行全量检查
```
