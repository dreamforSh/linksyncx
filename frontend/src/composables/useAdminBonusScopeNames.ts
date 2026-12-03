import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import { bonusScopeLabel } from '@/utils/bonusBalance'
import type { BonusScopeFields } from '@/types/bonusBalance'

/**
 * 管理端列表（兑换码 / 优惠码）展示赠送范围名称。
 * 列表 DTO 只有 bonus_scope_type + bonus_scope_id，名称按需整体加载一次（渠道列表 + 全部分组），
 * 不会按行发请求；加载前或加载失败时退化为「渠道：#id」。
 */
export function useAdminBonusScopeNames() {
  const { t } = useI18n()
  const channelNames = ref<Map<number, string>>(new Map())
  const groupNames = ref<Map<number, string>>(new Map())
  let channelsRequested = false
  let groupsRequested = false

  async function loadChannels() {
    channelsRequested = true
    try {
      const page = await adminAPI.channels.list(1, 1000)
      channelNames.value = new Map((page.items || []).map((c) => [c.id, c.name]))
    } catch (error) {
      channelsRequested = false
      console.error('Error loading channels for bonus scope labels:', error)
    }
  }

  async function loadGroups() {
    groupsRequested = true
    try {
      const groups = await adminAPI.groups.getAll()
      groupNames.value = new Map((groups || []).map((g) => [g.id, g.name]))
    } catch (error) {
      groupsRequested = false
      console.error('Error loading groups for bonus scope labels:', error)
    }
  }

  /** 列表刷新后调用：只有出现渠道 / 分组范围的行时才加载对应名称 */
  function ensureNamesFor(rows: BonusScopeFields[]) {
    const pending: Promise<void>[] = []
    if (!channelsRequested && rows.some((r) => r.bonus_scope_type === 'channel')) pending.push(loadChannels())
    if (!groupsRequested && rows.some((r) => r.bonus_scope_type === 'group')) pending.push(loadGroups())
    return Promise.all(pending)
  }

  /** 范围文本；未绑定范围（通用余额）时返回空串 */
  function scopeLabel(row: BonusScopeFields): string {
    const scopeType = row.bonus_scope_type || ''
    if (!scopeType) return ''
    let scopeName = ''
    if (scopeType === 'channel' && row.bonus_scope_id) scopeName = channelNames.value.get(row.bonus_scope_id) || ''
    if (scopeType === 'group' && row.bonus_scope_id) scopeName = groupNames.value.get(row.bonus_scope_id) || ''
    return bonusScopeLabel(t, {
      scope_type: scopeType,
      scope_id: row.bonus_scope_id,
      platform: row.bonus_platform,
      scope_name: scopeName
    })
  }

  return { ensureNamesFor, scopeLabel }
}
