/** OpenAI subscription SKU identity and Codex display names. Other providers use their own labels. */
export function normalizePlanType(value?: string | null): string {
  return (value || '').trim().toLowerCase().replace(/[\s_-]+/g, '')
}

/** Canonical comparison key; labels may be shared by distinct SKUs. */
export function openAIPlanTypeKey(value?: string | null): string {
  const key = normalizePlanType(value)
  return key === 'chatgptpro' ? 'pro' : key
}

// Wire names from openai/codex b1e72963, protocol/src/account.rs.
export const openAIPlanTypes = [
  'free', 'go', 'plus', 'prolite', 'pro', 'promax', 'team',
  'self_serve_business_usage_based', 'self_serve_business_prolite', 'business',
  'enterprise', 'ent26', 'enterprise_cbp_usage_based', 'enterprise_cbp_automation',
  'edu', 'edu_plus', 'edu_pro', 'unknown'
] as const

/** Keep Status SKU names distinct from the account families used in analytics. */
export function openAIPlanTypeLabel(value?: string | null, display: 'status' | 'analytics' = 'status'): string {
  switch (openAIPlanTypeKey(value)) {
    case 'free': return 'Free'
    case 'go': return 'Go'
    case 'plus': return 'Plus'
    case 'prolite': return 'Pro 100'
    case 'pro': return 'Pro 200'
    case 'promax': return 'Pro 500'
    case 'team':
    case 'selfservebusinessusagebased': return 'Business'
    case 'business': return display === 'status' ? 'Enterprise' : 'Business'
    case 'selfservebusinessprolite': return display === 'status' ? 'Business Premium' : 'Business'
    case 'enterprisecbpautomation': return display === 'status' ? 'Enterprise (Automation)' : 'Enterprise'
    case 'enterprise':
    case 'ent26':
    case 'enterprisecbpusagebased': return 'Enterprise'
    case 'edu': return display === 'status' ? 'Edu' : 'Education'
    case 'eduplus': return display === 'status' ? 'Edu Plus' : 'Education'
    case 'edupro': return display === 'status' ? 'Edu Pro' : 'Education'
    case 'unknown': return display === 'status' ? 'Unknown' : 'Account'
    default: return ''
  }
}

/**
 * CodeBuddy / WorkBuddy 订阅挡位 → 展示标签。挡位来自凭证里的 account_type
 * （后端 codebuddy.Credentials.AccountType：personal / ultimate / exclusive / ...，
 * 其中 exclusive 即「专属/私有」）。未知挡位返回空串，由调用方回退为原始值。
 */
export function codeBuddyPlanTypeLabel(value?: string | null): string {
  switch (normalizePlanType(value)) {
    case 'personal':
      return 'Personal'
    case 'ultimate':
      return 'Ultimate'
    case 'exclusive':
      return 'Exclusive'
    case 'enterprise':
      return 'Enterprise'
    case 'free':
      return 'Free'
    default:
      return ''
  }
}

/**
 * Claude 订阅档位 → 展示标签（后端 extra.claude_subscription.plan_type）；未知档位返回空串。
 * Max 的倍率来自 rate_limit_tier（default_claude_max_5x / default_claude_max_20x）；
 * Team 席位同样由 rate_limit_tier 决定：`team_premium` 高级席、`team_standard` 标准席，
 * 无 tier 时只有 `team`。
 */
export function claudePlanTypeLabel(value?: string | null): string {
  switch (normalizePlanType(value)) {
    case 'max20x':
      return 'Max 20x'
    case 'max5x':
      return 'Max 5x'
    case 'max':
      return 'Max'
    case 'pro':
      return 'Pro'
    case 'teampremium':
      return 'Team Premium'
    case 'teamstandard':
      return 'Team Standard'
    case 'team':
      return 'Team'
    case 'enterprise':
      return 'Enterprise'
    case 'free':
      return 'Free'
    default:
      return ''
  }
}

/**
 * Antigravity 订阅档位 → 展示标签。输入可以是 loadCodeAssist 的档位 ID（paidTier / currentTier，
 * 如 `g1-ultra-lite-tier`），也可以是凭证里归一化后的 plan_type（Free / Pro / Ultra），
 * 或旧记录里直接保存的档位 ID / 显示名。只改展示，不改动与上游交互的原始值：
 * Ultra Lite（g1-ultra-lite-tier）显示为 Ultra 5x，完整 Ultra（g1-ultra-tier）显示为 Ultra 20x；
 * 只有归一化的 "Ultra" 而不知道具体档位时保持 Ultra。未知档位返回空串，由调用方回退为原始值。
 */
export function antigravityPlanTypeLabel(value?: string | null): string {
  const key = normalizePlanType(value)
  switch (key) {
    case '':
    case 'abnormal':
      return ''
    case 'freetier':
    case 'free':
      return 'Free'
    case 'g1protier':
    case 'pro':
      return 'Pro'
    case 'g1ultralitetier':
    case 'ultralite':
    case 'ultra5x':
      return 'Ultra 5x'
    case 'g1ultratier':
    case 'ultra20x':
      return 'Ultra 20x'
    case 'ultra':
      return 'Ultra'
  }
  // Google 后续新增的细分档位（g1-ultra-*-tier / g1-pro-*-tier）归入对应大类。
  if (/^g1ultra.*lite.*tier$/.test(key)) return 'Ultra 5x'
  if (/^g1ultra.*tier$/.test(key)) return 'Ultra'
  if (/^g1pro.*tier$/.test(key)) return 'Pro'
  return ''
}

/** Antigravity 档位徽章配色：Ultra 20x 最醒目，Ultra 5x 次之，Pro 蓝色，Free 灰色。 */
export function antigravityPlanBadgeClass(value?: string | null): string {
  switch (antigravityPlanTypeLabel(value)) {
    case 'Ultra 20x':
      return 'bg-fuchsia-100 text-fuchsia-700 dark:bg-fuchsia-900/30 dark:text-fuchsia-300'
    case 'Ultra 5x':
    case 'Ultra':
      return 'bg-purple-100 text-purple-700 dark:bg-purple-900/30 dark:text-purple-300'
    case 'Pro':
      return 'bg-blue-100 text-blue-700 dark:bg-blue-900/30 dark:text-blue-300'
    case 'Free':
      return 'bg-gray-100 text-gray-600 dark:bg-gray-700 dark:text-gray-300'
    default:
      return ''
  }
}

/** 从 Antigravity 账号的 extra.load_code_assist 取档位 ID（paidTier 优先，其次 currentTier）。 */
export function antigravityTierIdFromExtra(extra: unknown): string | null {
  if (!extra || typeof extra !== 'object') return null
  const lca = (extra as Record<string, unknown>).load_code_assist
  if (!lca || typeof lca !== 'object') return null
  const record = lca as Record<string, unknown>
  for (const field of ['paidTier', 'currentTier']) {
    const tier = record[field]
    if (typeof tier === 'string' && tier.trim()) return tier.trim()
    if (tier && typeof tier === 'object') {
      const id = (tier as Record<string, unknown>).id
      if (typeof id === 'string' && id.trim()) return id.trim()
    }
  }
  return null
}
