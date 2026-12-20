# MeowPan V2 前端对接

登录后先读 `GET /bootstrap`。用 `features.offline_enabled`、`billing_enabled`、`download_enabled` 控制入口，`oauth_providers` 只展示 `enabled=true` 的登录方式。工作区使用 `policies`，移除用户侧“云盘连接”管理入口。旧 `/drive/*`、旧云盘 OAuth 授权仅作管理员兼容。

下文除注明的根路径外均加 `/api/v1`。JSON 成功为 `{data,request_id}`，失败为 `{error:{code,message,field_errors?,retryable},request_id}`。创建一般返回 201，删除返回 204。字节是十进制字符串，金额是人民币分整数，时间为 RFC 3339 UTC，未设置到期时间用 null。完整字段见 [OpenAPI](openapi.yaml)。

会话写请求带 `X-CSRF-Token`，从登录或 bootstrap 获取；个人 API 凭据用 `Authorization: Bearer mp_…`，无需 Cookie。`/admin/*` 只允许 admin。创建时返回的一次性凭据仅在当前弹窗展示，关闭后清空，避开路由、持久化状态、埋点与日志。

## 管理员：添加存储

1. **选择驱动**。`GET /storage/drivers` 返回数组：`driver,name,category,description,setup_guide,oauth_supported,capabilities,fields,oci_hint?`。
   - `local_node`：local、remote。
   - `object_storage`：s3、oss、cos、obs、r2、b2、qiniu、upyun。
   - `cloud_drive`：webdav、onedrive（含 SharePoint）、google_drive、dropbox、box、yandex_disk。除 WebDAV 外均支持 OAuth。
2. **填写连接**。字段定义 `key,label,type,required?,secret?,placeholder?,description?,default?,options?`。`name,label,driver,endpoint,region,bucket,prefix,secret_ref` 在顶层，其余驱动参数写入 `options`。能力键 `multipart,range,copy,presign,stream_read,delete,probe`。密钥只写，编辑留空沿用；`options` 内显式 null 删除该键。
3. **授权并测试**。`POST /admin/policies/oauth/start` 传 `{driver,client_id,client_secret,tenant_id?,policy_id?}`，返回 `{authorize_url,callback_url,state}`。在服务商登记根路径 `/oauth/admin/storage/{driver}/callback`。原管理员会话打开授权地址，后端校验 state 和 PKCE，回到 `/admin/storages?oauth_status=ok&driver=…`。有 `policy_id` 时已写回，刷新列表；新建时读取 `oauth_ticket` 后立即清理查询串。票据绑定会话及驱动，10 分钟有效，可重复测试，保存成功消耗一次。失败为 `oauth_status=error`。
   `POST /admin/policies/test` 使用创建草稿，配置错误返回 400；连通性读 `healthy,latency_ms,message,checked_at`。测试会访问实际存储，不创建策略。
4. **分配并保存**。`POST /admin/policies` 或 `PATCH /admin/policies/{id}`，创建必填 `name,label,driver`。可附 `options,oauth_ticket,group_ids:string[],is_default,enabled,max_file_size_bytes,quota_total_bytes,allowed_mime_types,capabilities`。仅覆盖所选组的默认策略。回读 `GET /admin/policies` 和 `GET /admin/groups`。

## 管理员：系统设置

- `GET /admin/settings/oauth-login`、`PATCH /admin/settings/oauth-login/{provider_key}`：Google、GitHub、Entra、QQ、Logto 和通用 OIDC。Logto 与 OIDC 支持多个命名实例，如 `oidc-staff`、`logto-team`。提交 `enabled,display_name,client_id,client_secret?,tenant_id?,issuer?,mapping?`，空密钥保留。按返回的 `redirect_uri` 配置回调，保存后刷新 bootstrap。`POST /oauth/{provider}/start` 可选 `purpose=login|bind|add`；绑定和添加账号需会话与 CSRF。QQ 需先在个人中心绑定。
- `GET /auth/accounts` 列出本机账号，`POST /auth/accounts/login` 添加密码账号，`POST /auth/accounts/{id}/switch` 切换，`DELETE /auth/accounts/{id}` 移除。切换后刷新会话、CSRF、工作区及其他标签页。
- `GET/PUT /admin/settings/registration-domains` 管理注册域名与邮件服务。启用过滤后，密码注册先调用 `POST /auth/registration-code` 验证邮箱。域名按完整名称匹配，拒绝优先。
- `GET/PATCH /admin/settings`：`offline_enabled,billing_enabled,download_enabled` 默认开启；`offline_max_size_bytes` 默认 `"5368709120"`。`aria2_enabled,aria2_rpc_url,aria2_rpc_secret` 配置 RPC，URL 不带账号或查询串；只返回 `aria2_secret_configured`，空密钥保留。

## 侧栏计数

登录后调用 `GET /workspace/counts`，返回 `data.shares` 和 `data.trash`。前者与“我的分享”列表一致，包括已撤销的记录，并按当前授权过滤再分享。后者按回收站顶层项目计数。打开对应页面后再取明细，文件列表和身份验证无需等待这两份列表。

## 翻页

- `GET /shares?page=1&filter=private&status=active&q=月报` 查找需要提取码的有效分享。`filter` 支持 `all,private,public`，`status` 支持 `all,active,expired,revoked`。`active_count,total_views,total_downloads,next_expiry` 为所有可见分享的统计。
- `GET /trash?page=1&q=月报` 按回收站顶层项目名称搜索。`total_bytes` 是全部回收站文件与历史版本的字节总数，`retention_days` 是当前保留天数。
- 这两个接口省略查询参数时仍返回原数组。使用分页或筛选参数后，`data.items` 仅含本页，`total` 为筛选后数量，`all_total` 为筛选前数量。`page` 从 1 开始，越界回退到末页；`limit` 默认 10，上限 100。`total_pages` 在空结果时为 0。`q` 按名称匹配，`%` 和 `_` 按字面处理。
- `GET /jobs?page=2&limit=10&filter=completed` 按状态翻页。`items` 为本页任务，`total` 为筛选后的总数，`counts` 包含 `all,active,completed,failed` 四组计数。
- `GET /files/{id}` 的文件动态、`/auth/me/stats` 的账号活动、`/billing/wallet` 的积分明细、`/policy-batches` 的批次、`/admin/billing/reconciliation` 的差异订单均可传 `page`，每页 10 条。页码从 1 开始，结果中的 `page,pages,total` 分别为实际页码、总页数和记录数。省略时按原接口返回近期记录。

## 离线下载

调用 `GET /jobs/offline-nodes` 选择组内节点。`POST /jobs/offline` 传 `url` 或 `torrent_base64` 二选一，可带 `mode,node_id,parent_id,policy_id,filename`，返回 201 Job。目标目录默认 `root`。`GET /jobs/stream` 先发 `snapshot`，随后按 `job` 事件的 id 更新；断开后从 `GET /jobs` 刷新。

- HTTP(S) 下载写入目标目录。磁力链接及种子使用 Aria2 或 qBittorrent；在 `/admin/offline-nodes` 配置节点、组范围和限速。
- 磁力和种子任务用 `mode=drive` 指定转存网盘，`mode=node` 指定仅保存在下载节点。省略 `node_id` 时自动选择同一模式下有权限的节点，优先在线节点，同等状态优先正在执行任务较少的节点。两项都省略时优先转存网盘，只有直存节点时沿用直存。
- 指定 `node_id` 时优先使用该节点。提交至下载器前探测失败，可换用同一模式的其他节点；节点停用、授权或保存方式变更会提示重新选择。`result.executor_name` 是实际执行节点，切换时还会返回 `reassigned=true` 和 `preferred_name`。
- `result.downloaded_bytes` 与 `result.total_bytes` 为十进制字符串。下载器尚未返回总大小或 HTTP 流未提供长度时省略总量。`progress` 包含解析、下载、校验与转存阶段。
- 转存模式下，下载进程的 `remote_dir` 与 worker 的 `mount_path` 需要映射到同一实际目录，worker 按文件逐个转存。`result.mode=drive` 表示网盘转存，`node` 表示文件保留在节点上。旧 Aria2 RPC 配置可继续直存。
- `POST /jobs/{id}/pause` 暂停，`POST /jobs/{id}/retry` 继续或重试，`POST /jobs/{id}/cancel` 取消。恢复 HTTP 任务会重新拉取，BT 任务沿用远端记录。

## 会员、订单和兑换

`GET /billing/catalog` 返回 `{plans,packs,membership}`。套餐与扩容包共用 `id,name,quota_bytes,enabled`；Plan 增加 `group_id,monthly_price_cents,yearly_price_cents,benefits`；Pack 增加 `price_cents,duration_days`。预置套餐分别为 50 GB、500 GB、2 TB，按十进制 GB、TB 计量。三种预置扩容包价格为 0，显示“待定价”，管理员设置正价后可下单。会员字段 `plan_id,group_id,status,starts_at,expires_at,auto_renew,extra_quota_bytes,quota_limit_bytes,quota_used_bytes,quota_reserved_bytes`，总额度已含扩容。

- `POST /billing/orders` 支持 `Idempotency-Key`。例：`{"type":"plan","product_id":"plan-pro","cycle":"monthly"}`。套餐周期 `monthly|yearly`；扩容包 `pack` 或积分充值 `points` 用 `once`。积分充值的 `product_id` 为积分数字符串，100 积分抵 1 元。
- `GET /billing/wallet` 取得渠道与积分余额。`POST /billing/orders/{id}/pay` 传 `payment_method`，按可用渠道选择 `points|manual|wechat|alipay|stripe|custom`。从 `GET /billing/orders/{id}` 读取 `amount_cents,status,checkout_until,refunded_cents,refund_request`。外部跳转返回后查询到账状态，`paid` 后刷新权益；`POST /billing/orders/{id}/cancel` 取消允许撤回的待付订单。
- 支付渠道通知入口是 `POST /api/v1/billing/notify/{channel}`。密钥配置、签名和通知字段见 [OpenAPI](openapi.yaml) 中的 `/billing/notify/{channel}`。Stripe 使用正式环境事件。接入时核对原订单金额、重复通知和退款撤权。
- `GET /public/shares/{token}/checkout` 获取分享现价和订单状态，访客浏览器需保留购买凭据 Cookie。`POST` 传 `price_cents,payment_method`。价格变化返回 409，刷新后由用户确认；已支付或渠道收款中的订单按锁定金额处理。分享收益按下单时的 `MEOWPAN_SHARE_BPS` 计算，默认 8000 基点，冻结 7 天。
- `/admin/billing/plans` 和 `/admin/billing/packs` 管理商品。`GET /admin/billing/orders` 查询订单，`PATCH /admin/billing/orders/{id}` 提交 `status=paid|refunded|canceled`。一名管理员确认后，线下到账、登记退款和退回积分立即生效。原路退款按支付渠道回执结算；账目核对见 `/admin/billing/reconciliation`。
- `POST /admin/billing/redeem-codes` 生成 `plan|pack|quota|points` 兑换码，分别指定 `target_id`、`quota_bytes` 或 `points`，可设置份数、次数及有效期。仅生成时返回完整码。`POST /billing/redeem` 传 `{code}` 核销，按商品刷新会员、额度或钱包。

## 密码找回与文件夹凭据

`GET /bootstrap` 的 `features.password_reset_enabled` 表示配置了密码找回邮件服务与站点地址。登录页向 `POST /auth/password-reset/request` 提交 `email`。申请成功返回 204。链接有效期 15 分钟，取出片段中的一次性令牌并立即清除片段，向 `POST /auth/password-reset/confirm` 提交 `token` 和 `password`。重置成功返回 204，原有登录会话失效，两步验证继续生效。

个人中心创建 API Token 时，`read`、`write` 范围保持原样。指定 `scope=folder_list` 或 `scope=folder_read` 还要提供本人非根目录的 `folder_id`。通过 `GET /files?parent_id={folder_id}` 从授权目录开始逐级列举。`folder_read` 可另行 GET 或 HEAD 下载和预览子树文件。子目录移出授权范围后即时失去访问权限。用 `DELETE /auth/tokens/{id}` 吊销凭据。

## 下载、空间与直链

- 单文件下载使用 `GET /files/{id}/download`。传 `Range: bytes=1048576-` 与 `If-Match: "3"` 表示续传第 3 版。写入前核对 206、ETag 和 Content-Range，版本不符时 412，禁止拼接。WebDAV 读取沿用 PROPFIND 的实体标签。`GET /browse?preview_only=true` 在现有筛选基础上仅对可连续查看的类型定位和翻页。
- `GET /auth/me/space-report?view=duplicates&page=1&limit=10` 返回当前账号的逻辑容量组成与匹配的重复文件。`view=large` 按大小列出文件，`view=versions` 按历史占用排列。重复项依据现有摘要和字节数分组，不读取对象。`duplicate_key` 指向保留项，删除副本时将其作为 `DELETE /files/{id}?keep_id=...` 的查询参数，同时传 `If-Match` 版本号。已保留副本被更换或目标版本变化时返回 412。
- `GET /direct-links` 支持名称 `q`、`kind=file|folder`、`status=active|exhausted|expired|revoked` 和页码。地址为空时保留管理入口。逐条撤销使用 `DELETE /direct-links/{id}`。

## 个人中心与文件

- `PATCH /auth/me` 支持 `avatar_text`（1–4 个字符）、`avatar_bg`、`name`、`bio`。`POST /auth/change-password` 传 `{current_password,new_password}`，成功后返回用户资料并撤销其他会话；保留原 `PATCH /auth/me` 改密入口。

- `GET /auth/me/stats`：`file_types` 内 image/doc/video/audio/archive/code/other 各含 `count,size_bytes`（在用文件）；`policies[]` 为 `policy_id,size_bytes`（含回收站）。另有 `share_count,trash_count,api_token_count,webdav_account_count,recent_events[]`。默认最近 20 条事件为 `id,action,level,occurred_at,target_type,target_id,error_code`。
- `GET/POST /auth/tokens`、`DELETE /auth/tokens/{id}`。传 `{name,scope:"read"|"write",expires_at?}`；read 仅 GET/HEAD。元数据 `id,name,scope,token_prefix,expires_at,last_used_at,revoked_at,created_at`，仅创建时返回 `token`。`DELETE /auth/sessions` 下线其他设备。
- `POST /auth/2fa/setup` 返回 `secret,otpauth_uri`，用于配对。`POST /auth/2fa/verify` 传 `{code:"012345"}`，`POST /auth/2fa/disable` 传 `{password}` 或 `{code}`，返回 `two_fa_enabled`。`POST /auth/login` 返回 401 `MFA_REQUIRED` 时保留登录表单，带六位字符串 `totp_code` 重新提交 `email,password,remember_me?`。动态码为 SHA-1、30 秒，容差前后各一周期。
- `GET/POST /webdav/accounts`、`PATCH/DELETE /webdav/accounts/{id}`。创建 `{name,username?,password?,root_path?,read_only?,enabled?}`，缺省自动生成凭据，密码仅创建时返回。自定义密码至少 12 位且含三类字符。列表另有 `id,last_used_at,created_at`；修改名称、根目录、只读及启用状态。客户端连接站点根路径 `/dav/`，Basic 独立凭据；支持 OPTIONS、PROPFIND（Depth 0/1）、GET、HEAD、PUT、MKCOL、DELETE、MOVE、COPY、LOCK、UNLOCK。移动或复制使用同源 Destination，重名返回 412，删除进回收站。
- `POST /files/archive` 传 `{node_ids,filename?}`，直接读取 ZIP 流。`PUT /files/{id}/content` 传 `{content}`，可带 `If-Match` 版本号或 ETag，返回新版 Node；JSON 请求体上限 2 MiB。
- `GET/POST /files/{id}/direct-links`、`DELETE /direct-links/{id}`。可传 `{max_downloads?,expires_at?}`，0 为不限次数。返回 `id,node_id,url,downloads,max_downloads,expires_at,created_at`。公开根路径 `GET /d/{token}/{filename...}` 支持 Range（206），每次成功 GET 计一次，HEAD 不计，失效返回 404。

## 批量整理文件

`POST /files/batch` 接受 1 至 100 个互不重复的项目，`items` 每项传 `id` 和 `etag`（也接受十进制版本号字符串）。`preview: true` 只检查；执行时再次检查版本、锁、目录和名称。返回 `data.applied` 及与输入同序的 `data.items`，只有 `applied` 和该项 `changed` 同时为真才写入新版本和活动记录。

- `operation: "rename"`：每项另传含扩展名的 `display_name`。允许同目录内交换名称。任一项失败，`applied` 为 false，整批保持原样。
- `operation: "move"`：传 `target_parent_id`，根目录用 `root`。同名默认返回逐项 `NAME_CONFLICT`，`auto_rename: true` 自动保留两者。已在目标目录的项目保持不变。
- `operation: "star"`：传布尔值 `starred`。移动和星标仅处理通过检查的项目。根据 `items[].error` 处理失败项，版本冲突时先刷新。

复制按源项目调用 `POST /files/{id}/copies`，可带 `If-Match` 和 `target_parent_id`。省略名称时同名副本如 `报告 (副本).pdf`；显式传 `display_name` 遇重名时，同步请求返回 409，后台任务在写入时报告冲突。每次目录复制包含所选目录下的在用子树。

## 找回刚改名或移动的文件

`GET /file-operations?q=会议&action=rename&limit=10` 按操作时间倒序查找原名或操作时名称含“会议”的改名记录。登录会话只读取本人的未归档记录。可传 RFC3339 的 `from`（含）和 `until`（不含）；翻页时保留筛选条件，带上 `page.next_cursor` 作为 `cursor`。每条记录对应一个项目。`available` 为真时，使用 `node_id` 查询最新位置。目录名称按当前值展示。

- `PATCH /files/{id}` 的改名、移动和单独星标操作，以及 `POST /files/batch` 的实际变更返回 `data.operation_id`。预览、未变更项和失败项不计入批次。
- `can_undo` 为真时，向 `POST /file-operations/{operation_id}/undo` 发起无正文请求，带上 CSRF 令牌。即使筛选只显示一项，也会处理整批 `operation_count` 项。成功返回 `data.count`；在记录保留期间重复提交会返回已撤销数量。版本变化、同名占用、目录循环、缺少原目录或文件锁会阻止整批写入。
- `trash` 记录带 `deleted_at` 时，调用 `POST /trash/{node_id}/restore` 并原样传入 `if_deleted_at`。同一项目后来再次删除时，旧时间会触发 412。重名或原目录缺失时，可在回收站另选位置或保留两者。还原不会重新开放已撤销的分享。

迁移 028 为新操作保存撤销所需的原始状态。升级前的记录仅供查看和定位。

## 在项目目录及子目录中搜索

要找某个项目下在北京时间 2026 年 4 月 2 日修改过的 ZIP 文件，将目录 ID 和日期边界一起传给 `GET /browse`：

```http
GET /api/v1/browse?scope=tree&parent_id=folder-example&extension=zip&updated_from=2026-04-01T16:00:00Z&updated_before=2026-04-02T16:00:00Z
```

- `scope=folder` 只查当前一级，`tree` 查指定目录的所有后代，`all` 查整个个人网盘。指定 `tree` 时，目录自身不出现在结果中。
- `extension` 忽略大小写，支持 `.zip` 和 `tar.gz`。`updated_from` 含起点，`updated_before` 不含终点。按当地自然日查询，取起始日零点和结束日次日零点，再转换为 RFC 3339 时间。可只指定一端。
- 可叠加 `q`、`type`、`size_bucket`、`policy_id`、自建分类 `category_id` 等条件。改变条件后从第一页重新请求。

## 常用搜索

`POST /saved-searches` 保存搜索条件。例如保存项目中的压缩包搜索：

```json
{
  "name": "项目压缩包",
  "filters": { "scope": "tree", "parent_id": "folder-example", "extension": "zip" }
}
```

`filters` 使用 `/browse` 的字符串查询参数。`scope` 必填，`folder` 和 `tree` 还需传 `parent_id`。至少选择一个筛选条件；`starred`、`tag` 和 `category` 最多使用一项。排序、页码、游标和定位参数随当前视图决定。名称长度 1 至 40，每个账户可保存 30 条。同名或已达上限返回 409。

`GET /saved-searches` 返回本人最近修改在前的列表。打开时将 `filters` 作为新的 `/browse` 查询，取最新结果，原时间边界在不同时区保持一致。源目录移入回收站或分类被删除时，`unavailable` 为 true。还原目录后可再次使用。`PATCH /saved-searches/{id}` 传 `{"name":"新名称"}` 重命名；`DELETE /saved-searches/{id}` 只删除保存的条件。

## 分类与个人偏好

- `GET /categories` 返回分类 ID、名称和可见项目数量。`POST /categories`、`PATCH /categories/{id}` 使用 `{name}`；`DELETE /categories/{id}` 只删除分类及其关联。
- `PATCH /categories/{id}/items` 传 `{node_ids,action}`，每次 1 至 100 项，动作取 `add` 或 `remove`。跨目录查看用 `GET /browse?scope=all&category_id=…`，`page.category_ids` 按本页节点 ID 索引。
- `PATCH /auth/me` 在 `preferences` 下按键保存 `default_view,default_sort,default_direction,page_size,show_details,upload_slots,minimize_uploads,download_mode,share_days,share_code,share_preview,share_download`。每页可选 25、50、100 项，同时上传 1 至 3 个文件，单文件下载可选 `auto` 或 `browser`，分享期限为 1、7、30 天或 0（永久）。

## 浏览、写入与历史版本

- `GET /browse` 按目录、搜索条件和排序取页。传 `page` 跳页，`cursor` 续查，或 `locate_id` 定位单项，三者任选其一。筛选条件变更后清空游标。`GET /files/{id}/policy` 读取策略来源，`PUT` 传 `{"policy_id":""}` 恢复继承。未手动指定策略时，写入依次尝试可用的最近目录首选、组内加权分配或组默认。
- 自动选盘按策略及配置版本合并探测，同一服务进程内成功结果可复用 30 秒、失败结果可复用 5 秒。手动连接测试会发起新探测。权限、容量及 MIME 限制仍按当前数据判断。
- 目录首选或加权策略初始化分片失败时，可在创建会话前继续尝试其他符合条件的策略。按响应中的 `policy_id`、`direct_upload`、`chunk_size_bytes` 执行上传。网页从创建或查询结果读取 `parallel_parts`（1 至 6，未提供时为 3）限制单个文件的并发分片数。手动指定的策略和已创建的上传会话保持原目标。
- `POST /uploads` 创建会话，普通失败后用 `GET /uploads/{id}` 找出待补分片。S3 直传先请求 `/uploads/{id}/parts/{part_no}/sign`，上传成功后调用 `confirm`。直传失败可在原会话使用代理。`DELETE /uploads/{id}` 放弃上传并释放预留。
- 创建上传遇到 `409 NAME_CONFLICT` 时，按 `error.params` 里的 `target_id`、`target_version`、`can_replace` 和 `history_limit` 展示选择。用户决定继续后，在新建会话请求中传 `allow_conflict: true`，换用新幂等键。若在合并前才遇到重名，继续使用原上传会话和已确认分片。
- `POST /uploads/{id}/complete` 默认保留重名保护。保留两份时传 `{"conflict":"keep_both"}`，以响应中的 `display_name` 为准。覆盖时传 `{"conflict":"replace","target_id":"node-example","target_version":3}`，仅在原目标和版本仍匹配时写入。处理方式仅适用于此次提交。选择跳过时，已有会话应调用 `DELETE /uploads/{id}` 释放预留。
- 一次选择多个文件时，各文件的 `POST /uploads/{id}/complete` 带同一个 `X-Upload-Batch` 请求头（1 至 64 位英文字母、数字、下划线或连字符），续传时沿用。每次选择生成新值。上传会话、文件计费和邮件、Webhook 投递仍按文件处理。
- `POST /policy-batches` 预演迁移或导入，`POST /policy-batches/{id}/run` 执行。`MEOWPAN_IMPORT_ROOTS` 指定挂载目录，按操作系统路径列表分隔符分隔，以目录末级名称选择。迁移旧对象保留 24 小时后进入回收流程。
- `GET /auth/me/version-usage` 分列历史用量与其中的回收站历史。`GET/PUT /files/{id}/version-policy` 控制单文件历史保留数量，默认 10，可设 0 至 100。版本下载和还原分别使用 `GET /files/{id}/versions/{version_id}/download`、`POST /files/{id}/versions/{version_id}/restore`。
- `POST /files/compress` 和 `POST /files/extract` 生成后台任务。ZIP 处理上限为 2,000 项、512 MiB。启用在线 Office 时将 `MEOWPAN_WOPI_URL` 指向启用 WOPI 的 ONLYOFFICE 服务，并确保该服务能通过 HTTPS 回访本站 `/api/v1/wopi/files/`。

## 收集文件

向一个未锁定的文件夹收件时，调用 `POST /shares`，请求示例：

```json
{
  "node_id": "folder-example",
  "upload_only": true,
  "auto_password": true,
  "expires_in_days": 7
}
```

1. 分享创建和列表响应带 `upload_only: true`。访问 `GET /public/shares/{token}`，按需调用 `POST /public/shares/{token}/unlock`。解锁后只能对根目录执行 `create`。访客看不到目录内容，无法预览、下载、替换、删除或再分享。此类链接不提供 ACL 和定价编辑。
2. 每个文件单独调用 `PUT /public/shares/{token}/content?parent_id={node.id}&name={文件名}&auth_version={auth_version}`，`If-Match` 传 `node.version`，请求体为原始文件。文件名按查询参数编码。使用会话时要带 CSRF 头。每项生成独立的 `Idempotency-Key`，网络中断后重试同一项时原样复用；成功记录保留 24 小时。新文件即使同名同大小也应使用新键。更换授权版本、名称或长度后复用键返回 409。
3. 成功返回 `200` 和 `data.pending=true`。匿名和登录访客的文件均先存入投稿箱，计入所有者配额。单文件上限为 100 MiB 和站点上限中的较小值，仍受用户组、策略和可用空间限制。每链接每 IP 十分钟最多 20 次提交，每链接最多 100 条待处理记录。
4. `GET /share-submissions?page=1&limit=10&share_id={分享ID}&q=月报` 按链接和文件名或目录名筛选。`total` 为匹配数，`all_total` 为全部待处理数。无参数请求继续返回数组。`submitter_name` 显示登录提交人的昵称。单项下载使用 `GET /share-submissions/{id}`。
5. `POST /share-submissions/{id}` 传 `{"approve":true,"conflict":"keep_both"}` 可自动保留同名文件，或传 `{"approve":true,"display_name":"月报-上海.pdf"}` 指定保留原扩展名的新名称。不选重名策略时遇冲突返回 409，投稿保留。成功后，投稿 ID 即新节点 ID。拒绝用 `{"approve":false}`，成功后释放空间。停止分享后仍可处理原投稿。

`share.submitted` 为仅向收件人发送的站内通知。同一链接的未读提醒合并为一条，`share_id` 用于定位投稿箱，`detail` 是目标目录名。

## 分页浏览共享内容

- 打开目录用 `GET /public/shares/{token}?page=1&limit=10`，输入提取码后用 `POST /public/shares/{token}/unlock?page=1&limit=10`。打开子链接时在两个请求中保留 `node_id`。允许列举后直接显示 `data.children_page.items`。合集虚拟根保留完整 `children`，供重名处理和整组转存。
- 翻页或搜索用 `GET /public/shares/{token}/children?parent_id=…&page=2&limit=10&q=报表`。仅匹配当前目录下可见的名称。普通目录和合集都支持。所有者或管理员选择授权目标时用 `GET /shares/{id}/targets?parent_id=…&page=1&q=报表`。编辑授权时 `PUT /shares/{id}/access` 仍需提交完整规则。
- `GET /shares/incoming?page=1&kind=folder&q=设计` 匹配项目名或共享者昵称。`kind` 可取 `file` 或 `folder`，省略时包括两者。传 `defaults=true` 仅看用户组默认项目。

分页对象包含 `items`、`page`、`limit`、`total`、`total_pages`。每页默认 10 项，上限 100 项；筛选或权限变化使页码越界时，按响应中的 `page` 显示。空结果为第 1 页，`total_pages` 为 0。访客请求省略 `page` 和 `limit` 时继续返回原来的子项数组；`targets` 和 `incoming` 还需省略 `q` 和 `kind` 才返回数组。

## 分享合集

不同目录里的文件和文件夹可共用一个只读链接。`POST /shares` 传 `{"node_ids":["id1","id2"],"collection_name":"项目交付"}`，可同时设置提取码、有效期、预览和下载。原单项分享仍传 `node_id`。合集选择 1 至 100 个不同的项目；选中文件夹后，服务端会去掉同批已被它包含的子项。成员列表按选择顺序排列，文件夹展示当前内容。

- `GET /shares` 返回的合集有 `is_collection: true`、`item_count`，`node_id` 为虚拟根（分享 ID），`node_name` 为合集标题。`q` 可以匹配标题或直接成员名。普通分享继续使用原始文件 ID。
- `GET /shares/{id}/collection` 返回本人有效合集的 `items`、`collection_name`、`auth_version`、`allow_preview` 和 `allow_download`。有父目录时，`parents` 提供所有者可见的来源路径。`PUT` 同路径，传上述名称、版本、两个权限开关和完整 `node_ids`。版本过期返回 412，先刷新再保存。成功后链接地址不变，原有解锁凭据失效。
- 访客解锁后可从 `GET /public/shares/{token}` 的 `children` 读取顶层成员。`GET /public/shares/{token}/children?parent_id=…&page=1&limit=10&q=…` 仅搜索合集中当前目录，返回 `data.items,total,page,limit,total_pages`；省略 `page` 和 `limit` 返回原直接子项数组。顶层重名自动编号，访客看不到原目录路径。
- `/preview?node_id=…` 与 `/download?node_id=…` 相对同一访客路径，按实时授权返回单文件。`GET /public/shares/{token}/archive` 流式下载整个合集，成功计一次下载。预览请求从本版起不再计入下载次数，历史累计值保持原样。
- 合集仅支持只读分发。协作授权和定价沿用单项或目录分享。源项目移入回收站时自动脱离合集，最后一个成员离开时链接撤销。还原直接成员不会重新加入合集。

## 转存到我的网盘

登录并完成分享所需的提取码或付费验证后，从访客页取 `auth_version`，从选中节点取 `id` 和 `version`。用接收人自己的目录 ID 指定位置，例如将整个合集保存到根目录：

```http
POST /api/v1/public/shares/{token}/save
Content-Type: application/json
X-CSRF-Token: {csrf_token}

{"node_id":"shr-example","version":2,"auth_version":2,"parent_id":"root"}
```

单个文件、普通文件夹或合集内的项目使用实际节点 ID。目录需可列出，所有项目需可下载。成功返回 201，`data` 是新副本的根节点。按 `data.parent_id` 和 `data.id` 定位新文件；重名时以返回的 `display_name` 为准。转存记录 `share.save`，下载计数保持不变。

服务端根据接收人目录和用户组选择目标存储，按当前文件版本总字节数预留配额。传输结束时再次校验整棵目录的内容与授权，整批提交或回滚。分享授权、内容发生变化时先重新加载；配额不足时使用 `QUOTA_EXCEEDED` 的 `params.required_bytes`（若提供）显示差额。再点一次保存会创建另一份副本。

## 后台复制和分享转存

要在关闭页面后继续传输，为 `POST /files/{id}/copies` 或 `POST /public/shares/{token}/save` 加上 `?background=1`，请求体和授权方式沿用同步接口。收到 202 后保存 `data.job_id`，后续按这个 ID 跟踪，重复提交会新建任务。

- 省略参数时同步完成，返回 201 和新根节点。`?background=auto` 对单次请求中的整个源项目计数，至少 100 个文件或总大小达到 64 MiB 时返回 202，其余返回 201。文件夹本身不计数。WebDAV COPY 沿用同步复制。
- `GET /jobs?transfers=1&page=1&filter=active` 只查未完成的 `file_copy` 和 `share_save`。用 `GET /jobs/stream` 的 `job` 事件更新状态，重连后再按页查询。`payload` 提供 `name`、`parent_id`、`total_files` 和 `total_bytes`。
- `result` 在开始复制后提供 `completed_files`、`total_files`、`copied_bytes` 和 `total_bytes`。字节数为十进制字符串，只累计已写完的文件。状态为 `succeeded` 后，按 `result.parent_id` 和 `result.node_id` 定位副本，名称以 `result.display_name` 为准。
- `POST /jobs/{id}/pause` 保留预留空间和已完成文件，`POST /jobs/{id}/retry` 继续。worker 重启后会接管租约到期的任务，从尚未完成的文件开始复制。`POST /jobs/{id}/cancel` 或任务失败会释放预留空间，后台清理暂存对象；此时重试会重新申请空间并从头复制。
- 整棵目录通过版本和权限检查后才出现在目标位置。源内容或授权变化时，重新打开源项目再提交。分享撤销或到期后，暂停中的转存也会失效。

## 分享、通知与举报

- `POST /shares` 可传 `expires_at` 指定带时区的 RFC 3339 到期时间，或传 `expires_in_days` 指定天数（0 表示永久有效）。两项都省略时默认 7 天。
- `PATCH /shares/{id}/expiry` 修改有效期或续期。例如将永久链接改为 14 天，传 `{"current_expires_at":null,"expires_in_days":14}`。已有到期时间时将列表中的 `expires_at` 原值传入 `current_expires_at`。新期限也可使用 `expires_at`。412 时重新读取再编辑。缩短原链接期限会同步缩短超出期限的再分享，续期时再分享保留自己的到期时间。
- `GET /shares/{id}/code` 仅供已登录的分享所有者按需查看有效链接的提取码。`available=true` 时读取 `extract_code`；旧链接可能返回 `available=false`，此时原提取码仍有效，由所有者决定是否重设。响应禁止缓存，关闭后清除明文。
- `POST /shares/{id}/reset-code` 为有效链接添加或替换提取码。提交 `{}` 自动生成，或传 `password`（4 至 32 个字符）。保存响应中的 `extract_code`，旧码及旧解锁凭据随即失效。
- `GET/PUT /shares/{id}/access` 读取或更新 `auth_version,public_read,price_cents,rules`。`GET /shares/incoming` 返回授权项目和组默认分享；`/share-submissions` 供所有者检查及处理匿名投稿。目录直链以 `/d/{token}/` 为前缀，按路径段编码，默认 7 天有效。
- 全站登录提示使用 `GET /announcement`，确认后 `POST /announcement/read` 传回该次 `revision`。收件箱及订阅、邮件验证和 Webhook 配置使用 `/notifications` 下的接口。
- 通知中心使用 `GET /notifications/unread?announcements=1`。`unread` 仍为收件箱未读数；`announcements` 单独返回未读数、优先级最高的未读弹窗和 `next_change_at`。客户端以 `server_time` 为基准，在下次生效或到期时刷新。
- `GET /notifications?category=uploads&unread=1` 读取未读上传通知。可选类别：`uploads`、`tasks`、`shares`、`account`、`membership`、`delivery`。同批上传只计一条，`upload_count` 为已有上传通知的文件数。用 `GET /notifications?batch={id}&limit=10` 读取截至这条通知的明细，按 `file_id` 定位文件。改变筛选条件或切换批次时从首页开始。
- `PUT /notifications/read` 支持 `{"id":"7"}`、`{"ids":["7","9"]}`（1 至 100 条）或 `{"through":"9","category":"tasks"}`。`through` 取当前列表第一条的 ID，省略 `category` 时覆盖所有类别。读取上传汇总只处理当时已列入的文件，后续完成的文件仍会提醒。
- `GET /announcements?page=1&limit=10` 只返回当前组已生效的公告。确认时向 `POST /announcements/{id}/read` 提交整数 `revision`，重复确认保留首次阅读时间。公告变更或失效时返回 409，刷新后查看最新内容。
- `POST /public/reports` 传 `share_id,target,reason,description`，凭返回的单号查询 `GET /public/reports/{id}`。网页查询地址为 `/reports/{id}`，可在原分享撤销后查看状态和时间。管理员在 `/admin/reports` 处理。
- 分享者在“我的分享 → 处理记录”通过 `GET /reports` 查看本人的 resolved、revoked 记录，`?id=` 精确定位单号。每单可向 `POST /reports/{id}/appeal` 提交一次 `{"reason":"已补充授权证明"}`。分享者只看到单独填写的结论和自己的申诉；举报原文和内部意见仅供后台查看。处理结果只发站内通知。申诉通过后，已撤销的链接仍不可访问。
- `GET /desktop/windows` 提供 Windows 客户端，入口由 `features.windows_sync_available` 控制。同步与按需取回见 [Windows 客户端](../desktop/README.md)。
