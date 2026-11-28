# 管理员自建邮局 API 契约（Rev 2）

## 共通规则

沿用 [Bryfo API](API.md) 的会话、CSRF、Step-Up 和错误格式。管理端需管理员权限，用户端需有效会话，邮箱及操作均按用户 ID 归属查询。其他用户的资源返回 `404 NOT_FOUND`。所有管理端写入（含测试连接与 DNS 复检）都要求 `X-Bryfo-Step-Up`，并记录去敏后的审计日志。用户重置外部密码和销毁邮箱同样要求 Step-Up。

本功能所有 API 响应一律带 `Cache-Control: no-store`（包含错误响应）。管理凭据仅由指定请求字段输入。外部客户端一次性密码仅出现在重置成功响应中。响应、轮询、事件、日志与审计必须屏蔽上游认证信息、私钥、原始上游错误与内部连接细节。管理员的配置查询可读取已配置的端点与服务账号信息。

标识使用 UUID 字符串，时间使用 UTC RFC 3339 字符串，JSON 字段使用 `snake_case`。下述类型中 `?` 表示可省略，`| null` 表示可为 JSON `null`。空数组统一返回 `[]`。PATCH 仅应用传入字段，`null` 仅适用于明确标明可为空的字段。新增写入路由拒绝未知 JSON 字段（`DisallowUnknownFields`）。

## 路由

### 管理端 `/api/v1/admin/mailserver`

| 方法与相对路径 | Step-Up | 请求 | 成功响应 |
| --- | --- | --- | --- |
| `GET /config` | 否 | — | `200 ConfigResponse` |
| `PUT /config` | 是 | `ConfigInput` | `200 ConfigResponse` |
| `POST /test` | 是 | `{ config?: ConfigInput }` | `200 ConnectionTest` |
| `GET /domains` | 否 | `limit?, offset?` | `200 Page<Domain>` |
| `POST /domains` | 是 | `DomainCreate` | `202 OperationAccepted` |
| `PATCH /domains/{id}` | 是 | `DomainPatch` | `200 Domain` |
| `DELETE /domains/{id}` | 是 | — | `202 OperationAccepted` |
| `POST /domains/{id}/verify-dns` | 是 | — | `200 Domain` |
| `GET /mailboxes` | 否 | `limit?, offset?, domain_id?, user_id?, status?, q?` | `200 Page<AdminMailbox>` |
| `POST /mailboxes` | 是 | `MailboxAssign` | `202 OperationAccepted` |
| `PATCH /mailboxes/{id}` | 是 | `MailboxPatch` | `202 OperationAccepted` |
| `DELETE /mailboxes/{id}` | 是 | — | `202 OperationAccepted` |
| `GET /cleanup-tasks` | 否 | `limit?, offset?, status?, kind?` | `200 Page<Operation>` |
| `GET /cleanup-tasks/{id}` | 否 | — | `200 Operation` |

`q` 按邮箱地址模糊搜索。分页 `limit` 默认 `50`（范围 `1–100`），`offset` 默认 `0`。响应 `next_offset` 为 `null` 表示已到末尾。列表默认按创建时间降序、同时间按 ID 排序。

### 用户端 `/api/v1/mailserver`

| 方法与相对路径 | Step-Up | 请求 | 成功响应 |
| --- | --- | --- | --- |
| `GET /claimable-domains` | 否 | — | `200 ClaimableDomainsResponse` |
| `POST /claim` | 否 | `MailboxClaim` | `202 OperationAccepted` |
| `POST /mailboxes/{id}/reset-client-password` | 是 | — | `200 ClientPasswordResponse` |
| `DELETE /mailboxes/{id}` | 是 | — | `202 OperationAccepted` |
| `GET /cleanup-tasks/{id}` | 否 | — | `200 Operation` |

`{id}` 为托管邮箱 ID（`managed_mailboxes.id`）。工作台通过 `GET /api/v1/accounts` 中的 `managed_mailbox.id` 获取。用户可查询本人或针对本人发起的邮箱操作（不依赖邮箱行是否仍存在）。用户被停用或删除后，由管理端追踪远端任务。

## 配置与能力

```ts
type UUID = string;
type Timestamp = string;
type Port = number;
type Mode = "cloud" | "self_hosted";
type AllocationMode = "admin_only" | "self_claim";
type PlanID = string; // lowercase plan slug matching ^[a-z0-9][a-z0-9_-]{0,63}$ (e.g. "free" | "pro" | "ultra" or custom plan)
type DomainStatus = "provisioning" | "active" | "deleting" | "failed";
type DKIMAlgorithm = "ed25519" | "rsa2048";

interface Capabilities {
  mode: Mode;
  enabled: boolean;
  external_client_allowed: boolean;
}

interface Endpoint {
  host: string;
  port: Port;
  security: "tls" | "starttls";
  tls_server_name?: string;
}

interface ExternalEndpoint {
  host: string;
  port: Port;
  security: "tls" | "starttls";
}

interface ExternalClientSettings {
  imap: ExternalEndpoint;
  smtp: ExternalEndpoint;
}

interface Config {
  enabled: boolean;
  provider_kind: "sidecar" | "external";
  public_hostname: string;
  public_ipv4?: string;
  public_ipv6?: string;
  jmap_base_url: string;
  jmap_auth: "basic" | "bearer";
  admin_username: string | null;
  internal_imap: Endpoint;
  internal_smtp: Endpoint;
  external_client: ExternalClientSettings | null;
}

interface ConfigInput extends Config {
  admin_secret?: string;
}

interface ConfigResponse {
  capabilities: Capabilities;
  provider_id: UUID | null;
  config: Config | null;
  admin_secret_set: boolean;
}

interface ConnectionTest {
  checks: Array<{
    service: "jmap" | "imap" | "smtp";
    status: "pass" | "fail" | "skipped";
    duration_ms: number | null;
    code?: string;
  }>;
}
```

`PUT /config` 整体替换配置。管理密码或 Bearer API Key 由 `admin_secret` 传入。首次配置、更换 JMAP Origin、认证方式或服务账号时必须提供新密钥；同一服务端点更新其他字段时可省略密钥。空字符串、`null` 和脱敏占位字符串均无效。`basic` 要求提供 `admin_username`；`bearer` 要求 `admin_username: null`。存在未销毁资源或未完成任务时，换绑其他 Stalwart 实例返回 `409 MAILSERVER_PROVIDER_IN_USE`。

`POST /test` 传 `{}` 检测已保存配置，传 `{ config }` 按同等校验规则检测草稿（不落库、不建箱、不发信）。合法请求的探测结果通过 `checks` 返回，单项失败时 HTTP 仍返回 `200`。

`cloud` 模式下 `external_client_allowed` 恒为 `false`，且 `external_client` 必须为 `null`。`self_hosted` 模式配置了外部端点且启用邮局时，全站 `external_client_allowed` 为 `true`；单个邮箱还需 `external_client_enabled = true` 方可签发 `AppPassword`。

## 域名与 DNS

```ts
interface Page<T> {
  items: T[];
  next_offset: number | null;
}

interface DomainPolicy {
  allocation_mode: AllocationMode;
  min_plan_id: PlanID;
  max_mailboxes_per_user: number;
  default_quota_bytes: number;
  custom_reserved_localparts: string[];
  is_active: boolean;
}

interface DomainCreate extends Partial<DomainPolicy> {
  domain: string;
  dkim_algorithm?: DKIMAlgorithm;
}

type DomainPatch = Partial<DomainPolicy>;

interface DNSRecord {
  purpose: "ownership" | "mx" | "spf" | "dkim" | "dmarc";
  name: string;
  type: "TXT" | "MX";
  expected: string;
  found: string[];
  status: "unchecked" | "pass" | "missing" | "mismatch" | "error";
}

interface Domain extends DomainPolicy {
  id: UUID;
  domain: string;
  status: DomainStatus;
  dkim_algorithm: DKIMAlgorithm;
  dkim_selector: string;
  dns_verified: boolean;
  dns_verified_at: Timestamp | null;
  dns_checked_at: Timestamp | null;
  dns_records: DNSRecord[];
  created_at: Timestamp;
  updated_at: Timestamp;
}

interface ClaimableDomain {
  id: UUID;
  domain: string;
  allocation_mode: "self_claim";
  min_plan_id: PlanID;
  max_mailboxes_per_user: number;
  claimed_count: number;
  dns_verified: boolean;
  claim_allowed: boolean;
  claim_block_reason:
    | "PLAN_REQUIRED"
    | "MANAGED_MAILBOX_LIMIT_REACHED"
    | "ACCOUNT_QUOTA_EXCEEDED"
    | "DOMAIN_NOT_VERIFIED"
    | "GRACE_PERIOD_READ_ONLY"
    | null;
  reserved_localparts: string[];
}

interface ClaimableDomainsResponse {
  capabilities: Capabilities;
  domains: ClaimableDomain[];
}
```

新建域名自动归一化为小写 ASCII / IDNA，默认 `admin_only`、`pro`、每用户每域 1 箱、1 GiB、`ed25519`、空自定义保留列表、`is_active = true`。新建时直接指定 `self_claim` 会返回 `409 DOMAIN_NOT_VERIFIED`，须先完成 DNS 验证。`domain`、`dkim_algorithm` 与 `dkim_selector` 创建后只读。`max_mailboxes_per_user` 范围 `1–50`，`default_quota_bytes` 为正整数。

`verify-dns` 核查 `_bryfo-verify.<domain>` TXT、MX、唯一有效 SPF、DKIM（含 255 字节分段重组）与唯一有效 DMARC。查核通过由 `dns_verified` 表达，与最近成功时间 `dns_verified_at` 区分。删除域名时若存在托管邮箱、未完成操作或非 Bryfo 拥有的上游引用，返回 `409 DOMAIN_IN_USE`。

`claimable-domains` 列出已启用的 `self_claim` 域名（即使调用者受套餐或数量限制也返回，以便前端展示原因）。功能关闭时返回 `200` 且 `domains: []`。有计费模块时按实际生效套餐及 DB `sort_order` 判断门槛，`self_hosted` 无计费时跳过套餐门槛；两种模式均检查单域名上限与总账号上限。

## 邮箱、工作台账号与外部密码

```ts
type MailboxStatus = "provisioning" | "active" | "suspended" | "deleting" | "failed";
type SendDisabledReason = "admin_suspended" | "user_disabled" | "plan_downgrade";

interface MailboxClaim {
  domain_id: UUID;
  localpart: string;
  display_name?: string;
  color_hex?: string;
}

interface MailboxAssign extends MailboxClaim {
  user_id: UUID;
  quota_bytes?: number;
  external_client_enabled?: boolean;
}

interface MailboxPatch {
  quota_bytes?: number;
  suspended?: boolean;
  external_client_enabled?: boolean;
}

interface ManagedMailbox {
  id: UUID;
  domain_id: UUID;
  mail_account_id: UUID | null;
  localpart: string;
  email: string;
  quota_bytes: number;
  status: MailboxStatus;
  send_disabled_reasons: SendDisabledReason[];
  external_client_allowed: boolean;
  external_client_enabled: boolean;
  created_by: "admin" | "self_claim";
  created_at: Timestamp;
  updated_at: Timestamp;
}

interface AdminMailbox extends ManagedMailbox {
  user_id: UUID;
  user_email?: string;
}

interface ClientPasswordResponse {
  mailbox_id: UUID;
  username: string;
  password: string;
  imap: ExternalEndpoint;
  smtp: ExternalEndpoint;
}
```

管理员分配允许使用保留前缀，仍受用户全站槽位及单域名上限约束。外部客户端单箱开关默认关闭，开启 `external_client_enabled: true` 需先满足全站 `external_client_allowed`。`reset-client-password` 要求邮箱为 `active` 且外部能力已启用，确认撤销旧外部专用密码后再返回新的一次性 `AppPassword`。

| `status` | 行为 |
| --- | --- |
| `provisioning` | 地址与配额已预留，正在上游创建或对账。 |
| `active` | 可正常同步和收信；存在 `send_disabled_reasons` 时禁止发信。 |
| `suspended` | 管理员或用户封禁停权，本地拒绝同步连接与发信，远端状态以 operation 追踪。 |
| `deleting` | 本地立即禁止读写，远端主体销毁队列处理中。 |
| `failed` | 开户或对账失败；上游归属未证实时继续保留地址与槽位。 |

### `/api/v1/accounts` 兼容性

- 在现有 `Account` DTO 新增 `is_managed: boolean` 与 `managed_mailbox: ManagedMailbox | null`。
- 普通 `PATCH /api/v1/accounts/{id}` 对托管账号仅允许改 `display_name`、`color_hex` 与用户自主 `paused`（当存在管理员/用户/账务停权时拒绝 `paused: false`）；禁止写入 `password`、`server_saves_sent`、`username`、`auth_type`、`is_managed`、邮箱地址及 IMAP/SMTP 端点字段（返回 `409 MANAGED_ACCOUNT_FIELD_READ_ONLY`）。
- `PATCH /api/v1/accounts/{id}/profile` 可改签名与撤回秒数；托管账号的 `send_as_aliases` 仅接受上游已授权地址。
- `DELETE /api/v1/accounts/{id}` 遇到托管账号返回 `409 MANAGED_MAILBOX_RELEASE_REQUIRED`。OAuth 回调遇到同地址托管账号或有效预留时沿用既有错误重定向 `302` 至 `/?oauth_error=MANAGED_ACCOUNT_CONFLICT`。

## 持久操作与轮询

```ts
type OperationStatus = "pending" | "running" | "retrying" | "succeeded" | "failed" | "superseded";

type OperationKind =
  | "domain_create"
  | "domain_delete"
  | "account_provision"
  | "account_update"
  | "account_suspend"
  | "account_restore"
  | "account_destroy"
  | "credential_revoke"
  | "orphan_reconcile";

interface OperationAccepted {
  operation_id: UUID;
  status_url: string;
  domain_id: UUID | null;
  mailbox_id: UUID | null;
}

interface Operation extends OperationAccepted {
  kind: OperationKind;
  status: OperationStatus;
  mail_account_id: UUID | null;
  attempts: number;
  next_retry_at: Timestamp | null;
  error_code: string | null;
  created_at: Timestamp;
  updated_at: Timestamp;
}
```

`202` 表示本地已持久受理；响应头 `Location` 与 JSON `status_url` 指向同站对应的 `cleanup-tasks/{id}`。`POST /domains`、`POST /mailboxes` 与 `POST /claim` 支持 `Idempotency-Key`（1–128 位 ASCII `[A-Za-z0-9._-]`）；同调用者同路由同键同规范化请求返回既有 `202` 操作，同键异参返回 `409 IDEMPOTENCY_CONFLICT`。

前端按 `status_url` 轮询（初始 2 秒，逐次退避）；`pending`/`running`/`retrying` 为进行中，`succeeded`/`failed`/`superseded` 为终态。

## 错误码

沿用 Bryfo `{ "code": string, "error": string, "details"?: object }` 结构：

| HTTP | `code` | 使用时机与 `details` |
| --- | --- | --- |
| 400 | `VALIDATION_ERROR` | 字段、端点格式、UUID、枚举或未知 JSON 字段不合法。可有 `field`。 |
| 400 | `INVALID_LOCALPART` | localpart 格式不合法。`field: "localpart"`。 |
| 400 | `MANAGED_MAILBOX_RESERVED` | 自申领命中保留前缀。`field: "localpart"`。 |
| 400 | `MAILSERVER_CREDENTIAL_REQUIRED` | 初次配置或更换认证绑定时缺少密钥。`field: "admin_secret"`。 |
| 400 | `MAILSERVER_ENDPOINT_BLOCKED` | 端点、DNS 解析、TLS 身份或 JMAP discovery origin 违反安全策略。可有 `field`。 |
| 401 | `UNAUTHORIZED` | 缺少有效会话。 |
| 403 | `FORBIDDEN` | 缺少必要权限角色。 |
| 403 | `STEP_UP_REQUIRED` | 受保护路由缺少有效 Step-Up 令牌。 |
| 403 | `PLAN_REQUIRED` | 未达域名最低套餐门槛。可有 `min_plan_id`。 |
| 403 | `GRACE_PERIOD_READ_ONLY` | 订阅宽限期内拒绝申领。 |
| 403 | `ACCOUNT_QUOTA_EXCEEDED` | 站内总邮箱槽位已满。可有 `limit`。 |
| 403 | `EXTERNAL_CLIENT_NOT_ALLOWED` | 部署模式或单箱策略禁止外部客户端。 |
| 403 | `MANAGED_MAILBOX_SEND_DISABLED` | 该托管邮箱禁止发信。可有 `send_disabled_reasons`。 |
| 404 | `NOT_FOUND` | 资源不存在或不在当前用户授权范围内。 |
| 409 | `MANAGED_MAILBOX_RELEASE_REQUIRED` | 普通账号 DELETE 命中托管账号。 |
| 409 | `MANAGED_ACCOUNT_CONFLICT` | OAuth 或常规添加撞到同用户托管地址。 |
| 409 | `MANAGED_ACCOUNT_FIELD_READ_ONLY` | 尝试写入受管只读字段。可有 `field`。 |
| 409 | `MANAGED_MAILBOX_STATE_CONFLICT` | 当前状态或操作版本不允许该动作。可有 `status`。 |
| 409 | `MANAGED_MAILBOX_LIMIT_REACHED` | 单域名每用户数量上限已满。可有 `limit`、`claimed_count`。 |
| 409 | `ADDRESS_UNAVAILABLE` | 邮箱地址已存在、已预留或上游存在同名主体。 |
| 409 | `DOMAIN_UNAVAILABLE` | 域名已存在、已停用或未开放自申领。 |
| 409 | `DOMAIN_NOT_VERIFIED` | 域名 DNS 验证尚未通过或已失效。 |
| 409 | `DOMAIN_IN_USE` | 域名仍有邮箱、未完成操作或上游引用。 |
| 409 | `MAILSERVER_PROVIDER_IN_USE` | 换绑邮局实例将导致既存资源或任务失去原 provider。 |
| 409 | `IDEMPOTENCY_CONFLICT` | 同一幂等键对应不同请求内容。 |
| 429 | `RATE_LIMITED` | 触发限流。 |
| 502 | `MAILSERVER_UPSTREAM_ERROR` | 上游 Stalwart 拒绝或返回异常。 |
| 503 | `EMERGENCY_READ_ONLY` | 全站紧急只读模式已开启。 |
| 503 | `MAILSERVER_DISABLED` | 邮局功能尚未启用。 |
| 503 | `MAILSERVER_UNAVAILABLE` | 管理端点暂不可用。 |
| 500 | `INTERNAL_ERROR` | 未预期后端错误。 |

## Localpart 共用验收案例

仅接受以下整串匹配的 ASCII 格式（1–64 字符），且显式拒绝连续点号 `..`（前端校验须排除尾端换行 `\n`）：

```regex
^[a-z0-9](?:[a-z0-9._-]{0,62}[a-z0-9])?$
```

内置自申领保留前缀（`startsWith` 语义）：`abuse`、`postmaster`、`mailer-daemon`、`root`、`admin`、`webmaster`、`hostmaster`、`noc`、`security`、`noreply`、`no-reply`、`system`、`support`、`billing`、`sales`、`info`、`contact`、`legal`、`privacy`、`dmarc`、`tlsrpt`、`autoconfig`、`autodiscover`、`bryfo`，并合并该域名的自定义列表通过 `reserved_localparts` 返回。

| 输入 | 自申领结果 |
| --- | --- |
| `a`、`hi`、`a.b`、`a_b`、`a-b`、`x9`、64 个 `a` | 格式合法 |
| 空串、65 个 `a`、`a..b`、`.ab`、`ab.`、`-ab`、`ab_`、`a+b`、`A`、`中文`、` hi`、`hi `、`hi\n` | `INVALID_LOCALPART` |
| `admin`、`admin-team`、`abuse2`、`noreply`、`no-reply` | `MANAGED_MAILBOX_RESERVED` |
| `team1`（该域自定义前缀含 `team`） | `MANAGED_MAILBOX_RESERVED` |
| `hi`（上游已有同名主体） | `ADDRESS_UNAVAILABLE` |
