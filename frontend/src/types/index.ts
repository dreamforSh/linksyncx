/**
 * Core Type Definitions for Sub2API Frontend
 */

// ==================== Common Types ====================

export interface SelectOption {
  value: string | number | boolean | null
  label: string
  [key: string]: any // Support extra properties for custom templates
}

export interface BasePaginationResponse<T> {
  items: T[]
  total: number
  page: number
  page_size: number
  pages: number
}

export interface FetchOptions {
  signal?: AbortSignal
}

// ==================== Notification Types ====================

/** Notification email entry with enable/disable and verification state.
 *  email="" is a placeholder for the primary email (user's registration email or admin email). */
export interface NotifyEmailEntry {
  email: string
  disabled: boolean
  verified: boolean
}

// ==================== User & Auth Types ====================

export type UserAuthProvider = 'email' | 'linuxdo' | 'oidc' | 'wechat' | 'github' | 'google' | 'dingtalk'

export interface UserAuthBindingStatus {
  bound?: boolean
  bound_count?: number
  provider?: UserAuthProvider | string
  provider_key?: string | null
  provider_subject?: string | null
  issuer?: string | null
  label?: string | null
  provider_label?: string | null
  display_name?: string | null
  subject_hint?: string | null
  verified_at?: string | null
  bind_start_path?: string | null
  can_bind?: boolean
  can_unbind?: boolean
  note_key?: string | null
  note?: string | null
  metadata?: Record<string, unknown>
}

export interface UserProfileSourceContext {
  provider?: UserAuthProvider | string
  source?: string | null
  label?: string | null
  provider_label?: string | null
}

export interface User {
  id: number
  username: string
  email: string
  avatar_url?: string | null
  avatar_source?: string | UserProfileSourceContext | null
  username_source?: string | UserProfileSourceContext | null
  display_name_source?: string | UserProfileSourceContext | null
  nickname_source?: string | UserProfileSourceContext | null
  profile_sources?: {
    avatar?: string | UserProfileSourceContext | null
    username?: string | UserProfileSourceContext | null
    display_name?: string | UserProfileSourceContext | null
    nickname?: string | UserProfileSourceContext | null
  }
  auth_bindings?: Partial<Record<UserAuthProvider, boolean | UserAuthBindingStatus>>
  identity_bindings?: Partial<Record<UserAuthProvider, boolean | UserAuthBindingStatus>>
  email_bound?: boolean
  linuxdo_bound?: boolean
  oidc_bound?: boolean
  wechat_bound?: boolean
  role: 'admin' | 'group_manager' | 'user' // User role for authorization
  balance: number // User balance for API usage
  frozen_balance?: number // Balance currently held by async batch jobs
  concurrency: number // Allowed concurrent requests
  rpm_limit?: number // User-level RPM cap (0 = unlimited); effective as fallback when group has no rpm_limit
  status: 'active' | 'disabled' // Account status
  allowed_groups: number[] | null // Allowed group IDs (null = all non-exclusive groups)
  balance_notify_enabled: boolean
  balance_notify_threshold: number | null
  balance_notify_extra_emails: NotifyEmailEntry[]
  subscriptions?: UserSubscription[] // User's active subscriptions
  last_active_at?: string | null
  created_at: string
  updated_at: string
  deleted_at?: string | null
}

export interface AdminUser extends User {
  // 管理员备注（普通用户接口不返回）
  notes: string
  // 当前可用的渠道赠送余额合计（列表接口返回；没有赠送余额时省略）
  bonus_balance?: number
  last_used_at?: string | null
  // 用户专属分组倍率配置 (group_id -> rate_multiplier)
  group_rates?: Record<number, number>
  // 为 true 时该用户仅可使用 allowed_groups 中列出的公开分组。
  // 管理侧权限开关，普通用户接口不返回。
  restrict_public_groups?: boolean
  // 当前并发数（仅管理员列表接口返回）
  current_concurrency?: number
}

export interface LoginRequest {
  email: string
  password: string
  turnstile_token?: string
  tencent_captcha_ticket?: string
  tencent_captcha_randstr?: string
}

export interface TencentCaptchaRequestProof {
  tencent_captcha_ticket: string
  tencent_captcha_randstr: string
}

// 动作触发式验证码（OAuth 启动、passkey 等入口）的请求凭据：
// 腾讯填 tencent_captcha_*，阿里云的 captchaVerifyParam 复用 turnstile_token 字段
export interface ActionCaptchaRequestProof extends Partial<TencentCaptchaRequestProof> {
  turnstile_token?: string
}

export interface RegisterRequest {
  email: string
  password: string
  verify_code?: string
  turnstile_token?: string
  tencent_captcha_ticket?: string
  tencent_captcha_randstr?: string
  promo_code?: string
  invitation_code?: string
  aff_code?: string
}

export interface AffiliateInvitee {
  user_id: number
  email: string
  username: string
  created_at?: string
  total_rebate: number
}

export interface UserAffiliateDetail {
  user_id: number
  aff_code: string
  inviter_id?: number | null
  aff_count: number
  aff_quota: number
  aff_frozen_quota: number
  aff_history_quota: number
  /** 当前用户作为邀请人时实际生效的返利比例（专属覆盖全局）。0-100。 */
  effective_rebate_rate_percent: number
  invitees: AffiliateInvitee[]
}

export interface AffiliateTransferResponse {
  transferred_quota: number
  balance: number
}

export interface SendVerifyCodeRequest {
  email: string
  turnstile_token?: string
  tencent_captcha_ticket?: string
  tencent_captcha_randstr?: string
  pending_auth_token?: string
  pending_oauth_token?: string
}

export interface SendVerifyCodeResponse {
  message: string
  countdown: number
}

export interface CustomMenuItem {
  id: string
  label: string
  icon_svg: string
  url: string
  page_slug?: string
  hide_open_button?: boolean
  visibility: 'user' | 'admin'
  sort_order: number
}

export interface CustomEndpoint {
  name: string
  endpoint: string
  description: string
}

export interface LoginAgreementDocument {
  id: string
  title: string
  content_md: string
}

export interface PublicSettings {
  registration_enabled: boolean
  email_verify_enabled: boolean
  force_email_on_third_party_signup: boolean
  registration_email_suffix_whitelist: string[]
  registration_email_domain_quota_enabled?: boolean
  promo_code_enabled: boolean
  password_reset_enabled: boolean
  invitation_code_enabled: boolean
  login_agreement_enabled?: boolean
  login_agreement_mode?: 'modal' | 'checkbox' | string
  login_agreement_updated_at?: string
  login_agreement_revision?: string
  login_agreement_documents?: LoginAgreementDocument[]
  turnstile_enabled: boolean
  tencent_captcha_enabled?: boolean
  tencent_captcha_app_id?: string
  tencent_captcha_region?: string
  passkey_enabled?: boolean
  turnstile_site_key: string
  aliyun_captcha_enabled?: boolean
  aliyun_captcha_scene_id?: string
  aliyun_captcha_prefix?: string
  aliyun_captcha_region?: string
  site_name: string
  site_logo: string
  site_subtitle: string
  api_base_url: string
  contact_info: string
  doc_url: string
  home_content: string
  compact_home_enabled: boolean
  hide_ccs_import_button: boolean
  payment_enabled: boolean
  risk_control_enabled: boolean
  table_default_page_size: number
  table_page_size_options: number[]
  custom_menu_items: CustomMenuItem[]
  custom_endpoints: CustomEndpoint[]
  linuxdo_oauth_enabled: boolean
  dingtalk_oauth_enabled?: boolean
  wechat_oauth_enabled: boolean
  wechat_oauth_open_enabled?: boolean
  wechat_oauth_mp_enabled?: boolean
  wechat_oauth_mobile_enabled?: boolean
  oidc_oauth_enabled: boolean
  oidc_oauth_provider_name: string
  github_oauth_enabled: boolean
  google_oauth_enabled: boolean
  backend_mode_enabled: boolean
  version: string
  // 服务器全局时区（IANA 名称与当前 UTC 偏移），高峰时段等服务端本地时间窗口的展示标注用；
  // 可选：注入的 __APP_CONFIG__ 旧缓存可能缺失
  server_timezone?: string
  server_utc_offset?: string
  balance_low_notify_enabled: boolean
  account_quota_notify_enabled: boolean
  balance_low_notify_threshold: number
  channel_monitor_enabled: boolean
  /** Exclusive mode: v1 active probes or v2 passive aggregation. Default v2. */
  channel_monitor_mode?: 'v1' | 'v2'
  channel_monitor_default_interval_seconds: number
  /** When true, user monitor hides RPM/TPM so scale cannot be reverse-estimated. */
  channel_monitor_hide_throughput?: boolean
  /** When true, user monitor shows account quota/balance snapshots (default off). */
  channel_monitor_show_quota?: boolean
  /** When true, user monitor hides the user ranking tab and /users payload. */
  channel_monitor_hide_user_ranking?: boolean
  available_channels_enabled: boolean
  /** When false, the whole user-facing subscription surface is hidden. Default true. */
  subscription_enabled: boolean
  /** Mirrors payment config BALANCE_PAYMENT_DISABLED; true = balance top-up closed (subscription-only site). */
  payment_balance_disabled: boolean
  model_plaza_enabled: boolean
  model_plaza_require_auth: boolean
  plugin_management_enabled: boolean
  service_quota_enabled: boolean
  affiliate_enabled: boolean
  allow_user_view_error_requests?: boolean
  /** True when the deployment configures MCP_PUBLIC_URL; MCP is disabled otherwise. */
  mcp_enabled?: boolean
}

export interface AuthResponse {
  access_token: string
  refresh_token?: string  // New: Refresh Token for token renewal
  expires_in?: number     // New: Access Token expiry time in seconds
  token_type: string
  user: User & { run_mode?: 'standard' | 'simple' }
}

export interface CurrentUserResponse extends User {
  run_mode?: 'standard' | 'simple'
}

// ==================== Announcement Types ====================

export type AnnouncementStatus = 'draft' | 'active' | 'archived'
export type AnnouncementNotifyMode = 'silent' | 'popup'

export type AnnouncementConditionType = 'subscription' | 'balance'

export type AnnouncementOperator = 'in' | 'gt' | 'gte' | 'lt' | 'lte' | 'eq'

export interface AnnouncementCondition {
  type: AnnouncementConditionType
  operator: AnnouncementOperator
  group_ids?: number[]
  value?: number
}

export interface AnnouncementConditionGroup {
  all_of?: AnnouncementCondition[]
}

export interface AnnouncementTargeting {
  any_of?: AnnouncementConditionGroup[]
}

export interface Announcement {
  id: number
  title: string
  content: string
  status: AnnouncementStatus
  notify_mode: AnnouncementNotifyMode
  targeting: AnnouncementTargeting
  starts_at?: string
  ends_at?: string
  created_by?: number
  updated_by?: number
  created_at: string
  updated_at: string
}

export interface UserAnnouncement {
  id: number
  title: string
  content: string
  notify_mode: AnnouncementNotifyMode
  starts_at?: string
  ends_at?: string
  read_at?: string
  created_at: string
  updated_at: string
}

export interface CreateAnnouncementRequest {
  title: string
  content: string
  status?: AnnouncementStatus
  notify_mode?: AnnouncementNotifyMode
  targeting: AnnouncementTargeting
  starts_at?: number
  ends_at?: number
}

export interface UpdateAnnouncementRequest {
  title?: string
  content?: string
  status?: AnnouncementStatus
  notify_mode?: AnnouncementNotifyMode
  targeting?: AnnouncementTargeting
  starts_at?: number
  ends_at?: number
}

export interface AnnouncementUserReadStatus {
  user_id: number
  email: string
  username: string
  balance: number
  eligible: boolean
  read_at?: string
}

// ==================== API Response Types ====================

export interface ApiResponse<T = unknown> {
  code: number
  message: string
  data: T
}

export interface ApiError {
  detail: string
  code?: string
  field?: string
}

export interface PaginatedResponse<T> {
  items: T[]
  total: number
  page: number
  page_size: number
  pages: number
}

// ==================== UI State Types ====================

export type ToastType = 'success' | 'error' | 'info' | 'warning'

export interface Toast {
  id: string
  type: ToastType
  message: string
  title?: string
  duration?: number // in milliseconds, undefined means no auto-dismiss
  startTime?: number // timestamp when toast was created, for progress bar
}

export interface AppState {
  sidebarCollapsed: boolean
  loading: boolean
  toasts: Toast[]
}

// ==================== Validation Types ====================

export interface ValidationError {
  field: string
  message: string
}

// ==================== Table/List Types ====================

export interface SortConfig {
  key: string
  order: 'asc' | 'desc'
}

export interface FilterConfig {
  [key: string]: string | number | boolean | null | undefined
}

export interface PaginationConfig {
  page: number
  page_size: number
}

// ==================== API Key & Group Types ====================

/**
 * 分组平台：具体平台或 composite。具体平台以平台清单（constants/platformCatalog）
 * 为准，后端新登记的平台是 KnownAccountPlatform 之外的字符串。
 */
export type GroupPlatform = AccountPlatform | 'composite'

export type VideoModelPrices = Record<string, Record<string, number>>

export type SubscriptionType = 'standard' | 'subscription'
// 分组类型：channel 渠道分组（公共账号池，可挂渠道）/ managed 管理分组（不挂渠道，组账号独占）
export type GroupKind = 'channel' | 'managed'
// 管理分组分类（仅 managed 使用）
export type GroupCategory = 'enterprise' | 'team'
// 管理分组类型（仅 managed 使用）：quota 额度组（分配余额与 5h / 7d 上限，按用量扣余额）/
// subscription 订阅组（分配账号，只用被分配账号的订阅额度，不扣余额）
export type ManagedGroupType = 'quota' | 'subscription'

export interface OpenAIMessagesDispatchModelConfig {
  opus_mapped_model?: string
  sonnet_mapped_model?: string
  haiku_mapped_model?: string
  exact_model_mappings?: Record<string, string>
}

export type ReasoningEffortMatchType = 'exact' | 'prefix' | 'suffix'

export interface ReasoningEffortMapping {
  from: string
  to: string
  match_type?: ReasoningEffortMatchType
  model?: string
}

/** 分组名称与描述在某个语言下的译文；字段为空表示沿用分组自身的 name/description。 */
export interface GroupLocaleText {
  name?: string
  description?: string
}

/** 以语言代码（en、zh…）为键的分组文案译文。 */
export type GroupI18n = Record<string, GroupLocaleText>

// 用户侧接口返回的 name / description 已由后端按请求语言（Accept-Language）选好
export interface Group {
  id: number
  name: string
  description: string | null
  platform: GroupPlatform
  rate_multiplier: number
  rpm_limit?: number // Group-level RPM cap (0 = unlimited); overrides user-level rpm_limit when set
  max_reasoning_effort?: string // Anthropic/OpenAI reasoning ceiling; empty means unlimited
  max_reasoning_effort_over_limit?: string // downgrade (default) or deny when over the ceiling
  reasoning_effort_mappings?: ReasoningEffortMapping[]
  is_exclusive: boolean
  status: 'active' | 'inactive'
  subscription_type: SubscriptionType
  daily_limit_usd: number | null
  weekly_limit_usd: number | null
  monthly_limit_usd: number | null
  long_context_pricing_enabled: boolean
  // 图片生成计费配置
  allow_image_generation: boolean
  allow_batch_image_generation: boolean
  image_count_billing: boolean
  image_rate_independent: boolean
  image_rate_multiplier: number
  batch_image_discount_multiplier: number
  batch_image_hold_multiplier: number
  image_price_1k: number | null
  image_price_2k: number | null
  image_price_4k: number | null
  video_rate_independent: boolean
  video_rate_multiplier: number
  video_price_480p: number | null
  video_price_720p: number | null
  video_price_1080p: number | null
  // Optional model-family x resolution overrides for Grok video pricing.
  video_model_prices?: VideoModelPrices
  // Codex 网页搜索单次价格（USD/次）；null 表示使用默认价 0.01
  web_search_price_per_call: number | null
  // Grok Voice 显式定价（分组级）
  search_price_per_1k: number | null
  audio_realtime_price_per_min: number | null
  audio_tts_price_per_million_chars: number | null
  audio_stt_price_per_hour: number | null
  // 高峰时段倍率配置
  peak_rate_enabled: boolean
  peak_start: string
  peak_end: string
  peak_rate_multiplier: number
  // Claude Code 客户端限制
  claude_code_only: boolean
  fallback_group_id: number | null
  fallback_group_id_on_invalid_request: number | null
  // OpenAI Messages 调度开关（用户侧需要此字段判断是否展示 Claude Code 教程）
  allow_messages_dispatch?: boolean
  // OpenAI Live 接口开关
  allow_live: boolean
  default_mapped_model?: string
  messages_dispatch_model_config?: OpenAIMessagesDispatchModelConfig
  require_oauth_only: boolean
  require_privacy_set: boolean
  created_at: string
  updated_at: string
}

export interface AdminGroup extends Group {
  // 分组类型与管理分组分类；旧后端缺省视为渠道分组
  kind?: GroupKind
  category?: GroupCategory
  managed_type?: ManagedGroupType
  // 管理端的 name / description 始终是原字段，各语言译文另放在 i18n 里
  i18n?: GroupI18n
  force_openai_fast: boolean
  force_openai_ultrafast: boolean
  free_openai_fast: boolean
  model_pricing: import('@/api/admin/channels').ChannelModelPricing[]
  // 分组利润控制（openai/anthropic/gemini/grok/antigravity 分组可启用；margin/buffer 为小数存储）。
  // 仅管理员可见：与 rate_multiplier 相乘即可反推上游成本上限，不得下放到 Group。
  profit_control_enabled: boolean
  profit_min_margin: number
  profit_safety_buffer: number

  // 模型路由配置（仅管理员可见，内部信息）
  model_routing: Record<string, number[]> | null
  model_routing_enabled: boolean

  // MCP XML 协议注入（仅 antigravity 平台使用）
  mcp_xml_inject: boolean

  // 支持的模型系列（仅 antigravity 平台使用）
  supported_model_scopes?: string[]

  // 分组下账号数量（仅管理员可见）
  account_count?: number
  active_account_count?: number
  rate_limited_account_count?: number

  // OpenAI Messages 调度配置（仅 openai 平台使用）
  default_mapped_model?: string
  messages_dispatch_model_config?: OpenAIMessagesDispatchModelConfig
  model_allowlist?: ModelAllowlist
  codex_models_manifest_config?: CodexModelsManifestConfig

  // 分组排序
  sort_order: number
}

export interface ModelAllowlist {
  enabled: boolean
  models: string[]
}

// 固定账号获取 Codex Model Manifest 配置（仅 openai 分组）
export interface CodexModelsManifestConfig {
  enabled: boolean
  account_ids: number[]
  fallback_to_scheduler: boolean
  // Keep upstream-hidden Codex automatic modes (codex-auto-*) in the manifest.
  keep_hidden_auto_modes?: boolean
}

export type CompositeRouteMatchType = 'exact' | 'prefix'

export type CompositeRouteEndpoint =
  | 'any'
  | 'messages'
  | 'count_tokens'
  | 'responses'
  | 'chat_completions'
  | 'embeddings'
  | 'images'
  | 'gemini'

export type CompositeRouteSource = 'route' | 'account_model' | 'account_pool' | 'detector' | string

export interface CompositeModelRoute {
  id: number
  group_id: number
  public_model: string
  match_type: CompositeRouteMatchType
  target_platform: Exclude<GroupPlatform, 'composite'>
  upstream_model: string
  endpoint: CompositeRouteEndpoint
  priority: number
  enabled: boolean
  notes: string
  created_at?: string
  updated_at?: string
}

export interface CompositeModelRouteInput {
  public_model: string
  match_type: CompositeRouteMatchType
  target_platform: Exclude<GroupPlatform, 'composite'>
  upstream_model?: string
  endpoint: CompositeRouteEndpoint
  priority?: number
  enabled?: boolean
  notes?: string
}

export interface CompositeRoutePreviewRequest {
  model: string
  endpoint: CompositeRouteEndpoint
}

export interface CompositeRouteDecision {
  matched: boolean
  source: CompositeRouteSource
  group_id: number
  public_model: string
  target_platform: Exclude<GroupPlatform, 'composite'> | ''
  upstream_model: string
  candidate_platforms?: Array<Exclude<GroupPlatform, 'composite'>>
  endpoint: CompositeRouteEndpoint
  route?: CompositeModelRoute
  reason?: string
}

export interface ApiKey {
  id: number
  user_id: number
  key: string
  name: string
  group_id: number | null
  status: 'active' | 'inactive' | 'quota_exhausted' | 'expired'
  ip_whitelist: string[]
  ip_blacklist: string[]
  last_used_at: string | null
  last_used_ip: string | null
  quota: number // Quota limit in USD (0 = unlimited)
  quota_used: number // Used quota amount in USD
  expires_at: string | null // Expiration time (null = never expires)
  created_at: string
  updated_at: string
  current_concurrency: number
  group?: Group
  rate_limit_5h: number
  rate_limit_1d: number
  rate_limit_7d: number
  usage_5h: number
  usage_1d: number
  usage_7d: number
  window_5h_start: string | null
  window_1d_start: string | null
  window_7d_start: string | null
  reset_5h_at: string | null
  reset_1d_at: string | null
  reset_7d_at: string | null
}

export interface CreateApiKeyRequest {
  name: string
  group_id?: number | null
  custom_key?: string // Optional custom API Key
  ip_whitelist?: string[]
  ip_blacklist?: string[]
  quota?: number // Quota limit in USD (0 = unlimited)
  expires_in_days?: number // Days until expiry (null = never expires)
  rate_limit_5h?: number
  rate_limit_1d?: number
  rate_limit_7d?: number
}

export interface UpdateApiKeyRequest {
  name?: string
  group_id?: number | null
  status?: 'active' | 'inactive'
  ip_whitelist?: string[]
  ip_blacklist?: string[]
  quota?: number // Quota limit in USD (null = no change, 0 = unlimited)
  expires_at?: string | null // Expiration time (null = no change)
  reset_quota?: boolean // Reset quota_used to 0
  rate_limit_5h?: number
  rate_limit_1d?: number
  rate_limit_7d?: number
  reset_rate_limit_usage?: boolean
}

export interface CreateGroupRequest {
  name: string
  description?: string | null
  i18n?: GroupI18n
  platform?: GroupPlatform
  kind?: GroupKind
  category?: GroupCategory
  managed_type?: ManagedGroupType
  rate_multiplier?: number
  is_exclusive?: boolean
  subscription_type?: SubscriptionType
  daily_limit_usd?: number | null
  weekly_limit_usd?: number | null
  monthly_limit_usd?: number | null
  long_context_pricing_enabled?: boolean
  force_openai_fast?: boolean
  force_openai_ultrafast?: boolean
  free_openai_fast?: boolean
  model_pricing?: import('@/api/admin/channels').ChannelModelPricing[]
  allow_image_generation?: boolean
  allow_batch_image_generation?: boolean
  image_count_billing?: boolean
  image_rate_independent?: boolean
  image_rate_multiplier?: number
  batch_image_discount_multiplier?: number
  batch_image_hold_multiplier?: number
  image_price_1k?: number | null
  image_price_2k?: number | null
  image_price_4k?: number | null
  video_rate_independent?: boolean
  video_rate_multiplier?: number
  video_price_480p?: number | null
  video_price_720p?: number | null
  video_price_1080p?: number | null
  video_model_prices?: VideoModelPrices
  web_search_price_per_call?: number | null
  search_price_per_1k?: number | null
  audio_realtime_price_per_min?: number | null
  audio_tts_price_per_million_chars?: number | null
  audio_stt_price_per_hour?: number | null
  peak_rate_enabled?: boolean
  peak_start?: string
  peak_end?: string
  peak_rate_multiplier?: number
  // 分组利润控制（五个 token 平台；margin/buffer 为小数）
  profit_control_enabled?: boolean
  profit_min_margin?: number
  profit_safety_buffer?: number
  claude_code_only?: boolean
  fallback_group_id?: number | null
  fallback_group_id_on_invalid_request?: number | null
  mcp_xml_inject?: boolean
  supported_model_scopes?: string[]
  model_allowlist?: ModelAllowlist
  codex_models_manifest_config?: CodexModelsManifestConfig
  allow_messages_dispatch?: boolean
  allow_live?: boolean
  default_mapped_model?: string
  messages_dispatch_model_config?: OpenAIMessagesDispatchModelConfig
  model_routing?: Record<string, number[]> | null
  model_routing_enabled?: boolean
  rpm_limit?: number
  max_reasoning_effort?: string
  max_reasoning_effort_over_limit?: string
  reasoning_effort_mappings?: ReasoningEffortMapping[]
  require_oauth_only?: boolean
  require_privacy_set?: boolean
  // 从指定分组复制账号
  copy_accounts_from_group_ids?: number[]
}

export interface UpdateGroupRequest {
  name?: string
  description?: string | null
  i18n?: GroupI18n
  platform?: GroupPlatform
  category?: GroupCategory
  managed_type?: ManagedGroupType
  rate_multiplier?: number
  is_exclusive?: boolean
  status?: 'active' | 'inactive'
  subscription_type?: SubscriptionType
  daily_limit_usd?: number | null
  weekly_limit_usd?: number | null
  monthly_limit_usd?: number | null
  long_context_pricing_enabled?: boolean
  force_openai_fast?: boolean
  force_openai_ultrafast?: boolean
  free_openai_fast?: boolean
  model_pricing?: import('@/api/admin/channels').ChannelModelPricing[]
  allow_image_generation?: boolean
  allow_batch_image_generation?: boolean
  image_count_billing?: boolean
  image_rate_independent?: boolean
  image_rate_multiplier?: number
  batch_image_discount_multiplier?: number
  batch_image_hold_multiplier?: number
  image_price_1k?: number | null
  image_price_2k?: number | null
  image_price_4k?: number | null
  video_rate_independent?: boolean
  video_rate_multiplier?: number
  video_price_480p?: number | null
  video_price_720p?: number | null
  video_price_1080p?: number | null
  video_model_prices?: VideoModelPrices
  web_search_price_per_call?: number | null
  search_price_per_1k?: number | null
  audio_realtime_price_per_min?: number | null
  audio_tts_price_per_million_chars?: number | null
  audio_stt_price_per_hour?: number | null
  peak_rate_enabled?: boolean
  peak_start?: string
  peak_end?: string
  peak_rate_multiplier?: number
  // 分组利润控制（五个 token 平台；margin/buffer 为小数）
  profit_control_enabled?: boolean
  profit_min_margin?: number
  profit_safety_buffer?: number
  claude_code_only?: boolean
  fallback_group_id?: number | null
  fallback_group_id_on_invalid_request?: number | null
  mcp_xml_inject?: boolean
  supported_model_scopes?: string[]
  model_allowlist?: ModelAllowlist
  codex_models_manifest_config?: CodexModelsManifestConfig
  allow_messages_dispatch?: boolean
  allow_live?: boolean
  default_mapped_model?: string
  messages_dispatch_model_config?: OpenAIMessagesDispatchModelConfig
  model_routing?: Record<string, number[]> | null
  model_routing_enabled?: boolean
  rpm_limit?: number
  max_reasoning_effort?: string
  max_reasoning_effort_over_limit?: string
  reasoning_effort_mappings?: ReasoningEffortMapping[]
  require_oauth_only?: boolean
  require_privacy_set?: boolean
  copy_accounts_from_group_ids?: number[]
}

// ==================== Account & Proxy Types ====================

export type PerplexitySource = 'web' | 'scholar' | 'social'

/** Account defaults; request-level body.perplexity values may override these. */
export interface PerplexityRequestOptions {
  sources: PerplexitySource[]
  language: string
  timezone: string
  is_incognito: boolean
  include_sources: boolean
  include_search_progress: boolean
  native_followups: boolean
  strict_parameters: boolean
  keep_system_prompt: boolean
  strip_citations: boolean
  max_query_chars: number
}

export interface PerplexityModelIdentity {
  requested_preference: string
  actual_model?: string
  user_selected_model?: string
  observed_models?: string[]
  status: 'unknown' | 'matched' | 'substituted' | 'mixed'
  conflict: boolean
}

export interface PerplexityModelProbeResult {
  requested_model: string
  preference: string
  mode: string
  status: 'verified' | 'substituted' | 'mixed' | 'unknown' | 'failed' | 'unavailable' | 'stale'
  success: boolean
  verified: boolean
  identity: PerplexityModelIdentity
  error_code?: string
  error_message?: string
  http_status?: number
  duration_ms: number
  observed_at_ms: number
  finished_at: string
  identity_fingerprint: string
  unavailable_until?: string
  last_verified_at?: string
  source: string
  persistence: 'stored' | 'stale' | 'failed' | 'unavailable'
}

/** 前端内置专属界面（图标、配色、表单等）的平台。 */
export type KnownAccountPlatform = 'anthropic' | 'openai' | 'gemini' | 'antigravity' | 'grok' | 'perplexity' | 'codebuddy' | 'kimi' | 'zhipu' | 'deepseek' | 'minimax' | 'opencode_go' | 'typesafe' | 'command_code' | 'cline' | 'ollama_cloud'
/**
 * 账号平台：内置平台，或后端平台清单中新登记的平台（任意字符串）。
 * `string & {}` 保留内置平台的字面量补全。
 */
export type AccountPlatform = KnownAccountPlatform | (string & {})
export type AccountType = 'oauth' | 'setup-token' | 'apikey' | 'upstream' | 'bedrock' | 'service_account'
export type OAuthAddMethod = 'oauth' | 'setup-token'
export type ProxyProtocol = 'http' | 'https' | 'socks5' | 'socks5h'
/** 代理到期回退：none = 保持绑定原代理（请求失败而非直连）；proxy = 改投备用代理。不存在改投直连。 */
export type ProxyFallbackMode = 'none' | 'proxy'
/** manual = 管理员手动维护；clash = Clash 订阅节点物化的托管代理（只读） */
export type ProxySource = 'manual' | 'clash'
/** GET /admin/proxies 的 source 过滤，不传时后端默认 manual */
export type ProxySourceFilter = ProxySource | 'all'

// Claude Model type (returned by /v1/models and account models API)
export interface ClaudeModel {
  id: string
  type: string
  display_name: string
  created_at: string
  perplexity_probe?: PerplexityModelProbeResult
}

export interface Proxy {
  id: number
  name: string
  protocol: ProxyProtocol
  host: string
  port: number
  username: string | null
  password?: string | null
  status: 'active' | 'inactive' | 'expired'
  account_count?: number // Number of accounts using this proxy
  latency_ms?: number
  latency_status?: 'success' | 'failed'
  latency_message?: string
  ip_address?: string
  country?: string
  country_code?: string
  region?: string
  city?: string
  quality_status?: 'healthy' | 'warn' | 'challenge' | 'failed'
  quality_score?: number
  quality_grade?: string
  quality_summary?: string
  quality_checked?: number
  latency_checked_at?: string
  expires_at: string | null
  fallback_mode: ProxyFallbackMode
  backup_proxy_id?: number | null
  expiry_warn_days: number
  created_at: string
  updated_at: string
  /** 后端总会返回；旧数据/测试夹具缺省时按 manual 处理 */
  source?: ProxySource
}

export interface ProxyAccountSummary {
  id: number
  name: string
  platform: AccountPlatform
  type: AccountType
  notes?: string | null
}

export interface ProxyQualityCheckItem {
  target: string
  status: 'pass' | 'warn' | 'fail' | 'challenge'
  http_status?: number
  latency_ms?: number
  message?: string
  cf_ray?: string
}

export interface ProxyQualityCheckResult {
  proxy_id: number
  score: number
  grade: string
  summary: string
  exit_ip?: string
  country?: string
  country_code?: string
  region?: string
  city?: string
  base_latency_ms?: number
  passed_count: number
  warn_count: number
  failed_count: number
  challenge_count: number
  checked_at: number
  items: ProxyQualityCheckItem[]
}

// ==================== Clash Proxy Pool Types ====================
// 订阅节点在后端物化为 source='clash' 的托管代理，账号仍通过 proxy_id 绑定。

export type ClashRefreshStatus = 'never' | 'ok' | 'error' | 'skipped'
export type ClashSubscriptionFormat = '' | 'clash_yaml' | 'base64_yaml' | 'uri_list'
export type ClashNodeStatus = 'active' | 'missing' | 'disabled' | 'invalid'
export type ClashHealthStatus = 'unknown' | 'healthy' | 'unhealthy'
export type ClashExitStatus = 'unknown' | 'ok' | 'stale' | 'changed'
export type ClashPlatform = 'openai' | 'anthropic' | 'gemini' | 'grok' | 'perplexity'
export type ClashPlatformCheckResult = 'pass' | 'warn' | 'fail' | 'challenge'
export type ClashRuntimeMode = 'embedded' | 'external' | 'disabled'
export type ClashExitChangePolicy = 'pause' | 'accept'
/**
 * url = 订阅链接；file = 本地上传的配置文件；links = 粘贴的节点分享链接（ss:// vmess:// 等，可以只有一个节点）。
 * file 与 links 不定时刷新，“刷新”即重新解析已保存的内容。
 */
export type ClashProfileSourceType = 'url' | 'file' | 'links'
/** 节点列表的可见性筛选：默认只列出未隐藏的节点 */
export type ClashNodeVisibility = 'visible' | 'hidden' | 'all'
/** 节点批量操作：隐藏会同时禁用节点，取消隐藏只恢复因隐藏而禁用的节点 */
export type ClashNodeAction = 'enable' | 'disable' | 'hide' | 'unhide'

export interface ClashProfileStats {
  total: number
  active: number
  healthy: number
  unhealthy: number
  missing: number
  invalid: number
  disabled: number
  /** 已隐藏的节点数（不计入 total 及以上各状态）；旧版后端不返回 */
  hidden?: number
  /** 有账号绑定的节点数 */
  bound: number
  /** 使用该订阅节点的账号数（去重，不含影子账号） */
  bound_accounts: number
}

/** 经本服务各节点实际转发的流量（本地采样），与机场上报的 upload/download_bytes 不同 */
export interface ClashProfileTraffic {
  upload_bytes: number
  download_bytes: number
  today_upload_bytes: number
  today_download_bytes: number
}

export interface ClashProfile {
  id: number
  name: string
  /** 旧版后端不返回（视为 url） */
  source_type?: ClashProfileSourceType
  /** 本地文件订阅上传时的文件名与字节数 */
  source_name?: string
  source_size?: number
  /** 订阅链接只以脱敏形式返回（文件订阅为空） */
  url_masked: string
  user_agent: string
  enabled: boolean
  /** 0 = 仅手动刷新 */
  refresh_interval_minutes: number
  include_pattern: string
  exclude_pattern: string
  fetch_proxy_id: number | null
  notes: string
  last_refresh_at: string | null
  last_refresh_status: ClashRefreshStatus
  last_refresh_error: string
  last_format: ClashSubscriptionFormat
  upload_bytes: number
  download_bytes: number
  /** 0 = 订阅未提供流量信息 */
  total_bytes: number
  expire_at: string | null
  node_count: number
  stats: ClashProfileStats
  /** 旧版后端不返回 */
  measured_traffic?: ClashProfileTraffic
  created_at: string
  updated_at: string
}

/**
 * 新建/编辑订阅的请求体。编辑时所有字段可选：url 留空 = 不修改；fetch_proxy_id=0 = 清除；
 * 新建时不传 exclude_pattern = 使用后端默认的信息节点过滤正则。
 * 文件订阅：source_type='file' + content（配置文件原文），编辑时不传 content = 保留已上传的文件；
 * 订阅来源创建后不能更改。
 */
export interface ClashProfileInput {
  name?: string
  source_type?: ClashProfileSourceType
  url?: string
  content?: string
  source_name?: string
  user_agent?: string
  enabled?: boolean
  refresh_interval_minutes?: number
  include_pattern?: string
  exclude_pattern?: string
  fetch_proxy_id?: number
  notes?: string
}

export interface ClashSkippedNode {
  name: string
  reason: string
}

export interface ClashRefreshResult {
  profile_id: number
  /** skipped = 节点数骤降保护生效，可带 force 重试 */
  status: Exclude<ClashRefreshStatus, 'never'>
  error?: string
  format?: ClashSubscriptionFormat
  parsed: number
  filtered: number
  private: number
  inserted: number
  updated: number
  missing: number
  skipped?: ClashSkippedNode[]
}

export interface ClashCreateProfileResult {
  profile: ClashProfile
  /** 订阅启用时创建后会同步拉取一次 */
  refresh: ClashRefreshResult | null
}

export interface ClashUserInfo {
  upload: number
  download: number
  total: number
  expire: string | null
}

export interface ClashPreviewNode {
  name: string
  type: string
  server: string
  port: number
  /** 被包含/排除正则过滤掉 */
  excluded: boolean
}

export interface ClashPreviewResult {
  format: ClashSubscriptionFormat
  node_count: number
  usable: number
  nodes: ClashPreviewNode[]
  skipped?: ClashSkippedNode[]
  user_info?: ClashUserInfo
}

export interface ClashBoundAccount {
  id: number
  name: string
  platform: string
  is_shadow: boolean
  /** 该账号经此节点的已归属流量（仅节点列表下发；无数据时省略） */
  traffic?: ClashAccountTraffic
}

/** 账号经某节点的流量：账号用自己的监听器用户名出站，按连接归属。 */
export interface ClashAccountTraffic {
  upload_bytes: number
  download_bytes: number
  today_upload_bytes: number
  today_download_bytes: number
  /** 近 7 天（与节点趋势窗口一致） */
  recent_upload_bytes: number
  recent_download_bytes: number
  upload_rate: number
  download_rate: number
  connections: number
}

export interface ClashPlatformChecks {
  checked_at: string | null
  results: Partial<Record<ClashPlatform, ClashPlatformCheckResult>>
}

export interface ClashTrafficDay {
  /** YYYY-MM-DD（服务端时区） */
  date: string
  upload_bytes: number
  download_bytes: number
}

/** 按连接采样统计的节点流量（近似值：连接关闭前最后一个采样周期内的流量不计入） */
export interface ClashNodeTraffic {
  upload_bytes: number
  download_bytes: number
  today_upload_bytes: number
  today_download_bytes: number
  /** 近 7 天，旧 → 新，含今天 */
  daily: ClashTrafficDay[]
  updated_at: string | null
  /** 最近一个采样窗口的速率（字节/秒，各实例求和） */
  upload_rate: number
  download_rate: number
  connections: number
}

export interface ClashNode {
  id: number
  profile_id: number
  profile_name: string
  name: string
  type: string
  server: string
  server_port: number
  status: ClashNodeStatus
  status_reason: string
  /** 已隐藏：不出现在默认列表与账号代理选择器中，并始终保持禁用；旧版后端不返回 */
  hidden?: boolean
  missing_since: string | null
  listen_port: number
  proxy_id: number
  health_status: ClashHealthStatus
  latency_ms: number | null
  consecutive_failures: number
  last_checked_at: string | null
  last_check_error: string
  exit_ip: string
  exit_country: string
  exit_country_code: string
  exit_region: string
  exit_city: string
  exit_status: ClashExitStatus
  /** exit_status=changed 时的新出口 IP，确认前绑定账号保持暂停 */
  exit_pending_ip: string
  exit_checked_at: string | null
  exit_changed_at: string | null
  platform_checks: ClashPlatformChecks
  available: boolean
  unavailable_reason: string
  accounts: ClashBoundAccount[]
  /** 旧版后端不返回 */
  traffic?: ClashNodeTraffic
  created_at: string
  updated_at: string
}

/** '' = 按订阅、节点 ID */
export type ClashNodeSort = '' | 'name' | 'latency' | 'traffic_today' | 'traffic_total'

export interface ClashNodeListFilters {
  profile_id?: number
  status?: ClashNodeStatus
  health?: ClashHealthStatus
  bound?: boolean
  search?: string
  sort?: ClashNodeSort
  /** 不传 = visible */
  visibility?: ClashNodeVisibility
}

/** 批量操作结果：updated 为实际变更的节点，其余已处于目标状态或不存在 */
export interface ClashNodeActionResult {
  action: ClashNodeAction
  updated: number
  skipped: number
  node_ids: number[]
}

/** 测延迟/探测出口的节点范围：node_ids 或 profile_id */
export interface ClashNodeSelection {
  node_ids?: number[]
  profile_id?: number
}

export interface ClashLatencyResult {
  node_id: number
  success: boolean
  latency_ms?: number
  error?: string
  health_status: ClashHealthStatus
}

export interface ClashExitProbeResult {
  node_id: number
  success: boolean
  exit_ip?: string
  country?: string
  exit_status: ClashExitStatus
  error?: string
}

export interface ClashExitOption {
  proxy_id: number
  node_id: number
  profile_id: number
  profile_name: string
  node_name: string
  type: string
  status: ClashNodeStatus
  health_status: ClashHealthStatus
  latency_ms: number | null
  exit_ip: string
  exit_country: string
  exit_country_code: string
  exit_city: string
  exit_status: ClashExitStatus
  exit_pending_ip: string
  exit_key: string
  available: boolean
  unavailable_reason: string
  /** 同一出口 IP 上的非影子账号（跨节点汇总） */
  occupants: ClashBoundAccount[]
  platform_checks: ClashPlatformChecks
}

export interface ClashExitList {
  max_accounts_per_exit: number
  allow_unprobed_exit_binding: boolean
  exits: ClashExitOption[]
}

export interface ClashInstanceStatus {
  instance_id: string
  mode: string
  ready: boolean
  version: string
  config_hash: string
  listeners: number
  listener_failures: number
  last_applied_at: string | null
  last_error: string
  updated_at: string
}

export interface ClashRuntimeStatus {
  mode: ClashRuntimeMode
  enabled: boolean
  local: ClashInstanceStatus
  instances: ClashInstanceStatus[]
}

export interface ClashPoolSettings {
  max_accounts_per_exit: number
  allow_unprobed_exit_binding: boolean
  pause_automatic_probes: boolean
  health_test_url: string
  health_timeout_ms: number
  bound_check_interval_seconds: number
  unbound_check_interval_seconds: number
  failure_threshold: number
  recovery_threshold: number
  exit_probe_interval_minutes: number
  exit_probe_per_minute: number
  platform_checks_enabled: boolean
  exit_change_policy: ClashExitChangePolicy
  pause_ttl_minutes: number
  missing_retention_days: number
  drop_protection_percent: number
  default_user_agent: string
}

// Gemini credentials structure for OAuth and API Key authentication
export interface GeminiCredentials {
  // API Key authentication
  api_key?: string
  base_url?: string

  // OAuth authentication
  access_token?: string
  refresh_token?: string
  oauth_type?: 'code_assist' | 'google_one' | 'ai_studio' | string
  tier_id?:
    | 'google_one_free'
    | 'google_ai_pro'
    | 'google_ai_ultra'
    | 'gcp_standard'
    | 'gcp_enterprise'
    | 'aistudio_free'
    | 'aistudio_paid'
    | 'LEGACY'
    | 'PRO'
    | 'ULTRA'
    | string
  project_id?: string
  token_type?: string
  scope?: string
  expires_at?: string
  model_mapping?: Record<string, string>
}

export type TempUnschedulableScope = 'account' | 'model'

export interface TempUnschedulableRule {
  error_code: number
  keywords: string[]
  duration_minutes: number
  description: string
  // 作用范围：account 暂停整个账号，model 只冷却本次请求的模型；缺省时 401 按 account、其余按 model 处理。
  scope?: TempUnschedulableScope
}

export interface TempUnschedulableState {
  until_unix: number
  triggered_at_unix: number
  status_code: number
  matched_keyword: string
  scope?: TempUnschedulableScope
  model?: string
  rule_index: number
  error_message: string
  trigger_count?: number
  trigger_threshold?: number
  trigger_window_minutes?: number
}

export interface TempUnschedulableStatus {
  active: boolean
  state?: TempUnschedulableState
}

export interface UpstreamBillingData {
  object: 'sub2api.key_billing'
  schema_version: 1
  billing_scope: 'token'
  group_rate_multiplier: number
  user_rate_multiplier?: number
  resolved_rate_multiplier: number
  peak_rate_enabled: boolean
  peak_start?: string
  peak_end?: string
  peak_rate_multiplier?: number
  applied_peak_multiplier?: number
  effective_rate_multiplier: number
  timezone?: string
  observed_at: string
}

export type UpstreamBillingProbeStatus = 'ok' | 'unsupported' | 'failed'

export interface UpstreamBillingProbeSnapshot {
  status: UpstreamBillingProbeStatus
  data?: UpstreamBillingData
  received_at?: string
  fresh_until?: string
  last_attempt_at: string
  next_probe_at: string
  failure_count?: number
  http_status?: number
  last_error?: string
  // Value this probe wrote into the account rate multiplier; absent when the
  // probe did not sync a rate.
  synced_rate_multiplier?: number
}

export interface UpstreamBillingProbeSettings {
  enabled: boolean
  interval_minutes: number
}

export interface UpstreamBillingProbeResult {
  account_id: number
  snapshot?: UpstreamBillingProbeSnapshot
  error?: string
}

export interface UpstreamBillingRateSnapshotItem {
  account_id: number
  snapshot?: UpstreamBillingProbeSnapshot | null
}

export interface UpstreamBillingRatesResponse {
  items: UpstreamBillingRateSnapshotItem[]
  total: number
  page: number
  page_size: number
}

export type OllamaCloudUsageStatus = 'ok' | 'unauthorized' | 'failed'

export interface OllamaCloudUsageWindow {
  used_percent: number
  reset_at?: string
  reset_text?: string
}

export interface OllamaCloudUsageModel {
  model: string
  window: 'five_hour' | 'seven_day'
  requests: number
}

export interface OllamaCloudUsageData {
  plan?: string
  five_hour?: OllamaCloudUsageWindow
  seven_day?: OllamaCloudUsageWindow
  balance?: string
  models?: OllamaCloudUsageModel[]
}

export interface OllamaCloudUsageSnapshot {
  status: OllamaCloudUsageStatus
  data?: OllamaCloudUsageData
  fetched_at?: string
  last_attempt_at: string
  next_refresh_at: string
  failure_count?: number
  http_status?: number
  last_error?: string
}

export interface OllamaCloudUsageState {
  account_id: number
  eligible: boolean
  /** eligible=false 的原因码（后端 EligibleReason，"" 缺省表示合格）。 */
  eligible_reason?: 'platform_not_eligible' | 'wrong_account_type' | 'unsupported_base_url'
  /** 双额度模式：legacy=5h/7d 滚动窗口，credits=月度美元信用池；非 ollama_cloud 平台缺省。 */
  mode?: 'ollama_legacy' | 'ollama_credits'
  /** credits 模式的月度信用池（USD，credentials.monthly_credit_usd）；未录入时缺省。 */
  monthly_credit_usd?: number
  configured: boolean
  auto_refresh_enabled: boolean
  encryption_key_configured: boolean
  snapshot?: OllamaCloudUsageSnapshot
}

export interface OllamaCloudUsageSettings {
  enabled: boolean
  /** Max wait while model requests keep arriving (minutes). */
  interval_minutes: number
  /** Trailing quiet period after the latest model request (minutes). */
  debounce_minutes: number
}

export type OpenCodeGoUsageStatus = 'ok' | 'unauthorized' | 'failed'

export interface OpenCodeGoUsageWindow {
  status?: string
  percent: number
  resets_at?: string
}

export interface OpenCodeGoUsageData {
  rolling?: OpenCodeGoUsageWindow
  weekly?: OpenCodeGoUsageWindow
  monthly?: OpenCodeGoUsageWindow
}

export interface OpenCodeGoUsageSnapshot {
  status: OpenCodeGoUsageStatus
  data?: OpenCodeGoUsageData
  fetched_at?: string
  last_attempt_at?: string
  next_refresh_at?: string
  failure_count?: number
  http_status?: number
  last_error?: string
}

export interface OpenCodeGoUsageState {
  account_id: number
  eligible: boolean
  auto_refresh_enabled: boolean
  snapshot?: OpenCodeGoUsageSnapshot
}

export interface OpenCodeGoUsageSettings {
  enabled: boolean
  /** Max wait while model requests keep arriving (minutes). */
  interval_minutes: number
  /** Trailing quiet period after the latest model request (minutes). */
  debounce_minutes: number
}

/** Claude 登录凭据（refresh token）的重新授权提示 */
export interface AccountReauthNotice {
  expires_at: string
  days_left: number
  expired: boolean
}

export interface GrokCatalogScope {
  account_id: number
  account_type: string
  endpoint: string
  fingerprint: string
}

export interface GrokCatalogAttempt {
  started_at: string
  finished_at: string
  status: string
  error_code?: string
  scope?: GrokCatalogScope
}

export interface GrokModelDiagnosticItem {
  requested: string
  upstream?: string
  status: string
}

export interface GrokModelDiagnostics {
  state: string
  endpoint?: string
  fetched_at?: string
  expires_at?: string
  models: string[]
  last_attempt?: GrokCatalogAttempt
  mappings: GrokModelDiagnosticItem[]
}

export interface Account {
  id: number
  name: string
  notes?: string | null
  platform: AccountPlatform
  type: AccountType
  // 后端响应里 credentials 已脱敏：access_token / refresh_token / id_token /
  // api_key / session_key / cookie / aws_secret_access_key / aws_session_token /
  // service_account_json / service_account / private_key 不会出现，
  // 改为通过 credentials_status.has_<key> 暴露存在性。
  credentials?: Record<string, unknown>
  credentials_status?: Record<string, boolean>
  ollama_cloud_usage?: OllamaCloudUsageState
  opencode_go_usage?: OpenCodeGoUsageState
  // Extra fields including Codex usage, OpenAI compact capability, and model-level rate limits.
  extra?: (CodexUsageSnapshot & OpenAICompactState & {
    model_rate_limits?: Record<string, { rate_limited_at: string; rate_limit_reset_at: string }>
    antigravity_credits_overages?: Record<string, { activated_at: string; active_until: string }>
    upstream_billing_probe_enabled?: boolean
    upstream_billing_group_sync_enabled?: boolean
    upstream_billing_rate_sync_enabled?: boolean
    upstream_billing_probe?: UpstreamBillingProbeSnapshot
    codex_reset_credit_snapshot?: {
      available_count?: number
      credits?: { expires_at?: string }[]
    }
    codex_credits_snapshot?: {
      credits: { has_credits: boolean; unlimited: boolean; balance: string | null } | null
      fetched_at: number
    }
    codex_referral_snapshot?: import('./openaiReferrals').OpenAIReferralEligibility | null
    auto_reset_credit_enabled?: boolean
    auto_reset_credit_5h_disabled?: boolean
    auto_reset_credit_7d_disabled?: boolean
    auto_reset_credit_5h_threshold?: number
    auto_reset_credit_7d_threshold?: number
    codex_auto_reset_credit_state?: {
      status?: 'checking' | 'available' | 'resetting' | 'success' | 'no_credit' | 'failed'
      trigger_window?: string
      available_count?: number
      checked_at?: string
      last_result_at?: string
      error_code?: string
    }
    claude_subscription?: ClaudeSubscriptionInfo
    claude_reset_snapshot?: ClaudeResetSnapshot
  } & Record<string, unknown>)
  proxy_id: number | null
  proxy_fallback_origin_id?: number | null
  proxy_fallback_origin_name?: string | null
  concurrency: number
  load_factor?: number | null
  current_concurrency?: number // Real-time concurrency count from Redis
  scheduler_score?: {
    base_score: number
    sticky_score?: number
    sticky_score_infinity?: boolean
    sticky_weighted_enabled: boolean
  } | null
  scheduler_scores?: AccountSchedulerGroupScore[] | null
  priority: number
  rate_multiplier?: number // Account billing multiplier (>=0, 0 means free)
  status: 'active' | 'inactive' | 'error'
  error_message: string | null
  last_used_at: string | null
  expires_at: number | null
  auto_pause_on_expired: boolean
  created_at: string
  updated_at: string
  proxy?: Proxy
  group_ids?: number[] // Groups this account belongs to
  groups?: Group[] // Preloaded group objects

  // Rate limit & scheduling fields
  schedulable: boolean
  rate_limited_at: string | null
  rate_limit_reset_at: string | null
  overload_until: string | null
  temp_unschedulable_until: string | null
  temp_unschedulable_reason: string | null

  // Session window fields (5-hour window)
  session_window_start: string | null
  session_window_end: string | null
  session_window_status: 'allowed' | 'allowed_warning' | 'rejected' | null

  // 5h窗口费用控制（仅 Anthropic OAuth/SetupToken 账号有效）
  window_cost_limit?: number | null
  window_cost_sticky_reserve?: number | null

  // 会话数量控制（仅 Anthropic OAuth/SetupToken 账号有效）
  max_sessions?: number | null
  session_idle_timeout_minutes?: number | null

  // RPM 限制（仅 Anthropic OAuth/SetupToken 账号有效）
  base_rpm?: number | null
  rpm_strategy?: string | null
  rpm_sticky_buffer?: number | null
  user_msg_queue_mode?: string | null  // "serialize" | "throttle" | null

  // TLS指纹伪装（仅 Anthropic OAuth/SetupToken 账号有效）
  enable_tls_fingerprint?: boolean | null
  tls_fingerprint_profile_id?: number | null

  // 会话ID伪装（仅 Anthropic OAuth/SetupToken 账号有效）
  // 启用后将在15分钟内固定 metadata.user_id 中的 session ID
  session_id_masking_enabled?: boolean | null

  // 缓存 TTL 强制替换（仅 Anthropic OAuth/SetupToken 账号有效）
  cache_ttl_override_enabled?: boolean | null
  cache_ttl_override_target?: string | null

  // 自定义 Base URL 中继转发（仅 Anthropic OAuth/SetupToken 账号有效）
  custom_base_url_enabled?: boolean | null
  custom_base_url?: string | null

  // API Key 账号配额限制
  quota_limit?: number | null
  quota_used?: number | null
  quota_daily_limit?: number | null
  quota_daily_used?: number | null
  quota_weekly_limit?: number | null
  quota_weekly_used?: number | null

  // 配额固定时间重置配置
  quota_daily_reset_mode?: 'rolling' | 'fixed' | null
  quota_daily_reset_hour?: number | null
  quota_weekly_reset_mode?: 'rolling' | 'fixed' | null
  quota_weekly_reset_day?: number | null
  quota_weekly_reset_hour?: number | null
  quota_reset_timezone?: string | null
  quota_daily_reset_at?: string | null
  quota_weekly_reset_at?: string | null

  // 运行时状态（仅当启用对应限制时返回）
  current_window_cost?: number | null // 当前窗口费用
  active_sessions?: number | null // 当前活跃会话数
  session_budget?: number | null // 生效的会话预算（账号配置、单会话模式或系统默认值）
  current_rpm?: number | null // 当前分钟 RPM 计数
  // Claude 登录凭据（refresh token）已过期，或期限固定且不足 3 天时的「需重新授权」提示
  reauth_notice?: AccountReauthNotice | null

  // 影子账号关系（spark 维度影子）
  parent_account_id?: number | null
  quota_dimension?: string
  // 影子账号回填的母账号信息（仅影子非空）
  parent_email?: string
  parent_plan_type?: string
  parent_privacy_mode?: string
  parent_subscription_expires_at?: string
  parent_chatgpt_account_id?: string

  grok_model_diagnostics?: GrokModelDiagnostics
}

// The admin account list may return this compact shape when lite=1. Detail
// operations still use Account from /admin/accounts/:id.
export type AccountListItem = Omit<Account, 'groups'>

export interface AccountSchedulerGroupScore {
  group_id?: number | null
  group_name?: string
  group_priority?: number | null
  base_score: number
  sticky_score?: number
  sticky_score_infinity?: boolean
  sticky_weighted_enabled: boolean
}

// Account Usage types
export interface WindowStats {
  requests: number
  tokens: number
  cost: number // Account cost (account multiplier)
  standard_cost?: number
  user_cost?: number
  upstream_errors?: number | null // Today stats only; absent when ops monitoring is disabled
}

export interface UsageProgress {
  utilization: number // Percentage (0-100+, 100 = 100%)
  utilization_unknown?: boolean
  resets_at: string | null
  remaining_seconds: number
  window_stats?: WindowStats | null // 窗口期统计（从窗口开始到当前的使用量）
  used_requests?: number
  limit_requests?: number
}

// Antigravity 单个模型的配额信息
export interface AntigravityModelQuota {
  utilization: number // 使用率 0-100
  reset_time: string  // 重置时间 ISO8601
}

// Antigravity 动态配额分组。缺省时前端继续用旧的固定分组。
export interface AntigravityQuotaGroup {
  label: string
  models?: string[]
  remaining_fraction: number
  reset_time?: string
  window?: string
  window_stats?: WindowStats | null
}

export interface GrokQuotaWindow {
  limit?: number | null
  remaining?: number | null
  reset_unix?: number | null
  reset_at?: string | null
}

export interface GrokBillingProductUsage {
  product: string
  usage_percent?: number | null
}

export interface GrokBillingSummary {
  period_type?: string
  usage_percent?: number | null
  period_start?: string
  period_end?: string
  product_usage?: GrokBillingProductUsage[]
  monthly_limit_cents?: number | null
  used_cents?: number | null
  included_used_cents?: number | null
  billing_period_start?: string
  billing_period_end?: string
  used_percent?: number | null
  /** Absolute USD money from billing probes */
  prepaid_balance?: number | null
  monthly_limit?: number | null
  monthly_used?: number | null
  on_demand_cap?: number | null
  on_demand_used?: number | null
  top_up_method?: string
  is_unified_billing_user?: boolean
  plan?: string
  status_code?: number
  source?: string
  fetched_at?: string
  updated_at?: string
  weekly_updated_at?: string
  monthly_updated_at?: string
  partial?: boolean
  failed_windows?: string[]
}

/** Per-section timestamps are real last-good snapshots, never live counters. */
export interface PerplexityUsageSection {
  status: 'success' | 'stale' | 'error'
  fetched_at?: string
  attempted_at?: string
  error?: string
}

export type PerplexityUsageSectionName = 'session' | 'credits' | 'rate_limits'

export interface PerplexityUsageInfo {
  snapshot: Partial<Record<PerplexityUsageSectionName, Record<string, unknown>>>
  sections: Partial<Record<PerplexityUsageSectionName, PerplexityUsageSection>>
  fetched_at?: string
  attempted_at?: string
  /** Omitted means unknown; a failed network probe cannot establish validity. */
  session_valid?: boolean
}

export interface AccountUsageInfo {
  perplexity?: PerplexityUsageInfo | null
  source?: 'passive' | 'active'
  updated_at: string | null
  five_hour: UsageProgress | null
  /** Codex 上游明确没有 5h 窗口（Pro 及部分 Plus 账号只有周限额），此时 five_hour 为 null */
  five_hour_window_absent?: boolean
  seven_day: UsageProgress | null
  seven_day_sonnet: UsageProgress | null
  seven_day_fable?: UsageProgress | null
  thirty_day?: UsageProgress | null
  gemini_shared_daily?: UsageProgress | null
  gemini_pro_daily?: UsageProgress | null
  gemini_flash_daily?: UsageProgress | null
  gemini_shared_minute?: UsageProgress | null
  gemini_pro_minute?: UsageProgress | null
  gemini_flash_minute?: UsageProgress | null
  antigravity_quota?: Record<string, AntigravityModelQuota> | null
  // Per-group 5-hour and weekly windows (retrieveUserQuotaSummary); every model of a group shares them.
  antigravity_quota_groups?: AntigravityQuotaGroup[] | null
  grok_request_quota?: GrokQuotaWindow | null
  grok_token_quota?: GrokQuotaWindow | null
  grok_retry_after_seconds?: number | null
  grok_entitlement_status?: string
  grok_quota_snapshot_state?: string
  grok_last_quota_probe_at?: string
  grok_last_headers_seen_at?: string
  grok_last_status_code?: number
  grok_free_token_limit?: number
  grok_local_usage?: WindowStats | null
  grok_local_usage_24h?: WindowStats | null
  grok_local_usage_7d?: WindowStats | null
  grok_local_usage_monthly?: WindowStats | null
  grok_billing?: GrokBillingSummary | null
  subscription_tier?: string
  subscription_tier_raw?: string
  ai_credits?: Array<{
    credit_type?: string
    amount?: number
    minimum_balance?: number
  }> | null
  // Antigravity 403 forbidden 状态
  is_forbidden?: boolean
  forbidden_reason?: string
  forbidden_type?: string   // "validation" | "violation" | "forbidden"
  validation_url?: string   // 验证/申诉链接

  // 状态标记（后端自动推导）
  needs_verify?: boolean    // 需要人工验证（forbidden_type=validation）
  is_banned?: boolean       // 账号被封（forbidden_type=violation）
  needs_reauth?: boolean    // 已确认需要重新授权

  // 机器可读错误码：forbidden / unauthenticated / access_token_expired / rate_limited / network_error
  error_code?: string

  error?: string            // usage 获取失败时的错误信息
}

/** Claude 订阅档位（GET /api/oauth/profile 归一化后写入 extra.claude_subscription）。 */
export interface ClaudeSubscriptionInfo {
  /** free / pro / max / max_5x / max_20x / team / team_standard / team_premium / enterprise，未知组织类型保留原值 */
  plan_type: string
  organization_type?: string
  rate_limit_tier?: string
  seat_tier?: string
  billing_type?: string
  extra_usage_enabled?: boolean
  updated_at: string
}

/** 一张 Claude 免费重置券（不含上游 grant id）。 */
export interface ClaudeResetGrant {
  label?: string
  resets_total: number
  resets_left: number
  starts_at?: string
  ends_at?: string
  /** 能清除的限额：five_hour / seven_day / seven_day_overage_included ... */
  clears: string[]
  paused: boolean
  usable_now: boolean
  /** 只能在它能清除的限额打满时使用 */
  use_requires_limit: boolean
  blocking?: string[]
  /** 上游指定的下一张可领取的券 */
  next: boolean
}

/** 免费重置券（cedar_ember）的状态。 */
export interface ClaudeCedarEmberStatus {
  eligible: boolean
  ineligible_reason?: string
  at_limit: boolean
  exhausted?: string[]
  grants: ClaudeResetGrant[]
  weekly_resets_at?: string
  cooldown_until?: string
  tier?: string
}

/** 每周会话重置（juniper_tide）的状态，只在 5 小时额度用尽时下发。 */
export interface ClaudeJuniperTideStatus {
  eligible: boolean
  ineligible_reason?: string
  in_experiment: boolean
  arm?: string
  available: boolean
  next_available_at?: string
  weekly_resets_at?: string
  resets_per_week?: number
  tier?: string
}

/** Claude 重置状态快照（extra.claude_reset_snapshot）。 */
export interface ClaudeResetSnapshot {
  fetched_at: string
  /** 读取时账号处于 5 小时限额（只有此时才会拿到每周会话重置的状态） */
  at_wall: boolean
  available_count: number
  cedar_ember?: ClaudeCedarEmberStatus | null
  juniper_tide?: ClaudeJuniperTideStatus | null
}

// OpenAI Codex usage snapshot (from response headers)
export interface CodexUsageSnapshot {
  // Legacy fields (kept for backwards compatibility)
  // NOTE: The naming is ambiguous - actual window type is determined by window_minutes value
  codex_primary_used_percent?: number // Usage percentage (check window_minutes for actual window type)
  codex_primary_reset_after_seconds?: number // Seconds until reset
  codex_primary_window_minutes?: number // Window in minutes
  codex_secondary_used_percent?: number // Usage percentage (check window_minutes for actual window type)
  codex_secondary_reset_after_seconds?: number // Seconds until reset
  codex_secondary_window_minutes?: number // Window in minutes
  codex_primary_over_secondary_percent?: number // Overflow ratio

  // Canonical fields (normalized by backend, use these preferentially)
  codex_5h_used_percent?: number // 5-hour window usage percentage
  codex_5h_reset_after_seconds?: number // Seconds until 5h window reset
  codex_5h_reset_at?: string // 5-hour window absolute reset time (RFC3339)
  codex_5h_window_minutes?: number // 5h window in minutes (should be ~300)
  codex_7d_used_percent?: number // 7-day window usage percentage
  codex_7d_reset_after_seconds?: number // Seconds until 7d window reset
  codex_7d_reset_at?: string // 7-day window absolute reset time (RFC3339)
  codex_7d_window_minutes?: number // 7d window in minutes (should be ~10080)
  codex_5h_window_absent?: boolean // Latest snapshot has no 5h window (Pro / some Plus plans)

  codex_usage_updated_at?: string // Last update timestamp
}

export type OpenAICompactMode = 'auto' | 'force_on' | 'force_off'
export type OpenAIResponsesMode = 'auto' | 'force_responses' | 'force_chat_completions'
export type OpenAIEndpointCapability = 'chat_completions' | 'embeddings' | 'seedance'

export interface OpenAICompactState {
  openai_compact_mode?: OpenAICompactMode
  openai_compact_supported?: boolean
  openai_compact_checked_at?: string
  openai_compact_last_status?: number
  openai_compact_last_error?: string
}

export interface OpenAIResponsesState {
  openai_responses_mode?: OpenAIResponsesMode
  openai_responses_supported?: boolean
}

export interface CreateAccountRequest {
  name: string
  notes?: string | null
  platform: AccountPlatform
  type: AccountType
  credentials: Record<string, unknown>
  extra?: Record<string, unknown>
  proxy_id?: number | null
  concurrency?: number
  load_factor?: number | null
  priority?: number
  rate_multiplier?: number // Account billing multiplier (>=0, 0 means free)
  group_ids?: number[]
  expires_at?: number | null
  auto_pause_on_expired?: boolean
  upstream_billing_probe_enabled?: boolean
  upstream_billing_group_sync_enabled?: boolean
  confirm_mixed_channel_risk?: boolean
}

export interface UpdateAccountRequest {
  name?: string
  notes?: string | null
  type?: AccountType
  credentials?: Record<string, unknown>
  extra?: Record<string, unknown>
  proxy_id?: number | null
  concurrency?: number
  load_factor?: number | null
  priority?: number
  rate_multiplier?: number // Account billing multiplier (>=0, 0 means free)
  schedulable?: boolean
  status?: 'active' | 'inactive' | 'error'
  group_ids?: number[]
  expires_at?: number | null
  auto_pause_on_expired?: boolean
  upstream_billing_probe_enabled?: boolean
  upstream_billing_group_sync_enabled?: boolean
  upstream_billing_rate_sync_enabled?: boolean
  confirm_mixed_channel_risk?: boolean
}

export type GrokMediaEligibilityMode = 'auto' | 'enabled' | 'disabled'

export interface GrokMediaEligibilityState {
  account_id: number
  mode: GrokMediaEligibilityMode
  eligible: boolean
  reason: string
}

export interface CheckMixedChannelRequest {
  platform: AccountPlatform
  group_ids: number[]
  account_id?: number
}

export interface MixedChannelWarningDetails {
  group_id: number
  group_name: string
  current_platform: string
  other_platform: string
}

export interface CheckMixedChannelResponse {
  has_risk: boolean
  error?: string
  message?: string
  details?: MixedChannelWarningDetails
}

export interface CreateProxyRequest {
  name: string
  protocol: ProxyProtocol
  host: string
  port: number
  username?: string | null
  password?: string | null
  expires_at?: number | null   // unix 秒；null/0 = 永不过期
  fallback_mode?: ProxyFallbackMode
  backup_proxy_id?: number | null
  expiry_warn_days?: number
}

export interface UpdateProxyRequest {
  name?: string
  protocol?: ProxyProtocol
  host?: string
  port?: number
  username?: string | null
  password?: string | null
  status?: 'active' | 'inactive'
  expires_at?: number | null   // unix 秒；null/0 = 永不过期
  fallback_mode?: ProxyFallbackMode
  backup_proxy_id?: number | null
  expiry_warn_days?: number
}

export interface AdminDataPayload {
  type?: string
  version?: number
  exported_at: string
  proxies: AdminDataProxy[]
  accounts: AdminDataAccount[]
  // 导出时被排除的 spark 影子账号数量(影子不持凭据、其调度配置不在备份范围)。
  skipped_shadows?: number
  // 绑定 Clash 出口的账号数:托管代理只在本实例有意义,不随备份导出,导入后需重新指定出口。
  skipped_clash_bindings?: number
}

export interface AdminDataProxy {
  proxy_key: string
  name: string
  protocol: ProxyProtocol
  host: string
  port: number
  username?: string | null
  password?: string | null
  status: 'active' | 'inactive'
}

export interface AdminDataAccount {
  name: string
  notes?: string | null
  platform: AccountPlatform
  type: AccountType
  credentials: Record<string, unknown>
  extra?: Record<string, unknown>
  proxy_key?: string | null
  concurrency: number
  priority: number
  rate_multiplier?: number | null
  expires_at?: number | null
  auto_pause_on_expired?: boolean
  // 导出时绑定的 Clash 出口名称;导入时账号以暂停状态创建,避免无代理直连。
  clash_exit_hint?: string | null
}

export interface AdminDataImportError {
  kind: 'proxy' | 'account'
  name?: string
  proxy_key?: string
  message: string
}

export interface AdminDataImportResult {
  proxy_created: number
  proxy_reused: number
  proxy_failed: number
  account_created: number
  account_failed: number
  // 原绑定 Clash 出口、以暂停状态导入的账号数(需重新指定出口后再启用调度)。
  account_paused_for_clash?: number
  errors?: AdminDataImportError[]
}

export interface CodexSessionImportRequest {
  content?: string
  contents?: string[]
  name?: string
  notes?: string | null
  group_ids?: number[]
  proxy_id?: number | null
  concurrency?: number
  priority?: number
  rate_multiplier?: number
  load_factor?: number | null
  expires_at?: number | null
  auto_pause_on_expired?: boolean
  credential_extras?: Record<string, unknown>
  extra?: Record<string, unknown>
  update_existing?: boolean
  confirm_mixed_channel_risk?: boolean
  /** Give every imported account its own random Codex device (User-Agent) */
  randomize_device_profile?: boolean
}

export interface OpenAICodexPATCreateRequest {
  access_token: string
  name?: string
  notes?: string | null
  group_ids?: number[]
  proxy_id?: number | null
  concurrency?: number
  priority?: number
  rate_multiplier?: number
  load_factor?: number | null
  expires_at?: number | null
  auto_pause_on_expired?: boolean
  credential_extras?: Record<string, unknown>
  extra?: Record<string, unknown>
  confirm_mixed_channel_risk?: boolean
}

export interface CodexSessionImportMessage {
  index: number
  name?: string
  message: string
}

export interface CodexSessionImportItem {
  index: number
  name?: string
  action: 'created' | 'updated' | 'skipped' | 'failed'
  account_id?: number
  message?: string
}

export interface CodexSessionImportResult {
  total: number
  created: number
  updated: number
  skipped: number
  failed: number
  items?: CodexSessionImportItem[]
  warnings?: CodexSessionImportMessage[]
  errors?: CodexSessionImportMessage[]
}

// ==================== Usage & Redeem Types ====================

export type RedeemCodeType = 'balance' | 'concurrency' | 'subscription' | 'invitation' | 'bonus_balance'
export type UsageRequestType = 'unknown' | 'sync' | 'stream' | 'ws_v2' | 'cyber' | 'live'
export type ImageSizeSource = 'output' | 'input' | 'default' | 'legacy'
export type ImageSizeBreakdown = Record<string, number>

export interface UsageLog {
  id: number
  user_id: number
  api_key_id: number
  account_id: number | null
  request_id: string
  model: string
  /** Final response model; only present for user rows when the channel enables expose_response_model. */
  response_model?: string | null
  service_tier?: string | null
  reasoning_effort?: string | null
  inbound_endpoint?: string | null
  upstream_endpoint?: string | null

  group_id: number | null
  subscription_id: number | null

  input_tokens: number
  output_tokens: number
  cache_creation_tokens: number
  cache_read_tokens: number
  raw_input_tokens?: number | null
  raw_output_tokens?: number | null
  raw_cache_creation_tokens?: number | null
  raw_cache_read_tokens?: number | null
  cache_billing_compensation_tokens?: number | null
  cache_billing_compensation_reason?: string | null
  usage_incomplete?: boolean
  cache_creation_5m_tokens: number
  cache_creation_1h_tokens: number
  cache_creation_30m_tokens?: number
  cache_creation_12h_tokens?: number

  input_cost: number
  output_cost: number
  cache_creation_cost: number
  cache_read_cost: number
  total_cost: number
  actual_cost: number
  /** actual_cost 中由渠道赠送余额支付的部分；未使用赠送余额时不返回 */
  bonus_cost?: number
  rate_multiplier: number
  long_context_billing_applied: boolean
  billing_type: number

  request_type?: UsageRequestType
  stream: boolean
  openai_ws_mode?: boolean
  native_compaction_v2: boolean
  duration_ms: number | null
  first_token_ms: number | null

  // 图片生成字段
  image_count: number
  image_size: string | null
  image_input_size: string | null
  image_output_size: string | null
  image_size_source: ImageSizeSource | null
  image_size_breakdown: ImageSizeBreakdown | null
  image_input_tokens: number
  image_input_cost: number
  image_output_tokens: number
  image_output_cost: number

  // User-Agent
  user_agent: string | null
  ip_address?: string | null

  // Cache TTL Override
  cache_ttl_overridden: boolean

  // 计费模式
  billing_mode?: string | null

  created_at: string

  user?: User
  api_key?: ApiKey
  group?: Group
  subscription?: UserSubscription
}

export interface UsageLogAccountSummary {
  id: number
  name: string
}

export interface AdminUsageLog extends UsageLog {
  upstream_model?: string | null
  upstream_reasoning_effort?: string | null
  upstream_response_model?: string | null
  upstream_model_mismatch?: boolean | null
  model_mapping_chain?: string | null
  upstream_request_id?: string | null

  // 账号计费倍率（仅管理员可见）
  account_rate_multiplier?: number | null
  // 自定义定价规则计算的账号统计费用（nil 时使用 total_cost * multiplier）
  account_stats_cost?: number | null

  // 渠道 ID 和计费等级（仅管理员可见）
  channel_id?: number | null
  billing_tier?: string | null

  // 最小账号信息（仅管理员接口返回）
  account?: UsageLogAccountSummary
}

export interface UsageCleanupFilters {
  start_time: string
  end_time: string
  user_id?: number
  api_key_id?: number
  account_id?: number
  group_id?: number
  model?: string | null
  request_type?: UsageRequestType | null
  stream?: boolean | null
  billing_type?: number | null
}

export interface UsageCleanupTask {
  id: number
  status: string
  filters: UsageCleanupFilters
  created_by: number
  deleted_rows: number
  error_message?: string | null
  canceled_by?: number | null
  canceled_at?: string | null
  started_at?: string | null
  finished_at?: string | null
  created_at: string
  updated_at: string
}

export interface RedeemCode {
  id: number
  code: string
  type: RedeemCodeType
  value: number
  status: 'active' | 'used' | 'expired' | 'unused' | 'disabled'
  used_by: number | null
  used_at: string | null
  created_at: string
  expires_at?: string | null
  updated_at?: string
  notes?: string
  group_id?: number | null // 订阅类型专用
  validity_days?: number // 订阅类型专用；bonus_balance 为赠送余额有效天数（0 = 永不过期）
  // 渠道赠送余额（bonus_balance）专用：赠送范围
  bonus_scope_type?: 'channel' | 'group' | 'platform' | ''
  bonus_scope_id?: number
  bonus_platform?: string
  user?: User
  group?: Group // 关联的分组
}

export interface GenerateRedeemCodesRequest {
  count: number
  type: RedeemCodeType
  value: number
  group_id?: number | null // 订阅类型专用
  validity_days?: number // 订阅类型专用；bonus_balance 为赠送余额有效天数（0 = 永不过期）
  expires_at?: string | null
  expires_in_days?: number
  // 渠道赠送余额（bonus_balance）专用
  bonus_scope_type?: 'channel' | 'group' | 'platform'
  bonus_scope_id?: number
  bonus_platform?: string
}

export interface BatchUpdateRedeemCodeFields {
  status?: 'unused' | 'disabled'
  expires_at?: string | null
  notes?: string
  group_id?: number | null
}

export interface BatchUpdateRedeemCodesRequest {
  ids: number[]
  fields: BatchUpdateRedeemCodeFields
}

export interface RedeemCodeRequest {
  code: string
}

// ==================== Dashboard & Statistics ====================

export interface DashboardStats {
  // 用户统计
  total_users: number
  today_new_users: number // 今日新增用户数
  active_users: number // 今日有请求的用户数
  hourly_active_users: number // 当前小时活跃用户数（UTC）
  stats_updated_at: string // 统计更新时间（UTC RFC3339）
  stats_stale: boolean // 统计是否过期

  // API Key 统计
  total_api_keys: number
  active_api_keys: number // 状态为 active 的 API Key 数

  // 账户统计
  total_accounts: number
  normal_accounts: number // 正常账户数
  error_accounts: number // 异常账户数
  ratelimit_accounts: number // 限流账户数
  overload_accounts: number // 过载账户数

  // 累计 Token 使用统计
  total_requests: number
  total_input_tokens: number
  total_output_tokens: number
  total_cache_creation_tokens: number
  total_cache_read_tokens: number
  total_tokens: number
  total_cost: number // 累计标准计费
  total_actual_cost: number // 累计实际扣除
  total_account_cost: number // 累计账号成本

  // 今日 Token 使用统计
  today_requests: number
  today_input_tokens: number
  today_output_tokens: number
  today_cache_creation_tokens: number
  today_cache_read_tokens: number
  today_tokens: number
  today_cost: number // 今日标准计费
  today_actual_cost: number // 今日实际扣除
  today_account_cost: number // 今日账号成本

  // 系统运行统计
  average_duration_ms: number // 平均响应时间
  uptime: number // 系统运行时间(秒)

  // 性能指标
  rpm: number // 近5分钟平均每分钟请求数
  tpm: number // 近5分钟平均每分钟Token数
}

/** Only complete observed upstream snapshots contribute; absent fields mean unknown. */
export interface RawUsageStats {
  raw_input_tokens?: number | null
  raw_output_tokens?: number | null
  raw_cache_creation_tokens?: number | null
  raw_cache_read_tokens?: number | null
  raw_usage_known_requests?: number
  raw_usage_unknown_requests?: number
}

export interface UsageStatsResponse extends RawUsageStats {
  period?: string
  total_requests: number
  total_input_tokens: number
  total_output_tokens: number
  total_cache_tokens: number
  total_cache_read_tokens: number
  total_cache_creation_tokens: number
  total_tokens: number
  total_cost: number // 标准计费
  total_actual_cost: number // 实际扣除
  average_duration_ms: number
  models?: Record<string, number>
  endpoints?: EndpointStat[]
  upstream_endpoints?: EndpointStat[]
  endpoint_paths?: EndpointStat[]
}

// ==================== Trend & Chart Types ====================

export interface TrendDataPoint extends RawUsageStats {
  date: string
  requests: number
  input_tokens: number
  output_tokens: number
  cache_creation_tokens: number
  cache_read_tokens: number
  total_tokens: number
  cost: number // 标准计费
  actual_cost: number // 实际扣除
}

export interface ModelStat extends RawUsageStats {
  model: string
  requests: number
  input_tokens: number
  output_tokens: number
  cache_creation_tokens: number
  cache_read_tokens: number
  total_tokens: number
  cost: number // 标准计费
  actual_cost: number // 实际扣除
  account_cost?: number // 账号成本（仅管理员接口返回）
}

export interface EndpointStat {
  endpoint: string
  requests: number
  total_tokens: number
  cost: number // 标准计费
  actual_cost: number // 实际扣除
  account_cost?: number // 账号成本（仅管理员接口返回）
}

export interface GroupStat {
  group_id: number
  group_name: string
  requests: number
  total_tokens: number
  cost: number // 标准计费
  actual_cost: number // 实际扣除
  account_cost?: number // 账号成本（仅管理员接口返回）
}

export interface UserBreakdownItem extends RawUsageStats {
  user_id: number
  email: string
  requests: number
  input_tokens: number
  output_tokens: number
  cache_tokens: number
  total_tokens: number
  cost: number
  actual_cost: number
  account_cost: number
  cache_creation_tokens?: number
  cache_read_tokens?: number
}

/** 管理端营收/成本趋势点：account_cost 是上游账号成本，仅管理端接口返回 */
export interface CostTrendPoint {
  date: string
  requests: number
  cost: number // 标准计费
  actual_cost: number // 实际扣除（营收）
  account_cost: number // 账号成本
}

export interface UserUsageTrendPoint {
  date: string
  user_id: number
  email: string
  username: string
  requests: number
  tokens: number
  cost: number // 标准计费
  actual_cost: number // 实际扣除
}

export interface UserSpendingRankingItem {
  user_id: number
  email: string
  username: string
  actual_cost: number
  requests: number
  tokens: number
}

export interface UserSpendingRankingResponse {
  ranking: UserSpendingRankingItem[]
  total_actual_cost: number
  total_requests: number
  total_tokens: number
  start_date: string
  end_date: string
}

export interface ApiKeyUsageTrendPoint {
  date: string
  api_key_id: number
  key_name: string
  requests: number
  tokens: number
}

// ==================== Admin User Management ====================

export interface UpdateUserRequest {
  email?: string
  password?: string
  username?: string
  notes?: string
  role?: 'admin' | 'group_manager' | 'user'
  balance?: number
  concurrency?: number
  rpm_limit?: number
  status?: 'active' | 'disabled'
  allowed_groups?: number[] | null
  restrict_public_groups?: boolean
  // 用户专属分组倍率配置 (group_id -> rate_multiplier | null)
  // null 表示删除该分组的专属倍率
  group_rates?: Record<number, number | null>
}

export interface ChangePasswordRequest {
  old_password: string
  new_password: string
}

// ==================== User Subscription Types ====================

export interface UserSubscription {
  id: number
  user_id: number
  group_id: number
  status: 'active' | 'expired' | 'revoked' | 'suspended'
  starts_at: string
  daily_usage_usd: number
  weekly_usage_usd: number
  monthly_usage_usd: number
  daily_window_start: string | null
  weekly_window_start: string | null
  monthly_window_start: string | null
  created_at: string
  updated_at: string
  revoked_at?: string | null
  expires_at: string | null
  user?: User
  group?: Group
}

export interface SubscriptionProgress {
  subscription_id: number
  daily: {
    used: number
    limit: number | null
    percentage: number
    reset_in_seconds: number | null
  } | null
  weekly: {
    used: number
    limit: number | null
    percentage: number
    reset_in_seconds: number | null
  } | null
  monthly: {
    used: number
    limit: number | null
    percentage: number
    reset_in_seconds: number | null
  } | null
  expires_at: string | null
  days_remaining: number | null
}

export interface AssignSubscriptionRequest {
  user_id: number
  group_id: number
  validity_days?: number
}

export interface BulkAssignSubscriptionRequest {
  user_ids: number[]
  group_id: number
  validity_days?: number
}

export interface ExtendSubscriptionRequest {
  days: number
}

// ==================== Query Parameters ====================

export interface UserErrorRequest {
  id: number
  created_at: string
  model: string
  inbound_endpoint: string
  status_code: number
  category: string
  platform: string
  message: string
  key_name: string
  key_deleted: boolean
  client_ip?: string
  group_name?: string
  request_type?: number
  stream?: boolean
  user_agent?: string
}

export interface UserErrorRequestDetail extends UserErrorRequest {
  error_body: string
  upstream_status_code?: number
}

export interface UserErrorListParams {
  page?: number
  page_size?: number
  start_date?: string
  end_date?: string
  timezone?: string
  model?: string
  status_code?: number
  category?: string
  api_key_id?: number
  // 服务端排序,列白名单见后端 opsErrorLogsOrderBy(created_at/model/status_code)
  sort_by?: string
  sort_order?: 'asc' | 'desc'
}

export interface UsageQueryParams {
  page?: number
  page_size?: number
  api_key_id?: number
  user_id?: number
  account_id?: number
  group_id?: number
  model?: string
  request_type?: UsageRequestType
  stream?: boolean
  native_compaction_v2?: boolean | null
  billing_type?: number | null
  billing_mode?: string | null
  start_date?: string
  end_date?: string
  timezone?: string
  sort_by?: string
  sort_order?: 'asc' | 'desc'
}

// ==================== Account Usage Statistics ====================

export interface AccountUsageHistory {
  date: string
  label: string
  requests: number
  tokens: number
  cost: number
  actual_cost: number // Account cost (account multiplier)
  user_cost: number // User/API key billed cost (group multiplier)
  upstream_errors?: number | null // Absent when ops monitoring is disabled
}

export interface AccountUsageSummary {
  days: number
  actual_days_used: number
  total_cost: number // Account cost (account multiplier)
  total_user_cost: number
  total_standard_cost: number
  total_requests: number
  total_tokens: number
  avg_daily_cost: number // Account cost
  avg_daily_user_cost: number
  avg_daily_requests: number
  avg_daily_tokens: number
  avg_duration_ms: number
  total_upstream_errors?: number | null // Absent when ops monitoring is disabled
  today_upstream_errors?: number | null
  today: {
    date: string
    cost: number
    user_cost: number
    requests: number
    tokens: number
  } | null
  highest_cost_day: {
    date: string
    label: string
    cost: number
    user_cost: number
    requests: number
  } | null
  highest_request_day: {
    date: string
    label: string
    requests: number
    cost: number
    user_cost: number
  } | null
}

export interface AccountUsageStatsResponse {
  history: AccountUsageHistory[]
  summary: AccountUsageSummary
  models: ModelStat[]
  endpoints: EndpointStat[]
  upstream_endpoints: EndpointStat[]
}

// ==================== User Attribute Types ====================

export type UserAttributeType = 'text' | 'textarea' | 'number' | 'email' | 'url' | 'date' | 'select' | 'multi_select'

export interface UserAttributeOption {
  value: string
  label: string
  [key: string]: unknown
}

export interface UserAttributeValidation {
  min_length?: number
  max_length?: number
  min?: number
  max?: number
  pattern?: string
  message?: string
}

export interface UserAttributeDefinition {
  id: number
  key: string
  name: string
  description: string
  type: UserAttributeType
  options: UserAttributeOption[]
  required: boolean
  validation: UserAttributeValidation
  placeholder: string
  display_order: number
  enabled: boolean
  created_at: string
  updated_at: string
}

export interface UserAttributeValue {
  id: number
  user_id: number
  attribute_id: number
  value: string
  created_at: string
  updated_at: string
}

export interface CreateUserAttributeRequest {
  key: string
  name: string
  description?: string
  type: UserAttributeType
  options?: UserAttributeOption[]
  required?: boolean
  validation?: UserAttributeValidation
  placeholder?: string
  display_order?: number
  enabled?: boolean
}

export interface UpdateUserAttributeRequest {
  key?: string
  name?: string
  description?: string
  type?: UserAttributeType
  options?: UserAttributeOption[]
  required?: boolean
  validation?: UserAttributeValidation
  placeholder?: string
  display_order?: number
  enabled?: boolean
}

export interface UserAttributeValuesMap {
  [attributeId: number]: string
}

// ==================== Promo Code Types ====================

export interface PromoCode {
  id: number
  code: string
  bonus_amount: number
  max_uses: number
  used_count: number
  status: 'active' | 'disabled'
  expires_at: string | null
  notes: string | null
  /** 发放范围：空 / 缺省 = 通用余额 */
  bonus_scope_type?: 'channel' | 'group' | 'platform' | ''
  bonus_scope_id?: number
  bonus_platform?: string
  /** 赠送余额有效天数，0 = 永不过期 */
  bonus_validity_days?: number
  created_at: string
  updated_at: string
}

export interface PromoCodeUsage {
  id: number
  promo_code_id: number
  user_id: number
  bonus_amount: number
  used_at: string
  user?: User
}

export interface CreatePromoCodeRequest {
  code?: string
  bonus_amount: number
  max_uses?: number
  expires_at?: number | null
  notes?: string
  /** 空串 / 省略 = 通用余额 */
  bonus_scope_type?: 'channel' | 'group' | 'platform' | ''
  bonus_scope_id?: number
  bonus_platform?: string
  bonus_validity_days?: number
}

export interface UpdatePromoCodeRequest {
  code?: string
  bonus_amount?: number
  max_uses?: number
  status?: 'active' | 'disabled'
  expires_at?: number | null
  notes?: string
  /** 传入则覆盖；空串表示改回通用余额 */
  bonus_scope_type?: 'channel' | 'group' | 'platform' | ''
  bonus_scope_id?: number
  bonus_platform?: string
  bonus_validity_days?: number
}

// ==================== TOTP (2FA) Types ====================

export interface TotpStatus {
  enabled: boolean
  enabled_at: number | null  // Unix timestamp in seconds
  feature_enabled: boolean
}

export interface TotpSetupRequest {
  email_code?: string
  password?: string
}

export interface TotpSetupResponse {
  secret: string
  qr_code_url: string
  setup_token: string
  countdown: number
}

export interface TotpEnableRequest {
  totp_code: string
  setup_token: string
}

export interface TotpEnableResponse {
  success: boolean
}

export interface TotpDisableRequest {
  email_code?: string
  password?: string
}

export interface TotpVerificationMethod {
  method: 'email' | 'password'
}

export interface TotpLoginResponse {
  requires_2fa: boolean
  temp_token?: string
  user_email_masked?: string
}

export interface TotpLogin2FARequest {
  temp_token: string
  totp_code: string
}

// ==================== Scheduled Test Types ====================

export type ScheduledTestMode = 'default' | 'perplexity_model'

export interface ScheduledTestPlan {
  id: number
  account_id: number
  model_id: string
  test_mode?: ScheduledTestMode
  cron_expression: string
  enabled: boolean
  max_results: number
  auto_recover: boolean
  last_run_at: string | null
  next_run_at: string | null
  created_at: string
  updated_at: string
}

export interface ScheduledTestResult {
  metadata?: { platform?: string; perplexity_probe?: PerplexityModelProbeResult }
  id: number
  plan_id: number
  status: string
  response_text: string
  error_message: string
  latency_ms: number
  started_at: string
  finished_at: string
  created_at: string
}

export interface CreateScheduledTestPlanRequest {
  test_mode?: ScheduledTestMode
  account_id: number
  model_id: string
  cron_expression: string
  enabled?: boolean
  max_results?: number
  auto_recover?: boolean
}

export interface UpdateScheduledTestPlanRequest {
  test_mode?: ScheduledTestMode
  model_id?: string
  cron_expression?: string
  enabled?: boolean
  max_results?: number
  auto_recover?: boolean
}

// Payment types
export type { SubscriptionPlan, PaymentOrder, CheckoutInfoResponse } from './payment'

export type {
  PlatformQuotaItem,
  PlatformQuotaUpdateItem,
  PlatformQuotaPlatform,
  PlatformQuotaWindow,
  PlatformQuotasResponse,
} from '@/api/admin/users'
