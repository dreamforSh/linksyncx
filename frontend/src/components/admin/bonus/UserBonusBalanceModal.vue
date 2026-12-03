<template>
  <BaseDialog
    :show="show"
    :title="t('bonusBalance.admin.modalTitle')"
    width="wide"
    :close-on-click-outside="true"
    :z-index="40"
    @close="$emit('close')"
  >
    <div v-if="user" class="space-y-4" data-testid="user-bonus-balance-modal">
      <!-- 头部：通用余额 vs 赠送余额 -->
      <div class="grid gap-3 sm:grid-cols-2">
        <div class="rounded-xl bg-gray-50 p-4 dark:bg-dark-700">
          <p class="text-xs text-gray-500 dark:text-dark-400">{{ t('bonusBalance.generalBalance') }}</p>
          <p class="mt-1 text-xl font-bold tabular-nums text-gray-900 dark:text-white">
            <AnimatedNumber :value="user.balance ?? 0" :format="formatCurrency" />
          </p>
          <p class="mt-0.5 truncate text-xs text-gray-400 dark:text-dark-500">{{ user.email }}</p>
        </div>
        <div class="rounded-xl bg-amber-50 p-4 dark:bg-amber-500/10">
          <p class="text-xs text-amber-700 dark:text-amber-300">{{ t('bonusBalance.bonusTotal') }}</p>
          <p class="mt-1 text-xl font-bold tabular-nums text-amber-800 dark:text-amber-200">
            <AnimatedNumber :value="overview?.total_remaining ?? 0" :format="formatCurrency" />
          </p>
          <p class="mt-0.5 text-xs text-amber-700/70 dark:text-amber-300/70">{{ t('bonusBalance.count', { count: activeCount }) }}</p>
        </div>
      </div>

      <!-- 发放表单 -->
      <form
        class="space-y-3 rounded-xl border border-gray-200 p-4 dark:border-dark-600"
        data-testid="bonus-grant-form"
        @submit.prevent="submitGrant"
      >
        <p class="text-sm font-medium text-gray-900 dark:text-white">{{ t('bonusBalance.admin.grant') }}</p>
        <BonusScopePicker v-model="grantScope" />
        <div class="grid gap-3 sm:grid-cols-3">
          <div>
            <label class="input-label" for="bonus-grant-amount">{{ t('bonusBalance.amount') }}</label>
            <div class="relative">
              <span class="absolute left-3 top-1/2 -translate-y-1/2 text-gray-500">$</span>
              <input
                id="bonus-grant-amount"
                v-model.number="grantForm.amount"
                type="number"
                step="any"
                min="0"
                class="input pl-7"
                :placeholder="t('bonusBalance.admin.amountPlaceholder')"
              />
            </div>
          </div>
          <div>
            <label class="input-label" for="bonus-grant-days">{{ t('bonusBalance.admin.expiresInDays') }}</label>
            <input
              id="bonus-grant-days"
              v-model.number="grantForm.days"
              type="number"
              min="1"
              max="3650"
              step="1"
              class="input"
              :placeholder="t('bonusBalance.admin.expiresInDaysHint')"
            />
          </div>
          <div>
            <label class="input-label" for="bonus-grant-notes">{{ t('bonusBalance.notes') }}</label>
            <input
              id="bonus-grant-notes"
              v-model="grantForm.notes"
              type="text"
              maxlength="500"
              class="input"
              :placeholder="t('bonusBalance.admin.notesPlaceholder')"
            />
          </div>
        </div>
        <div class="flex items-center justify-between gap-3">
          <p class="text-xs text-gray-500 dark:text-dark-400">{{ t('bonusBalance.bonusHint') }}</p>
          <button type="submit" class="btn btn-primary shrink-0" :disabled="granting" data-testid="bonus-grant-submit">
            {{ granting ? t('common.saving') : t('bonusBalance.admin.grantSubmit') }}
          </button>
        </div>
      </form>

      <!-- 明细 / 流水 切换 -->
      <div class="flex items-center gap-2" role="tablist">
        <button
          v-for="tab in tabs"
          :key="tab.key"
          type="button"
          role="tab"
          :aria-selected="activeTab === tab.key"
          :class="[
            'rounded-lg px-3 py-1.5 text-sm font-medium transition-colors',
            activeTab === tab.key
              ? 'bg-primary-50 text-primary-700 dark:bg-primary-500/15 dark:text-primary-300'
              : 'text-gray-500 hover:bg-gray-100 dark:text-dark-400 dark:hover:bg-dark-700'
          ]"
          @click="switchTab(tab.key)"
        >
          {{ tab.label }}
        </button>
        <div class="flex-1"></div>
        <Select
          v-if="activeTab === 'ledger'"
          v-model="logType"
          :options="logTypeOptions"
          class="w-36"
          @change="loadLogs(1)"
        />
      </div>

      <!-- 明细 -->
      <div v-if="activeTab === 'balances'">
        <div v-if="loadingOverview && !overview" class="space-y-2">
          <Skeleton v-for="i in 3" :key="i" variant="block" :height="64" />
        </div>
        <p v-else-if="!overview || overview.balances.length === 0" class="py-8 text-center text-sm text-gray-500">
          {{ t('bonusBalance.noBonus') }}
        </p>
        <TransitionGroup v-else tag="div" name="list" class="relative max-h-[26rem] space-y-2 overflow-y-auto" @before-leave="pinLeavingElement">
          <div
            v-for="item in overview.balances"
            :key="item.id"
            class="rounded-xl border border-gray-200 bg-white p-3 dark:border-dark-600 dark:bg-dark-800"
            :class="{ 'opacity-60': item.status !== 'active' }"
            data-testid="bonus-balance-row"
          >
            <div class="flex flex-wrap items-start justify-between gap-2">
              <div class="min-w-0">
                <div class="flex flex-wrap items-center gap-2">
                  <span class="text-sm font-medium text-gray-900 dark:text-white">{{ bonusScopeLabel(t, item) }}</span>
                  <span :class="statusClass(item.status)" class="rounded px-1.5 py-0.5 text-[11px] font-medium">
                    {{ t(`bonusBalance.status.${item.status}`) }}
                  </span>
                  <span class="text-xs text-gray-400">{{ t(`bonusBalance.source.${item.source}`) }}</span>
                  <span v-if="item.source_ref" class="font-mono text-xs text-gray-400" :title="t('bonusBalance.admin.sourceRef')">{{ item.source_ref }}</span>
                </div>
                <p class="mt-1 text-xs text-gray-500 dark:text-dark-400">
                  {{ t('bonusBalance.createdAt') }} {{ formatDateTime(item.created_at) }} ·
                  <span :class="{ 'font-medium text-amber-600 dark:text-amber-400': item.status === 'active' && isExpiringSoon(item.expires_at) }">
                    {{ item.expires_at ? `${t('bonusBalance.expiresAt')} ${formatDateTime(item.expires_at)}` : t('bonusBalance.neverExpires') }}
                  </span>
                </p>
                <p v-if="item.notes" class="mt-0.5 truncate text-xs text-gray-400" :title="item.notes">{{ item.notes }}</p>
              </div>
              <div class="flex items-center gap-3">
                <div class="text-right">
                  <p class="text-sm font-semibold tabular-nums text-gray-900 dark:text-white">{{ formatCurrency(item.remaining) }}</p>
                  <p class="text-xs tabular-nums text-gray-400">/ {{ formatCurrency(item.amount) }}</p>
                </div>
                <button
                  v-if="item.remaining > 0"
                  type="button"
                  class="btn btn-secondary px-2.5 py-1 text-xs"
                  data-testid="bonus-revoke-open"
                  @click="openRevoke(item)"
                >
                  {{ t('bonusBalance.admin.revoke') }}
                </button>
              </div>
            </div>
            <!-- 扣回：行内展开 -->
            <Transition name="dropdown">
              <form
                v-if="revokeTarget?.id === item.id"
                class="mt-3 flex flex-wrap items-center gap-2 border-t border-gray-100 pt-3 dark:border-dark-700"
                @submit.prevent="submitRevoke"
              >
                <input
                  v-model.number="revokeForm.amount"
                  type="number"
                  step="any"
                  min="0"
                  :max="item.remaining"
                  class="input w-32"
                  :placeholder="formatCurrency(item.remaining)"
                  :aria-label="t('bonusBalance.amount')"
                />
                <input v-model="revokeForm.notes" type="text" maxlength="500" class="input min-w-0 flex-1" :placeholder="t('bonusBalance.notes')" />
                <button type="submit" class="btn btn-danger px-3 py-1.5 text-sm" :disabled="revoking" data-testid="bonus-revoke-submit">
                  {{ revokeForm.amount ? t('bonusBalance.admin.revoke') : t('bonusBalance.admin.revokeAll') }}
                </button>
                <button type="button" class="btn btn-secondary px-3 py-1.5 text-sm" @click="revokeTarget = null">{{ t('common.cancel') }}</button>
                <p class="w-full text-xs text-gray-400">{{ t('bonusBalance.admin.revokeAmountHint', { remaining: formatCurrency(item.remaining) }) }}</p>
              </form>
            </Transition>
          </div>
        </TransitionGroup>
      </div>

      <!-- 流水 -->
      <div v-else>
        <div v-if="loadingLogs && logs.length === 0" class="space-y-2">
          <Skeleton v-for="i in 4" :key="i" variant="text" />
        </div>
        <p v-else-if="logs.length === 0" class="py-8 text-center text-sm text-gray-500">{{ t('bonusBalance.noLedger') }}</p>
        <div v-else class="max-h-[26rem] overflow-y-auto">
          <table class="w-full text-left text-sm">
            <thead class="sticky top-0 bg-white text-xs text-gray-500 dark:bg-dark-800 dark:text-dark-400">
              <tr>
                <th class="py-2 pr-3 font-medium">{{ t('bonusBalance.time') }}</th>
                <th class="py-2 pr-3 font-medium">{{ t('bonusBalance.ledger') }}</th>
                <th class="py-2 pr-3 font-medium">{{ t('bonusBalance.admin.scopeType') }}</th>
                <th class="py-2 pr-3 text-right font-medium">{{ t('bonusBalance.amount') }}</th>
                <th class="py-2 text-right font-medium">{{ t('bonusBalance.remainingAfter') }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="log in logs" :key="log.id" class="border-t border-gray-100 dark:border-dark-700">
                <td class="whitespace-nowrap py-2 pr-3 text-xs text-gray-500">{{ formatDateTime(log.created_at) }}</td>
                <td class="py-2 pr-3">
                  <span class="font-medium text-gray-900 dark:text-white">{{ t(`bonusBalance.logType.${log.type}`) }}</span>
                  <p v-if="log.request_id" class="max-w-[14rem] truncate font-mono text-[11px] text-gray-400" :title="log.request_id">{{ log.request_id }}</p>
                  <p v-else-if="log.notes" class="max-w-[14rem] truncate text-[11px] text-gray-400" :title="log.notes">{{ log.notes }}</p>
                  <p v-if="log.operator_id" class="text-[11px] text-gray-400">{{ t('bonusBalance.admin.operator', { id: log.operator_id }) }}</p>
                </td>
                <td class="py-2 pr-3 text-xs text-gray-600 dark:text-dark-300">{{ bonusScopeLabel(t, log) }}</td>
                <td :class="['py-2 pr-3 text-right font-medium tabular-nums', log.amount >= 0 ? 'text-emerald-600 dark:text-emerald-400' : 'text-rose-600 dark:text-rose-400']">
                  {{ log.amount >= 0 ? '+' : '-' }}{{ formatCurrency(Math.abs(log.amount)) }}
                </td>
                <td class="py-2 text-right tabular-nums text-gray-600 dark:text-dark-300">{{ formatCurrency(log.remaining_after) }}</td>
              </tr>
            </tbody>
          </table>
        </div>
        <div v-if="logTotalPages > 1" class="flex items-center justify-center gap-2 pt-3">
          <button :disabled="logPage <= 1" class="btn btn-secondary px-3 py-1 text-sm" @click="loadLogs(logPage - 1)">{{ t('pagination.previous') }}</button>
          <span class="text-sm text-gray-500">{{ logPage }} / {{ logTotalPages }}</span>
          <button :disabled="logPage >= logTotalPages" class="btn btn-secondary px-3 py-1 text-sm" @click="loadLogs(logPage + 1)">{{ t('pagination.next') }}</button>
        </div>
      </div>
    </div>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, onUnmounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Select from '@/components/common/Select.vue'
import Skeleton from '@/components/common/Skeleton.vue'
import AnimatedNumber from '@/components/common/AnimatedNumber.vue'
import BonusScopePicker, { type BonusScopeValue } from './BonusScopePicker.vue'
import { adminAPI } from '@/api/admin'
import { useAppStore } from '@/stores/app'
import { extractApiErrorMessage } from '@/utils/apiError'
import { formatDateTime } from '@/utils/format'
import { bonusScopeLabel, formatBonusUSD as formatCurrency, isExpiringSoon } from '@/utils/bonusBalance'
import { pinLeavingElement } from '@/utils/listTransition'
import type { AdminUser } from '@/types'
import type { BonusBalance, BonusBalanceLog, BonusBalanceLogType, BonusBalanceOverview, BonusBalanceStatus } from '@/types/bonusBalance'

const props = defineProps<{ show: boolean; user: AdminUser | null }>()
const emit = defineEmits<{ (e: 'close'): void; (e: 'changed'): void }>()
const { t } = useI18n()
const appStore = useAppStore()

const overview = ref<BonusBalanceOverview | null>(null)
const loadingOverview = ref(false)
const logs = ref<BonusBalanceLog[]>([])
const loadingLogs = ref(false)
const logPage = ref(1)
const logTotal = ref(0)
const logPageSize = 20
const logType = ref<BonusBalanceLogType | ''>('')
const activeTab = ref<'balances' | 'ledger'>('balances')
let version = 0
onUnmounted(() => { version++ })

const tabs = computed(() => [
  { key: 'balances' as const, label: t('bonusBalance.balances') },
  { key: 'ledger' as const, label: t('bonusBalance.ledger') }
])
const logTypeOptions = computed(() => [
  { value: '', label: t('bonusBalance.allTypes') },
  ...(['grant', 'consume', 'revoke', 'expire'] as const).map((type) => ({ value: type, label: t(`bonusBalance.logType.${type}`) }))
])
const logTotalPages = computed(() => Math.max(1, Math.ceil(logTotal.value / logPageSize)))
const activeCount = computed(() => overview.value?.balances.filter((b) => b.status === 'active').length ?? 0)

const grantScope = ref<BonusScopeValue>({ scope_type: 'channel' })
const grantForm = reactive<{ amount: number | null; days: number | null; notes: string }>({ amount: null, days: null, notes: '' })
const granting = ref(false)

const revokeTarget = ref<BonusBalance | null>(null)
const revokeForm = reactive<{ amount: number | null; notes: string }>({ amount: null, notes: '' })
const revoking = ref(false)

function statusClass(status: BonusBalanceStatus): string {
  switch (status) {
    case 'active':
      return 'bg-emerald-50 text-emerald-700 dark:bg-emerald-500/15 dark:text-emerald-300'
    case 'expired':
      return 'bg-gray-100 text-gray-500 dark:bg-dark-700 dark:text-dark-400'
    case 'revoked':
      return 'bg-rose-50 text-rose-600 dark:bg-rose-500/15 dark:text-rose-300'
    default:
      return 'bg-gray-100 text-gray-600 dark:bg-dark-700 dark:text-dark-300'
  }
}

async function loadOverview() {
  if (!props.user) return
  const v = ++version
  loadingOverview.value = true
  try {
    const data = await adminAPI.bonusBalances.getOverview(props.user.id)
    if (v === version) overview.value = data
  } catch (error) {
    if (v === version) appStore.showError(extractApiErrorMessage(error, t('bonusBalance.loadFailed')))
  } finally {
    if (v === version) loadingOverview.value = false
  }
}

async function loadLogs(page: number) {
  if (!props.user) return
  const v = ++version
  loadingLogs.value = true
  logPage.value = page
  try {
    const res = await adminAPI.bonusBalances.getLogs(props.user.id, page, logPageSize, { type: logType.value })
    if (v !== version) return
    logs.value = res.items || []
    logTotal.value = res.total || 0
  } catch (error) {
    if (v === version) appStore.showError(extractApiErrorMessage(error, t('bonusBalance.loadFailed')))
  } finally {
    if (v === version) loadingLogs.value = false
  }
}

function switchTab(key: 'balances' | 'ledger') {
  activeTab.value = key
  if (key === 'ledger') void loadLogs(1)
  else void loadOverview()
}

function openRevoke(item: BonusBalance) {
  revokeTarget.value = item
  revokeForm.amount = null
  revokeForm.notes = ''
}

async function submitGrant() {
  if (!props.user || granting.value) return
  const amount = Number(grantForm.amount)
  if (!Number.isFinite(amount) || amount <= 0) {
    appStore.showError(t('bonusBalance.admin.invalidAmount'))
    return
  }
  const scope = grantScope.value
  const hasTarget = scope.scope_type === 'platform' ? !!scope.platform : !!scope.scope_id
  if (!scope.scope_type || !hasTarget) {
    appStore.showError(t('bonusBalance.admin.invalidTarget'))
    return
  }
  const days = grantForm.days
  if (days !== null && days !== undefined && String(days) !== '' && (!Number.isInteger(days) || days < 1 || days > 3650)) {
    appStore.showError(t('bonusBalance.admin.invalidDays'))
    return
  }
  granting.value = true
  try {
    await adminAPI.bonusBalances.grant(props.user.id, {
      scope_type: scope.scope_type,
      scope_id: scope.scope_type === 'platform' ? undefined : scope.scope_id,
      platform: scope.scope_type === 'platform' ? scope.platform : undefined,
      amount,
      expires_in_days: days ? Number(days) : undefined,
      notes: grantForm.notes.trim() || undefined
    })
    appStore.showSuccess(t('bonusBalance.admin.grantSuccess'))
    grantForm.amount = null
    grantForm.notes = ''
    emit('changed')
    activeTab.value = 'balances'
    await loadOverview()
  } catch (error) {
    appStore.showError(extractApiErrorMessage(error, t('common.error')))
  } finally {
    granting.value = false
  }
}

async function submitRevoke() {
  if (!props.user || !revokeTarget.value || revoking.value) return
  const amount = revokeForm.amount ? Number(revokeForm.amount) : 0
  if (!Number.isFinite(amount) || amount < 0) {
    appStore.showError(t('bonusBalance.admin.invalidAmount'))
    return
  }
  revoking.value = true
  try {
    const res = await adminAPI.bonusBalances.revoke(props.user.id, revokeTarget.value.id, {
      amount: amount || undefined,
      notes: revokeForm.notes.trim() || undefined
    })
    appStore.showSuccess(t('bonusBalance.admin.revokeSuccess', { amount: formatCurrency(res.revoked_amount) }))
    revokeTarget.value = null
    emit('changed')
    await loadOverview()
  } catch (error) {
    appStore.showError(extractApiErrorMessage(error, t('common.error')))
  } finally {
    revoking.value = false
  }
}

watch(
  () => props.show,
  (open) => {
    version++
    if (open && props.user) {
      activeTab.value = 'balances'
      overview.value = null
      logs.value = []
      logType.value = ''
      revokeTarget.value = null
      grantScope.value = { scope_type: 'channel' }
      grantForm.amount = null
      grantForm.days = null
      grantForm.notes = ''
      void loadOverview()
    }
  }
)
</script>
