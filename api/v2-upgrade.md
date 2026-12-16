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

- `GET /admin/settings/oauth-login`，`PATCH /admin/settings/oauth-login/{provider_key}`：`google|github|entra`。写 `enabled,display_name,client_id,client_secret?,tenant_id?`，租户仅 Entra；空密钥保留。读 `provider_key,display_name,enabled,protocol,client_id,tenant_id,redirect_uri,secret_configured,credentials_ready,available,connected_count`。保存后刷新 bootstrap；旧 `/admin/oauth-providers` 保留兼容。登录与绑定继续用 `POST /oauth/{provider}/start` 的 `purpose=login|bind`。
- `GET/PATCH /admin/settings`：`offline_enabled,billing_enabled,download_enabled` 默认开启；`offline_max_size_bytes` 默认 `"5368709120"`。`aria2_enabled,aria2_rpc_url,aria2_rpc_secret` 配置 RPC，URL 不带账号或查询串；只返回 `aria2_secret_configured`，空密钥保留。

## 离线下载

`POST /jobs/offline` 发送 `{url,parent_id?,policy_id?,filename?}`，返回 201 Job。目标目录默认 root，策略默认取用户组。`GET /jobs` 查询，`GET /jobs/stream` 先发 `snapshot` 数组，随后 `job` 事件按 id 合并。Job 含 `id,user_id,kind,status,stage,progress,attempt,max_attempts,payload?,result?,error_code?,error_message?,request_id?,created_at,updated_at`。

- `kind=offline_download`。HTTP(S) 只接受公网地址，至多 5 次重定向。`parse → fetch → verify → store`，进度 0–100。`succeeded` 后用 `result.node_id` 定位文件。下载地址不回显。
- 磁力链接 `magnet:?xt=urn:btih:…` 由 Aria2 节点接收，跟踪节点完成状态，文件保存在该节点；未启用时展示任务错误。
- `POST /jobs/{id}/retry` 重试失败或取消任务，`POST /jobs/{id}/cancel` 取消排队或运行任务。限本人离线任务或管理员；管理员全局操作仍可走 `/admin/jobs/{id}/retry|cancel`。

## 会员、订单和兑换

`GET /billing/catalog` 返回 `{plans,packs,membership}`。套餐与扩容包共用 `id,name,quota_bytes,enabled`；Plan 增加 `group_id,monthly_price_cents,yearly_price_cents,benefits`；Pack 增加 `price_cents,duration_days`。默认 50 GB、500 GB、2 TB 与注册默认额度一致，按十进制 GB、TB 计量。三种预置扩容包价格为 0，显示“待定价”，管理员设置正价后可下单。会员字段 `plan_id,group_id,status,starts_at,expires_at,auto_renew,extra_quota_bytes,quota_limit_bytes,quota_used_bytes,quota_reserved_bytes`，总额度已含扩容。

- `POST /billing/orders`：`{type:"plan",product_id:"plan-pro",cycle:"monthly"}`。套餐周期 `monthly|yearly`，扩容包 `type=pack,cycle=once`。返回 pending。`GET /billing/orders` 返回本人订单数组：`id,order_no,user_id,type,product_id,product_name,cycle,amount_cents,status,payment_method,created_at,paid_at,expires_at`。
- `POST /billing/orders/{id}/pay` 站内模拟确认，无外部扣款；重复支付返回原 paid 订单。`POST /billing/orders/{id}/cancel` 取消 pending。`POST /billing/redeem` 传 `{code}` 返回更新后的 catalog，同一用户同一码一次。支付、退款、兑换后刷新会员和用户信息。
- `GET/POST /admin/billing/plans`、`GET/POST /admin/billing/packs`，`PATCH/DELETE` 对应 `/{id}`。写入商品字段，修改支持部分字段。`GET /admin/billing/orders` 支持 `page,limit,q,user_id,type,status,product_id,sort,order`，返回 `items,total,page,limit,total_pages`；`PATCH /admin/billing/orders/{id}` 传 `{status:"paid"|"refunded"|"canceled",payment_method?}`，退款只撤回该订单权益。
- `GET/POST /admin/billing/redeem-codes`，`DELETE /admin/billing/redeem-codes/{id}`。生成参数 `type:plan|pack|quota,target_id?,quota_bytes?,duration_days?,max_uses?,count?,expires_at?,enabled?`。商品类用 target_id，自定义扩容用 quota_bytes；count 为 1–500，max_uses 默认 1，expires_at 为兑换截止时间。duration_days 为权益天数，0 时沿用扩容包期限或永久。返回数组，另含 `id,code,used_count,created_at`。

## 个人中心与文件

- `PATCH /auth/me` 支持 `avatar_text`（1–4 个字符）、`avatar_bg`、`name`、`bio`。`POST /auth/change-password` 传 `{current_password,new_password}`，成功后返回用户资料并撤销其他会话；保留原 `PATCH /auth/me` 改密入口。

- `GET /auth/me/stats`：`file_types` 内 image/doc/video/audio/archive/code/other 各含 `count,size_bytes`（在用文件）；`policies[]` 为 `policy_id,size_bytes`（含回收站）。另有 `share_count,trash_count,api_token_count,webdav_account_count,recent_events[]`。最近 20 条事件为 `id,action,level,occurred_at,target_type,target_id,error_code`。
- `GET/POST /auth/tokens`、`DELETE /auth/tokens/{id}`。传 `{name,scope:"read"|"write",expires_at?}`；read 仅 GET/HEAD。元数据 `id,name,scope,token_prefix,expires_at,last_used_at,revoked_at,created_at`，仅创建时返回 `token`。`DELETE /auth/sessions` 下线其他设备。
- `POST /auth/2fa/setup` 返回 `secret,otpauth_uri`，用于配对。`POST /auth/2fa/verify` 传 `{code:"012345"}`，`POST /auth/2fa/disable` 传 `{password}` 或 `{code}`，返回 `two_fa_enabled`。`POST /auth/login` 返回 401 `MFA_REQUIRED` 时保留登录表单，带六位字符串 `totp_code` 重新提交 `email,password,remember_me?`。动态码为 SHA-1、30 秒，容差前后各一周期。
- `GET/POST /webdav/accounts`、`PATCH/DELETE /webdav/accounts/{id}`。创建 `{name,username?,password?,root_path?,read_only?,enabled?}`，缺省自动生成凭据，密码仅创建时返回。自定义密码至少 12 位且含三类字符。列表另有 `id,last_used_at,created_at`；修改名称、根目录、只读及启用状态。客户端连接站点根路径 `/dav/`，Basic 独立凭据；支持 OPTIONS、PROPFIND（Depth 0/1）、GET、HEAD、PUT、MKCOL、DELETE、MOVE、COPY。移动或复制使用同源 Destination，重名返回 412，删除进回收站。
- `POST /files/archive` 传 `{node_ids,filename?}`，直接读取 ZIP 流。`PUT /files/{id}/content` 传 `{content}`，可带 `If-Match` 版本号或 ETag，返回新版 Node；JSON 请求体上限 2 MiB。
- `GET/POST /files/{id}/direct-links`、`DELETE /direct-links/{id}`。可传 `{max_downloads?,expires_at?}`，0 为不限次数。返回 `id,node_id,url,downloads,max_downloads,expires_at,created_at`。公开根路径 `GET /d/{token}/{filename}` 支持 Range（206），每次成功 GET 计一次，HEAD 不计，失效返回 404。
