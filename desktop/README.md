# MeowPan Windows 同步

双击解压后的 `MeowPan.Sync.exe`，填写站点地址，选择一个本地文件夹，粘贴在个人中心创建的**读写 API 令牌**，点「开始同步」。下次打开会自动连接。每个 Windows 用户绑定一组目录，令牌由当前 Windows 账号的 DPAPI 加密保存在 `%LOCALAPPDATA%\MeowPan\Sync`。

- 远端站点使用 HTTPS，例如 `https://pan.example.com`。本机开发或 SSH 本地端口转发可填 `http://127.0.0.1:8080`，端口按实际监听值填写。客户端自行追加 `/api/v1`。
- 云端目录 ID 填 `root` 同步个人网盘，或填要同步的文件夹 ID。首次绑定会合并两边已有内容；只想从云端取回时选择空文件夹。
- 勾选「按需下载」后，资源管理器会显示文件名和实际大小，打开文件才取回内容。请在本机 NTFS 目录使用，并保持客户端运行。完整下载模式适合离线工作。
- 需要更新授权时，暂停同步，粘贴同一账号的新令牌并重新开始。解除绑定前，按需模式会下载未取回的文件。解除后保留本地文件，在个人中心可单独撤销设备令牌。

## 离线编辑与恢复

运行时每 10 秒检查一次。网络中断后从 2 秒开始退避，最长 60 秒。重连后先取回云端变化，再合并本地操作。文件写入按完整文件重试；未完成的下载只保存在临时文件里。

- 两边改了同一个文件：云端版本保留原名，本地内容另存为带时间的「冲突副本」，随本轮同步上传。
- 云端已删除、本地还有新编辑：保留本地冲突副本。若本地删除后云端文件或子目录有新内容，客户端会取回云端变更。
- 删除会同步到另一端。可在网页回收站还原文件或整棵目录，再等下一轮同步。使用命令行时，先用 `trash` 找到项目 ID，再用 `restore` 还原。回收站操作面向当前账号，保留期由服务端设置。
- 本地根目录断开、被替换或云端绑定目录被移入回收站时，同步暂停。接回原磁盘、还原原目录后重新连接。

## 命令行

先退出图形客户端。在 PowerShell 进入程序所在目录，首次使用时执行 `init`，按提示输入令牌。完整下载模式省略 `--on-demand`。

```powershell
.\MeowPan.Sync.exe init https://pan.example.com D:\MeowPan --remote root --on-demand
.\MeowPan.Sync.exe run
```

按 Ctrl+C 退出持续同步。也可单独执行：

```powershell
.\MeowPan.Sync.exe status
.\MeowPan.Sync.exe sync
.\MeowPan.Sync.exe fetch "项目\会议记录.docx"
.\MeowPan.Sync.exe trash
.\MeowPan.Sync.exe restore <项目ID>
.\MeowPan.Sync.exe auth
.\MeowPan.Sync.exe unlink
```

## 构建与验证

Windows x64、.NET 8 SDK。在仓库根目录执行：

```powershell
.\desktop\build.ps1
.\desktop\build.ps1 -Version 2.0.0
.\desktop\test.ps1
```

构建输出为 `desktop\publish\MeowPan.Sync.exe`，包含 Windows Desktop 运行时。省略 `-Version` 时沿用默认构建版本；传入 `-Version`（支持 `2.0.0` 或 `2.0.1-rc.1` 等语义化版本）会将其写入可执行文件的 Windows 文件版本与产品版本，并在发布后校验元数据及执行 `--help` 冒烟检查。首次发布由 .NET SDK 还原 win-x64 运行包。开发时可用 `dotnet run --project desktop/MeowPan.Sync` 直接打开客户端。

测试另需 Go 和可用的 Windows Cloud Files 服务。脚本在临时目录启动 SQLite、文件存储和 HTTP 服务，使用隔离的测试账号、完整下载目录和按需目录；通过真实文件读取触发 Windows 取回回调，并验证断连、冲突和恢复。

## 服务端接入

文件服务的 `RegisterRoutes` 调用 `s.registerSync(mux)`。数据库启动时应用 `007_sync.sql`，为已有节点建立索引。[OpenAPI 契约](../api/openapi.yaml) 中的同步接口统一使用 `/api/v1` 前缀。

- `GET /sync/changes` 返回当前账号的节点变更和签名游标。每个节点仅保留最新变化；游标过期时重新读取元数据，并保留上次本地同步基线。
- `POST /sync/files` 创建文件，`PUT /sync/files/{id}` 按版本更新内容。两者复用文件服务的写入、锁、配额和历史版本逻辑。
- `GET /sync/files/{id}?content_id=…` 按当前内容标识取回文件。内容已变化时返回 412，下一轮同步更新占位信息。
- `DELETE /sync/files/{id}?cursor=…` 同时检查版本和子树变更。建目录、移动、查看回收站与恢复沿用原有接口。

## 使用限制

- 按需模式需要 Windows 10 1709 或更高版本的 Cloud Files 服务和本机 NTFS。退出或暂停后，未取回文件需要重新连接才能打开。
- 两个云端名称仅大小写不同、文件名含 Windows 禁用字符、同步目录中存在目录链接时，客户端会提示具体路径。请按提示重命名或移出链接后继续。
- 本地变更检测使用文件 ID、大小和最后写入时间。会原地改写内容并保留原大小及时间的工具，保存后需更新文件的最后写入时间。
