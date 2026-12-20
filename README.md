<div align="center">

# MeowPan

自托管网盘，统一管理本地和云端文件。

**[下载最新版](https://github.com/znc15/MeowPan/releases/latest)**　[Windows 同步](https://github.com/znc15/MeowPan/blob/main/desktop/README.md)　[更新日志](CHANGELOG.md)

</div>

- **文件管理**：跨目录搜索、在线预览、批量重命名，误改后可恢复历史版本。
- **传输与同步**：文件夹上传支持断点续传。可通过 WebDAV 访问文件，或在 Windows 上双向同步、按需下载。
- **分享与收集**：用一个链接分享不同目录的文件，设置提取码和有效期。收集文件时，访客只能上传。
- **存储策略**：按用户组或文件夹分配存储，支持本地磁盘、S3 兼容对象存储、WebDAV 和第三方云盘。

## 快速开始

按系统下载**服务端包**。Intel 和 AMD 的 64 位处理器选 `amd64`，Apple 芯片的 Mac 选 `arm64`。

服务端内置网页和 SQLite。解压后，在程序所在目录运行：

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

## 部署与升级

- **数据**：默认写入当前目录下的 `data/`。使用 PostgreSQL 15+ 时，通过 `MEOWPAN_DATABASE_URL` 指定连接地址。
- **上线**：设置 `MEOWPAN_ENV=production` 和 `MEOWPAN_COOKIE_SECURE=true`，将 `MEOWPAN_BASE_URL` 设为站点的 HTTPS 地址，配置并妥善保存独立的 `MEOWPAN_MASTER_KEY`。
- **升级**：新版首次启动会自动迁移数据库。升级前暂停写入和后台任务，一并备份数据库、文件和密钥。

[前端接入](https://github.com/znc15/MeowPan/blob/main/api/v2-upgrade.md)　[管理端 API](https://github.com/znc15/MeowPan/blob/main/api/admin-console.md)　[OpenAPI 3.1](https://github.com/znc15/MeowPan/blob/main/api/openapi.yaml)
