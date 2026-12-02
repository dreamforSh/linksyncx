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
