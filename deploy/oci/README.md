# 美西甲骨文服务器（OCI US-West）部署指南

本目录提供适用于 Oracle Cloud Infrastructure **美西圣何塞（`us-sanjose-1`）与凤凰城（`us-phoenix-1`）** 区域的部署模板与运维指导，兼容 **Always Free ARM64 Ampere A1（`linux/arm64`）** 与 **AMD64（`linux/amd64`）** 实例。下文命令均使用示例域名 `pan.example.com`，执行前请替换为目标环境实际值。

## 1. 放行 OCI VCN 安全列表端口

在甲骨文控制台进入 `Networking -> Virtual Cloud Networks -> 对应子网 -> Security Lists`，添加入站规则（Ingress Rules）：

| 协议 | 源 CIDR     | 目标端口 | 用途                                    |
| ---- | ----------- | -------- | --------------------------------------- |
| TCP  | `0.0.0.0/0` | `80`     | Let's Encrypt HTTP-01 自动签发与跳转    |
| TCP  | `0.0.0.0/0` | `443`    | HTTPS 流量                              |
| UDP  | `0.0.0.0/0` | `443`    | HTTP/3 QUIC（改善跨太平洋上传下载抖动） |

> 注意：OCI 官方 Ubuntu 镜像默认在系统层 `iptables` 拦截 80/443，`install-oci.sh` 已内置放行并持久化。

## 2. 方案 A：Docker Compose 一键部署（推荐，含 PostgreSQL 16 与 Caddy 自动 HTTPS）

```bash
git clone https://github.com/znc15/MeowPan.git
cd MeowPan
cp deploy/oci/.env.oci.example .env
chmod 600 .env
# 编辑 .env：填写 MEOWPAN_DOMAIN、MEOWPAN_BASE_URL、MEOWPAN_ALLOWED_ORIGINS、POSTGRES_PASSWORD、MEOWPAN_MASTER_KEY
# 建议 POSTGRES_PASSWORD 避免未转义的 URL 保留字符（@ / # ? %）
# 随机主密钥生成：openssl rand -hex 32
docker compose -f docker-compose.oci.yml up -d --build
```

打开 `https://<你的域名>/login`，**第一个注册的账号将自动成为系统管理员**。新实例请在受控网络完成首个管理员注册后再公开开放。

### 初装功能开关与可选服务语义

模板（`deploy/oci/.env.oci.example`、`docker-compose.oci.yml` 与 `deploy/oci/install-oci.sh`）保持一致的初装默认值：

| 环境变量                       | 模板默认值 | 说明                                                                                                                       |
| ------------------------------ | ---------- | -------------------------------------------------------------------------------------------------------------------------- |
| `MEOWPAN_FEATURE_DOWNLOAD`     | `true`     | 控制文件下载、直链、分享下载、版本下载、ZIP 打包、WebDAV 读取、同步与 WOPI。初装必须保持 `true`，避免安装后全站禁下载。    |
| `MEOWPAN_FEATURE_REGISTRATION` | `true`     | 允许新用户注册；首个管理员注册完成后可在后台关闭。                                                                         |
| `MEOWPAN_FEATURE_DRIVE`        | `true`     | 保留外部云盘兼容能力开关（工作区存储策略统一在后台管理）。                                                                 |
| `MEOWPAN_FEATURE_OFFLINE`      | `false`    | 离线下载开关（显式按需开启）。设为 `true` 后启用内置 HTTP(S) 离线下载，并可在后台配置可选的 Aria2 / qBittorrent 任务节点。 |
| `MEOWPAN_FEATURE_BILLING`      | `false`    | 会员与计费开关（显式按需开启）。设为 `true` 后可启用积分/线下订单，并按需配置微信支付、支付宝、Stripe 或自定义支付渠道。   |

- 上述 `MEOWPAN_FEATURE_*` 为进程初始默认值；管理员在后台「系统设置」保存后，数据库 `system_settings` 中的值优先于环境变量默认值。
- Compose 通过 `env_file: .env` 保留全部可选扩展配置：OCI Object Storage S3、OAuth/OIDC 与外部云盘、ONLYOFFICE WOPI（`MEOWPAN_WOPI_URL`）、本地挂载导入（`MEOWPAN_IMPORT_ROOTS`）、Windows 同步客户端下载（`MEOWPAN_WINDOWS_SYNC_PATH`）及支付渠道参数。

## 3. 方案 B：单二进制原生部署（零 Docker，适合 1 GB 内存 Micro 实例）

在本地或 CI 交叉编译内嵌前端的 ARM64 / AMD64 单二进制：

```bash
# OCI Ampere A1 (ARM64)
node scripts/build-release.mjs --goos=linux --goarch=arm64

# OCI AMD64
node scripts/build-release.mjs --goos=linux --goarch=amd64
```

将产物 `dist/release/meowpan-linux-arm64`（或 `amd64`）与 `deploy/oci/` 传至服务器后执行：

```bash
sudo bash deploy/oci/install-oci.sh pan.example.com ./meowpan-linux-arm64
```

脚本会创建 `/etc/meowpan/meowpan.env`（若已存在则保留原文件）、配置 `MEOWPAN_TRUSTED_PROXY=127.0.0.1` 与一致的功能开关，并在写入 `/etc/caddy/Caddyfile` 前备份旧配置并用 `caddy validate` 校验语法。

## 4. 方案 C：前端独立部署（Cloudflare Pages / Vercel / Nginx）

1. 后端在 OCI 以纯接口模式运行：
   ```env
   MEOWPAN_WEB_MODE=api-only
   MEOWPAN_ALLOWED_ORIGINS=https://pan.example.com
   MEOWPAN_COOKIE_SECURE=true
   MEOWPAN_COOKIE_SAMESITE=none
   ```
2. 前端构建独立静态包：
   ```bash
   cd app
   VITE_API_BASE_URL=https://api.pan.example.com npm run build
   ```
   将 `app/dist/` 部署至 Cloudflare Pages / Vercel / Nginx（同域反代配置参考 [nginx-standalone-frontend.conf](./nginx-standalone-frontend.conf)）。

## 5. 反向代理与断点续传

仅信任直接连接 MeowPan 的代理。`MEOWPAN_TRUSTED_PROXY` 接受一个 IPv4 或 IPv6 地址。代理要用实际客户端 IP 覆盖 `X-Real-IP`，避免把所有请求计入同一个限流桶。

- Compose 为 Caddy 固定分配 `172.30.0.10`。网段与现有网络冲突时，同时设置 `MEOWPAN_DOCKER_SUBNET` 和 `MEOWPAN_CADDY_PROXY_IP`。
- 同机 Caddy 或 Nginx 使用 `127.0.0.1` 访问后端，可信代理填 `127.0.0.1`。如有 CDN，先在入口代理限定可信来源，再转发其提供的客户端地址。

文件流保留原始字节和强 ETag。用测试账户在浏览器中下载一个文本文件，暂停并继续；在网络面板检查续传响应为 206，`Content-Range` 从已写入位置开始，`ETag` 与首次一致。更换文件内容后再提交旧 `If-Match`，应收到 412。

## 6. 接入甲骨文美西对象存储（OCI Object Storage S3 兼容）

在 OCI 控制台获取 Namespace 并生成 Customer Secret Key 后，可在管理后台「存储与配额 -> 新增存储策略」选择 **S3 兼容存储 / 甲骨文 OCI S3**，或通过环境变量配置：

```env
MEOWPAN_S3_ENDPOINT=https://<namespace>.compat.objectstorage.us-sanjose-1.oraclecloud.com
MEOWPAN_S3_REGION=us-sanjose-1
MEOWPAN_S3_BUCKET=meowpan-objects
MEOWPAN_S3_ACCESS_KEY=<customer-secret-access-key>
MEOWPAN_S3_SECRET_KEY=<customer-secret-key>
MEOWPAN_S3_FORCE_PATH_STYLE=true
```

## 7. 备份、恢复与升级

先确认没有进行中的上传、存储迁移和异步任务。暂停写入，同时备份数据库、本地文件、配置、密钥和对应的程序版本。将备份保存在仅管理员可读的独立目录。外部存储另行保留同一时间点的对象版本。

| 部署                  | 备份范围                                                                                                                | 隔离恢复                                                                                                             |
| --------------------- | ----------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------- |
| systemd 与 SQLite     | 停服后复制整个 `/var/lib/meowpan`（包括可能存在的 WAL、分片和对象）、`/etc/meowpan`、服务单元、程序和代理配置           | 将数据副本解压到独立目录，执行 `PRAGMA quick_check` 与 `PRAGMA foreign_key_check`。预期第一项为 ok，第二项无返回行   |
| Compose 与 PostgreSQL | 保持数据库在线，暂停应用和 worker，使用 `pg_dump -Fc` 导出数据库，同时备份 `meowpan_data`、环境配置、镜像版本和代理配置 | 在隔离的 PostgreSQL 16 空库用 `pg_restore --exit-on-error --no-owner --no-privileges` 导入；使用同版本镜像和新数据卷 |

### 验收与回退

1. 仅操作备份的副本。指定隔离数据库和数据目录，重定位本地存储策略中的绝对路径。用原有主密钥和同版本程序，在仅开放回环地址且禁止访问生产存储和出站服务的环境以 `--role=api` 启动。
2. 对比用户、配额、文件、版本、分享、订单和任务记录。登录测试账户抽查原件下载、历史版本读取、直链解密和分页。先在副本完成迁移演练。
3. 维护窗口内重新备份正式数据，替换应用。启动后核对 `/healthz`、首页、静态资源与接口版本。恢复写入前确认 worker 和 API 版本一致。
4. 出现异常时优先切回兼容当前数据结构的旧程序。恢复数据库前暂停写入，保留当前数据和配置，核对备份后的新增内容，再切换到已验证的恢复副本。
