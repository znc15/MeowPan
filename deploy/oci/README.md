# 美西甲骨文服务器（OCI US-West）部署指南

本目录提供适用于 Oracle Cloud Infrastructure **美西圣何塞（`us-sanjose-1`）与凤凰城（`us-phoenix-1`）** 区域的完整部署方案，原生兼容 **Always Free ARM64 Ampere A1（`linux/arm64`）** 与 **AMD64（`linux/amd64`）** 实例。

## 1. 放行 OCI VCN 安全列表端口

在甲骨文控制台进入 `Networking -> Virtual Cloud Networks -> 对应子网 -> Security Lists`，添加入站规则（Ingress Rules）：

| 协议 | 源 CIDR | 目标端口 | 用途 |
|---|---|---|---|
| TCP | `0.0.0.0/0` | `80` | Let's Encrypt HTTP-01 自动签发与跳转 |
| TCP | `0.0.0.0/0` | `443` | HTTPS 流量 |
| UDP | `0.0.0.0/0` | `443` | HTTP/3 QUIC（显著改善跨太平洋上传下载抖动） |

> 注意：OCI 官方 Ubuntu 镜像默认在系统层 `iptables` 拦截 80/443，`install-oci.sh` 已内置自动放行并持久化。

## 2. 方案 A：Docker Compose 一键部署（推荐，含 PostgreSQL 16 + Caddy 自动 HTTPS）

```bash
git clone https://github.com/znc15/MeowPan.git
cd MeowPan
cp deploy/oci/.env.oci.example .env
# 编辑 .env：填写 MEOWPAN_DOMAIN、MEOWPAN_BASE_URL、MEOWPAN_ALLOWED_ORIGINS、POSTGRES_PASSWORD、MEOWPAN_MASTER_KEY
# 随机密钥生成：openssl rand -hex 32
docker compose -f docker-compose.oci.yml up -d --build
```

打开 `https://<你的域名>/login`，**第一个注册的账号将自动成为系统管理员**。

## 3. 方案 B：Cloudreve 式单二进制原生部署（零 Docker，适合 1 GB 内存 Micro 实例）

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

## 4. 方案 C：前端独立部署（Cloudflare Pages / Vercel / Nginx CDN）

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
   将 `app/dist/` 上传至 Cloudflare Pages / Vercel / Nginx（参考 [nginx-standalone-frontend.conf](./nginx-standalone-frontend.conf)）。

## 5. 接入甲骨文美西对象存储（OCI Object Storage S3 兼容）

在 OCI 控制台获取 Namespace 并生成 Customer Secret Key 后，可在管理后台「存储与配额 -> 新增存储策略」选择 **S3 兼容存储 / 甲骨文 OCI S3**，或通过环境变量配置：

```env
MEOWPAN_S3_ENDPOINT=https://<namespace>.compat.objectstorage.us-sanjose-1.oraclecloud.com
MEOWPAN_S3_REGION=us-sanjose-1
MEOWPAN_S3_BUCKET=meowpan-objects
MEOWPAN_S3_ACCESS_KEY=<customer-secret-access-key>
MEOWPAN_S3_SECRET_KEY=<customer-secret-key>
MEOWPAN_S3_FORCE_PATH_STYLE=true
```
