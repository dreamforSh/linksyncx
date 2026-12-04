## 1. P1 修 bug（无数据迁移）

- [x] 1.1 身份无法持久化时不再生成临时随机 device_id：`GetOrCreateFingerprint` 返回 `ErrClientIdentityUnavailable`；主转发、OpenAI 兼容入口、mimic 注入返回可换号错误（503，同账号重试一次，`RequestScopedTransient` 不封禁账号）；count_tokens 返回 503 `overloaded_error`。不再降级透传客户端身份。
- [x] 1.2 `metadata.user_id` 新格式原位改写：保留客户端键序与 `ti` / `tk` 等字段；`parent_session_id` 用与 `session_id` 相同的账号作用域映射；单会话模式下删除 `parent_session_id`。
- [x] 1.3 无可映射会话的请求按 D4 取会话 ID：单会话模式 → 客户端 `X-Claude-Code-Session-Id` 映射 → 账号最近活跃会话 → 环境会话；存储故障退回 15 分钟分桶的确定性 ID。messages 与 count_tokens 都覆盖透传来的未映射客户端会话头。新增 Redis 键 `claude:session:{id}:last`、`claude:session:{id}:ambient`（15 分钟 TTL），最近活跃会话写入按会话节流 1 分钟。
- [x] 1.4 请求路径提前刷新窗口 3 分钟 → 5 分钟（与 token 缓存提前失效窗口一致）。
- [x] 1.5 记录 `refresh_token_expires_at`：授权码交换有 `refresh_token_expires_in` 用它，否则 +30 天（仅在有 refresh token 时）；刷新只在上游返回时更新，否则沿用旧值。后台刷新、手动刷新、CRS 同步三处落库。

## 2. P2 身份入库

- [x] 2.1 `account_client_identities` 表（迁移 252）：`account_id` 主键随账号级联删除，另有 `platform`、`identity_epoch`（≥ 0）、`device_id`（非空）、`owner_ref`、`user_agent`、`headers` JSONB。迁移只建表，存量身份在运行时收编。仓储全部是条件写：首建 `ON CONFLICT DO NOTHING`（先写者胜）；头升级按 `identity_epoch + device_id` 条件更新，只补空的 `owner_ref`；轮换按期望代次 CAS，行缺失时以期望代次 + 1 插入。条件不成立时读回库中当前记录。
- [x] 2.2 读路径以库为准。Redis 命中且已入库时直接用，热路径不访问数据库。Redis 有、库无的存量身份原样收编（device_id 不变、补上主人）；库不可用时继续用缓存身份，1 分钟后重试。Redis 未命中读库并回填；库中也没有才新建，且必须先写库成功；Redis 读失败且库中无记录时失败关闭。UA / 头升级先写库再写缓存，写库失败不改缓存，本次也不应用随客户端变化的合并升级。缓存超过 24 小时未写入时续期并与库对账。缓存写入按代次单调，慢请求不能把重置前的旧身份写回；缓存代次高于库（数据库回滚）时以库为准。
- [x] 2.3 管理端「重置客户端身份」：`POST /admin/accounts/:id/reset-client-identity`，仅限 Claude OAuth / setup-token 账号，账号操作菜单里带确认弹窗。重置时 `identity_epoch + 1`、新 device_id、默认 UA 与头，并清掉账号级会话键（伪装、环境、最近活跃）；账号还没有身份时什么都不做。换主人在读身份时检测，记录主人与 `extra.account_uuid` 都已知且不同才轮换；与原计划不同，没有挂在重新授权入口上。
- [x] 2.4 会话映射种子加入 `identity_epoch`：代次 0 沿用原种子 `{account_id}::{K}`，上线时进行中的对话会话 ID 不变；代次 ≥ 1 用 `{account_id}::e{epoch}::{K}`。messages、count_tokens 和会话头同步一致。

## 3. P3 会话预算

- [x] 3.1 系统设置「Claude 账号默认会话上限」：`claude_default_max_sessions`，默认 5，0 = 不限（一键恢复旧行为），可填 0–1000，位于「网关服务 → 网关调度设置」。生效预算统一由 `ClaudeSessionBudget` 计算，优先级为：单会话模式 1 → 账号自己的 `max_sessions` → 系统默认值。名额登记与释放、账号列表、分组容量都用这个值。账号的 `max_sessions` 字段仍只表示账号自己的配置；列表另返回 `session_budget`，避免编辑保存时把默认值写死进账号。
- [x] 3.2 已绑定对话回来时放行：调度器所有选号路径中，候选账号就是该对话的粘性绑定账号时，改用 `RegisterBoundSession` 登记。它不检查上限，名额被空闲超时回收时也会重新加入，账号可短暂超出预算；新对话照常受预算约束。
- [x] 3.3 会话 ID 伪装在界面上改名为「单会话模式」，生效预算为 1，覆盖账号的 `max_sessions`；调度快照补上了 `session_id_masking_enabled`，否则选号阶段识别不到单会话模式。账号列表的容量列对所有 Claude OAuth / setup-token 账号显示「活跃 / 预算」，提示里注明预算来源；分组容量按生效预算汇总。

## 4. P4 配额快照

- [x] 4.1 完整解析 `anthropic-ratelimit-unified-*`，口径对照本机 Claude Code 2.1.287 二进制里的解析代码：
  - 总状态、reset、representative-claim、fallback、upgrade-paths；
  - 窗口 5h / 7d / 7d_oi / overage 的 utilization、reset、surpassed-threshold，三者都按数字解析，非数字视为缺失（`"true"` 会被丢弃）；
  - 5h / 7d / 7d_oi 的 status；
  - overage 的 status、reset、disabled-reason、scope、in-use、月度用量与渠道用量；
  - grace 5h / 7d，钳到 [0, 1]；
  - slow 的 status、offer、retry-after、max-wait、budget-utilization、budget-reset。

  类型名为 `ClaudeRateLimitSnapshot`，落库键为 `extra.claude_rate_limit`，避免和已有的 `ClaudeQuotaService`（用量接口、重置卡）混淆。
- [x] 4.2 热存储与落库：
  - **热存储**：Redis 键 `claude:quota:{id}`（8 天 TTL），由 Lua 比较 `applied_at_ms`（收到响应头的时刻），只接受更晚的响应头，并返回写入前的快照。
  - **落库时机**：相对上一份已应用快照有实质变化时立即落库，否则每 60 秒至多一次，由 `claude:quota:{id}:persist` 的 `SET NX` 在多实例间共享。实质变化包括：状态、reset、代表窗口、预警阈值、用量的整数百分比、overage / 宽限区 / 低优先级状态。用量按整数百分比算，是为了让整数百分比的自动停调阈值仍然及时生效（偏离原计划）。
  - **落库方式**：一条带栅栏的 UPDATE，只有更晚收到的快照才写入，原来逐响应的「两次写库加一次回读」合并为这一条。会话窗口列和被动采样字段的映射与推算不变。
  - **降级**：Redis 不可用时退回进程内栅栏与节流，故障告警每分钟至多一条。
  - **错误响应**：429 等错误响应写入同一份快照，但只落库快照本身；窗口列和限流状态仍由原错误处理负责。
  - **管理员编辑**：编辑账号时保留库中快照，不被弹窗回传的旧副本覆盖。
- [x] 4.3 调度读取：
  - **降权**：新对话选号时，同优先级内优先选没有压力信号的账号，路由层把它作为优先级之后的次级排序键。压力信号只看账号级窗口（5h / 7d），包括 allowed_warning、越过预警阈值、宽限区和 slow = active；快照超过 1 小时未刷新时失效。全部候选都有压力时不排除任何账号，已绑定对话不受影响。
  - **rejected（偏离原计划）**：额度耗尽的停调仍由现有 429 处理负责（SetRateLimited），P4 只记录快照。若在 P4 再加一道按快照停调的闸门，会和管理员手动「清除限流」冲突；这部分留到 P5 拆分硬性 / 软性闸门时接入。

## 5. P5 换号策略

- [x] 5.1 粘性闸门拆为硬性 / 软性。调度器在模型路由之前先处理已绑定 Claude OAuth / setup-token 账号的对话（`selectBoundClaudeAccount`）。
  - **硬性原因**（交回原流程换号）：
    - 账号停用、出错或过期；被移出分组；
    - 路由、平台、利润门或渠道不允许；模型不支持；
    - 窗口费用上限用尽，或触发用量停调阈值；
    - 额度耗尽：限流快照显示 rejected、5h / 7d 用量满或会话窗口 rejected；没有快照时，任何限流都按耗尽处理；
    - 非规则触发的临时停调（如代理故障、鉴权失败），或剩余时间超过阈值的规则停调。
  - **软性原因**（不换号）：
    - 过载冷却：照常使用原账号；
    - 未表明耗尽的短时限流、阈值内的自定义规则停调（含模型级）、RPM 超限：返回可重试错误；
    - 并发已满：等待队列有空位时在原账号排队，队列满时返回可重试错误。
  - **账号读取**：不在候选列表里的绑定账号单独读取，并校验分组归属。
  - **转发层**：粘性命中的软性上游错误（529、5xx、瞬时传输错误、未表明耗尽的 429）不加入排除列表、不计切换、不做临时封禁，在原账号上退避重试 2 次（0.5 秒、1 秒），用尽后返回可重试错误。凭据失败、401 / 403、代理不可用（新增 `AccountUnavailable`）、额度耗尽的 429 照常换号。
- [x] 5.2 可重试错误：Anthropic 协议入口返回 529 `overloaded_error`（message 为 `Overloaded`），带 `x-should-retry: true` 与 `retry-after`；上游给了 retry-after 时沿用上游的值。与原计划不同：只有 `/v1/messages` 声明了 `WithClaudeStickyHold`；OpenAI 兼容入口（chat completions / responses）仍保持原有换号行为，没有实现「503 + Retry-After」。
- [x] 5.3 迁移水位线与签名剥离：
  - **记录**：对话从绑定账号换到新账号时，记录 `claude:session:{新账号}:{K}:migrated`，内容为 `{from_account_id, message_count, at}`，TTL 1 小时，读取时续期。
  - **剥离**：此后在新账号上的请求，按路径精确删除 `messages[0:count)` 中 assistant 消息的 thinking / redacted_thinking，删空的消息换成占位文本；其余字节原样保留，不重新序列化。
  - **工具循环例外**：最后一条 assistant 消息带 tool_use 和 thinking、且位于水位线之前时，这一个请求改走 `FilterThinkingBlocksForRetry`。
  - **历史被改写**：消息条数少于水位线时，视为客户端改写或压缩了历史，删除水位线。
- [x] 5.4 独立开关：系统设置「Claude 对话额度未耗尽不换号」（`claude_sticky_hold_enabled`，默认开启），关闭即恢复原有换号行为（水位线与剥离也一并停用）；另有「短时停调的不换号上限」（`claude_sticky_hold_max_wait_minutes`，默认 10，可填 1–120）。

## 6. P6 节奏与后台刷新

- [x] 6.1 UMQ 按会话加锁：
  - **作用域**：`UserMsgQueueScope{AccountID, Session}`，会话取客户端 metadata.user_id 的 session_id，没有时取 `X-Claude-Code-Session-Id`（≤ 128 字符），取 SHA256 前 12 字节作摘要。同一账号、同一身份代次下它与上游会话一一对应。
  - **退回账号级**：单会话模式、请求不带会话、配置 `gateway.user_message_queue.scope: account` 时按账号加锁（新增配置项，默认 `session`，用于回退旧行为）。
  - **键名**：会话级为 `umq:{账号}:s:{摘要}:lock|last`；账号级沿用 `umq:{账号}:lock|last`。锁索引 member 为 `账号:摘要`，后台清理兼容旧的纯账号 member；格式非法的 member 直接移除，键名只允许小写 hex 摘要。
  - **间隔**：上次完成时间按会话记录，最小间隔的长度仍按账号整体 RPM 计算。软性限速（throttle）模式只看账号 RPM，不变。
- [x] 6.2 后台刷新改为 D7 的三类账号策略：
  - **判定**：Claude 刷新器实现 `NeedsBackgroundRefresh`，候选筛选与 `OAuthRefreshAPI` 锁内二次检查用同一判定（后台执行器被包装，否则保活刷新会在二次检查时被跳过）；请求路径仍用 `NeedsRefresh`。
  - **第 1 类**：「最近 24 小时有成功请求」以 `last_used_at` 为准（只在计费成功时更新）。
  - **第 2 / 3 类**：refresh token 进入最后 3 天且未确认期限固定时做一次保活。任何一次刷新（后台、请求路径）只要发生在最后 3 天、刷新后期限没有变晚，就在凭据里记下 `refresh_token_expiry_fixed_at`（等于当时的期限），此后不再保活；重新授权或期限顺延后该记录与新期限不相等，自动失效。已过期的 refresh token 不保活。
  - **与原计划不同**：第 3 类只停止保活，活跃账号的 access token 仍按第 1 类和请求路径刷新，否则期限固定的账号会提前 3 天停止服务。
  - **请求路径补齐**：带 refresh token 的老 setup-token 账号原先只靠后台刷新，请求路径直接读库里的 token；现在与 OAuth 一样经 `ClaudeTokenProvider` 按 5 分钟窗口刷新，token 缓存失效也覆盖 setup-token。没有 refresh token 的 setup-token 仍直接读凭据。
  - **主动用量查询**：单账号「查询用量」原先直接用库里的 token，闲置账号不再后台刷新后会过期误报「需重新授权」，改为经 token provider 取 token（失败时回退凭据）。账号列表的用量走被动采样，不受影响。
  - **账号列表**：接口返回 `reauth_notice{expires_at, days_left, expired}`，仅在 refresh token 已过期，或期限固定且不足 3 天时返回；状态列显示「N 天后需重新授权」（琥珀色）或「需重新授权」（红色），悬停显示到期时间。
