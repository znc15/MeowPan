# MeowPan 管理端 API 对接

前缀为 `/api/v1/admin`。完整字段、必填项与枚举见 [OpenAPI 3.1](openapi.yaml) 的 `components.schemas`。表中的响应类型指解包后的 `data`，默认状态码为 200。

- 使用现有会话，管理入口只向 `user.role === 'admin'` 展示。服务端根据会话查询角色，匿名 401，`user` 和 `operator` 均为 403，包括审计和监控。
- POST、PATCH、DELETE 发送 `X-CSRF-Token`，取自 `/api/v1/bootstrap` 或 `/api/v1/auth/me` 的 `data.csrf_token`。成功响应为 `{data, request_id}`；204 无响应体。失败为 `{request_id, error: {code, message, retryable, field_errors?}}`。400 按 `field_errors` 展示字段提示，409 提示冲突。
- `Page<T>` 为 `{items: T[], total, page, limit, total_pages}`。查询 `page` 从 1 起，`limit` 默认 20、上限 100。时间采用 RFC 3339 UTC，字节响应为十进制字符串，写入优先传字符串，避免 JavaScript 大整数精度损失。
- 用户列表从 `data.items` 读取当前页。用户组、策略和接入配置为数组。审计日志使用顶层游标，刷新和追加时按事件 ID 合并。

## 运行状态与订单对账

- `GET /overview` 中，`oldest_queued_wait_seconds` 为空表示没有可计算的排队时长。`storage_capacity` 按启用策略统计使用和上传预留，80% 提醒、90% 严重。`probe_health` 返回最近的探测结果和异常目标，未探测与失败分别计数。
- `GET /billing/orders` 支持组合 `q`、`payment_method`、`status`、`created_from` 与 `created_before`。将用户选定的本地日期转换为 RFC 3339，起点包含当天零时，终点为结束日期次日零时，取前不取后。`summary` 覆盖所有匹配页，`amount_cents` 是订单标价总额，`net_cents` 为结算净额，`by_status` 提供各状态数量与金额。
- `GET /billing/orders/export` 沿用相同筛选与排序，返回全部匹配订单 CSV。可传 `locale=en-US`；导出会留下审计记录。

## 账号与权限

| 方法和相对路径 | 查询或 JSON 请求 | 响应 |
| --- | --- | --- |
| GET /overview | 无 | Overview：用户、组、策略、文件、目录、分享、回收站、待处理举报和申诉数、展示中和待发布公告数、详细任务状态、24h 审计数、可用磁盘字节与数据库方言 |
| GET /users | q、role、status、group_id、sort、order、page、limit | `Page<AdminUser>` |
| POST /users | email、name、password 必填；可传 bio、role、status、group_id、quota_limit_bytes | 201 AdminUser |
| PATCH /users/{id} | 上述字段中除 password 外的变更项 | AdminUser |
| POST /users/{id}/reset-password | `{new_password}`，至少 8 个字符 | 204，目标用户全部会话失效 |
| DELETE /users/{id} | 无 | 204 |
| POST /users/quota-preview | `{user_ids, new_quota_limit_bytes}` | `{impacted_count, items: QuotaItem[]}` |
| POST /users/quota-apply | 同预览 | `{updated, impacted_count, items: QuotaItem[]}` |
| GET /groups | 无 | Group[] |
| POST /groups | name 必填，其他字段见下 | 201 Group |
| PATCH /groups/{id} | 用户组变更项 | Group |
| DELETE /groups/{id} | 无 | 204，内置组、注册默认组、有成员的组返回 409 |

用户排序键为 `created_at`、`last_login_at`、`quota_used_bytes`、`name`；`order` 为 `asc` 或 `desc`，默认创建时间倒序。`last_login_at` 来源为最近会话认证时间，无记录返回空字符串。用户含 `group_name` 及 `quota_limit_bytes`、`quota_used_bytes`、`quota_reserved_bytes`。角色为 `admin / operator / user`，状态为 `active / disabled`。

Group 可写字段：`name, default_policy_id, policy_ids, balance_weights, balance_region, allow_policy_migration, quota_limit_bytes, max_file_size_bytes, trash_retention_days, share_enabled, drive_enabled, webdav_enabled, speed_limit_kbps, allow_remote_download`。只读字段含 `id, default_policy_name, member_count, created_at`。

## 策略、文件、分享与回收站

| 方法和相对路径 | 查询或 JSON 请求 | 响应 |
| --- | --- | --- |
| GET /policies | 无 | AdminPolicy[]，含停用项、文件数、容量、上传会话数、最近检测结果及脱敏 options |
| POST /policies | name、label、driver 必填，其他字段见下 | 201 AdminPolicy |
| PATCH /policies/{id} | 策略变更项；设默认传 `{is_default: true}` | AdminPolicy |
| DELETE /policies/{id} | 无 | 204，默认、内置本地或有引用的策略返回 409 |
| POST /policies/{id}/probe | 无 | `{policy_id, driver, healthy, latency_ms, message, checked_at}` |
| GET /files | q、owner_id、policy_id、kind、file_type、sort、order、page、limit | `Page<AdminFile>`，含完整 path、所有者、策略、字节与时间 |
| GET /files/{id} | 无 | FileDetail，附 object_id、storage_key、sha256、version_count、share_count、child_count |
| PATCH /files/{id} | display_name、parent_id、locked，按需传入 | FileDetail |
| DELETE /files/{id} | permanent 默认 false | 204 |
| GET /shares | q、status、owner_id、has_password、page、limit | `Page<AdminShare>` |
| GET /shares/{id} | 无 | AdminShare，含 node_path、token_prefix、has_password、访问量、下载量与状态 |
| PATCH /shares/{id} | revoked、expires_at、allow_preview、allow_download，按需传入 | AdminShare |
| DELETE /shares/{id} | 无 | 204 |
| GET /trash | q、owner_id、page、limit | `Page<TrashItem>` 加 reclaimable_bytes、expired_count，汇总覆盖全部筛选结果 |
| POST /trash/{id}/restore | 无 | FileDetail，原目录缺失回退 root，同名自动改名 |
| DELETE /trash/{id} | 无 | 204 |
| POST /trash/purge-expired | 无 | `{purged_count, released_bytes, purged_objects, cleanup_pending}` |

- 存储容量：`quota_used_bytes` 计入实际保留的对象（含历史版本和回收站）及无对象的在用文件。`quota_reserved_bytes` 是 `open_upload_count` 个未结束上传会话预留的完整大小，含暂停待续传的会话。`quota_available_bytes` 为总量扣除两者后的非负余额。`file_count` 仅统计在用文件。
- 存储健康：`last_probe` 为当前服务进程对该配置的最近检测记录，`checked_at` 是实际检测时间。批量检测覆盖筛选出的全部页已启用策略，最多并发 3 项。手动检测始终访问驱动，读 `healthy` 判断结果。修改配置、写入失败或服务重启后，列表可能暂时无记录。
- 上传参数：在策略的 `options` 中设置 `chunk_size_mib`（1–1024）、`parallel_parts`（1–6，默认 3）、`session_ttl_hours`（1–168）和 `upload_mode`（`auto` 自动或 `proxy` 服务器中转）。省略保留原值，传 `null` 恢复默认。新会话使用实际命中的策略，S3 兼容存储按 5 MiB 下限与 10000 片上限调整分片。已创建的会话保留分片大小、直传权限及过期时间，恢复时读取当前并发上限。
- 策略配置：`name, label, driver, endpoint, region, bucket, prefix, secret_ref, options, capabilities, allowed_mime_types, quota_total_bytes, max_file_size_bytes, enabled, is_default`。驱动表单使用 `GET /api/v1/storage/drivers`。保留密钥时省略对应键。切换默认策略会同步跟随旧默认值的内置组。`group_ids` 将策略设为所选组的默认值。组内授权使用 `PATCH /groups/{id}`，`policy_ids` 包含默认策略，`balance_weights` 按策略 ID 分配 0 至 10000 的权重，`balance_region` 可限定地域。写入优先采用手动选择，其次为可用的目录首选，最后按组内权重或组默认分配。`speed_limit_kbps` 为每个下载响应的速率上限。
- 文件排序键为 `updated_at`、`size_bytes`、`display_name`、`created_at`，默认更新时间倒序。`parent_id` 为同一用户目录 ID 或 `root`。移入回收站时撤销子树分享和直链，当前文件与保留的历史版本继续占用账户配额；永久删除释放配额，零引用对象进入 `purge_objects` 任务。`cleanup_pending=true` 表示物理清理尚有待重试项。
- 收集链接带 `upload_only: true`。可以调整到期时间或撤销链接，预览和下载固定为关闭。停止收集后，目录所有者仍可处理已收到的投稿。
- 分享合集返回 `is_collection: true`、`item_count` 和合集标题。`node_id` 为分享 ID，`node_path` 为合集名称。分享和举报搜索支持合集名、直接成员名及成员数量。文件详情的 `share_count` 包括直接分享该文件的链接和将它作为直接成员的合集。
- 合集可统一修改预览、下载和有效期。回收站移走直接成员时，链接仍可访问其余成员；最后一项移除时链接撤销，空合集恢复请求返回 409。
- 分享状态为 `active / expired / revoked`。`revoked: false` 恢复授权，过期分享还需更新有效期。`expires_at` 传 `null` 或空字符串表示永久，省略保留原值。

## 设置、接入与运维

| 方法和相对路径 | 查询或 JSON 请求 | 响应 |
| --- | --- | --- |
| GET /settings | 无 | SiteSettings |
| PATCH /settings | 仅传改动的设置键 | SiteSettings |
| GET /oauth-providers | 无 | AdminProvider[] |
| PATCH /oauth-providers/{provider_key} | enabled、display_name、description，按需传入 | AdminProvider |
| GET /jobs | status、kind、q、page、limit | `Page<AdminJob>`，含用户、stage、progress、attempt、max_attempts、error_code、error_message；`file_copy` 和 `share_save` 的 result 仅含 completed_files、total_files、copied_bytes、total_bytes |
| POST /jobs/{id}/retry | 无，允许 failed、paused、canceled | AdminJob |
| POST /jobs/{id}/cancel | 无，允许 queued、running、paused | AdminJob |
| GET /audit-logs | since（默认 1h）、service、storage_backend、level、request_id、cursor、limit（默认 50） | `{data: AuditEvent[], page: {has_more, next_cursor}, request_id}` |
| GET /announcements | q、status、page、limit | `Page<AdminAnnouncement>`，含当前版本的 read_count |
| POST /announcements | title、content 必填，按需传 group_ids、starts_at、ends_at、pinned、popup、status | 201，AdminAnnouncement |
| GET /announcements/{id} | 无 | AdminAnnouncement |
| PATCH /announcements/{id} | revision 及改动字段 | AdminAnnouncement，版本冲突返回 409 |
| DELETE /announcements/{id} | 查询参数 revision | 204，删除公告与阅读记录 |
| GET /reports | q、status、target、appeal_status、page、limit | 举报及处理记录，含申诉和处理人 |
| PATCH /reports/{id} | status 为 resolved、dismissed 或 revoked，附内部记录 resolution，可另填 owner_message 给分享者 | revoked 同时撤销关联分享；dismissed 清空对外结论 |
| PATCH /reports/{id}/appeal | status 为 accepted 或 rejected，result 填写分享者可见的处理结果 | 返回单号和申诉状态，保留原分享状态 |
| GET /audit-archives | page、limit | 归档批次及事件数 |
| POST /audit-archives | `{"before_date":"2026-12-01"}` | 归档所选 UTC 日期零点之前的未归档事件 |
| GET /audit-archives/{id} | 无 | NDJSON 下载 |
| DELETE /audit-archives/{id} | 无 | 204，永久删除该批次及所含事件 |
| GET /metrics | 无 | Metrics：latency_p95_ms、error_rate、total_requests、oldest_queued_wait_seconds、policies、free_disk_bytes、updated_at |

在“公告管理”发布定向公告：`group_ids` 为空数组时面向所有组。`status` 默认为 draft，改成 published 后按开始和结束时间展示，改成 withdrawn 可提前撤下。`state` 将已发布公告分为 scheduled、active、expired，可用于查询。保存实际变更时版本递增，阅读人数按新版本统计。

概览的 `pending_reports`、`pending_appeals` 分别对应 `/reports?status=pending` 和 `/reports?appeal_status=pending`；`active_announcements`、`scheduled_announcements` 按公告条数统计。提交申诉结果后，分享者从站内通知进入对应记录。

站点设置包括名称、副标题、全站登录提示、注册默认组、上传与回收站限制、分享、离线下载、计费和下载开关。`site_announcement` 更新后按版本展示，用户确认后通过 `/api/v1/announcement/read` 记录已读。

- 登录服务：`GET /settings/oauth-login`，`PATCH /settings/oauth-login/{provider_key}`。`GET/PUT /settings/registration-domains` 配置注册域名和发件服务。前台按 `oauth_providers[].enabled` 展示入口。
- 下载节点：`GET/POST /offline-nodes`，`PUT/DELETE /offline-nodes/{id}`，`POST /offline-nodes/{id}/probe`。批量检测逐个请求启用的节点，最多同时检测 3 个。健康状态含 online、offline、unknown；`checked_at` 为最近检测时间。
- 会员与支付：`/billing` 下管理商品、订单、兑换码及对账。订单支持按用户名、用户 ID、订单号、商品名搜索。点用户名查看用户 ID 和交易号。[配置与调用示例](v2-upgrade.md) 给出了支付回调、线下到账与转存流程。

## 主题与启动数据

`GET /api/v1/bootstrap` 返回 `brand, site_subtitle, site_announcement, features, oauth_providers`。登录后从 `data.user.preferences` 初始化外观，`GET /api/v1/auth/me` 也返回同一对象。前端状态 `railMode` 映射为 `rail_mode`。

`PATCH /api/v1/auth/me` 按键合并偏好，可同时传 `name` 和 `bio`；响应为 `data: User`。只发送发生变化的键，例如：

```json
{
  "preferences": {
    "theme": "system",
    "seed": "sage",
    "shape": "standard",
    "density": "compact",
    "rail_mode": true
  }
}
```

`theme` 支持 `light / dark / system`，并保留 `locale, compact, notifications` 偏好键。
