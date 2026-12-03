<template>
  <Transition name="modal" appear>
    <section
      v-if="visible"
      class="card p-5"
      data-testid="user-bonus-balance-panel"
      :aria-label="t('bonusBalance.title')"
    >
      <div class="flex flex-wrap items-start justify-between gap-3">
        <div class="min-w-0">
          <h3 class="text-base font-semibold text-gray-900 dark:text-white">{{ t('bonusBalance.title') }}</h3>
          <p class="mt-1 text-xs text-gray-500 dark:text-dark-400">{{ t('bonusBalance.bonusHint') }}</p>
        </div>
        <button type="button" class="btn btn-secondary px-3 py-1.5 text-sm" :aria-expanded="showLedger" @click="toggleLedger">
          {{ showLedger ? t('common.collapse') : t('bonusBalance.viewLedger') }}
        </button>
      </div>

      <div v-if="loading && !overview" class="mt-4 grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
        <Skeleton v-for="i in 3" :key="i" variant="block" :height="84" />
      </div>
      <div v-else class="mt-4 grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
        <!-- 通用余额 -->
        <div class="rounded-xl border border-gray-200 p-4 dark:border-dark-600" data-testid="bonus-general-card">
          <p class="text-xs text-gray-500 dark:text-dark-400">{{ t('bonusBalance.generalBalance') }}</p>
          <p class="mt-1 text-lg font-semibold tabular-nums text-gray-900 dark:text-white">
            <AnimatedNumber :value="generalBalance" :format="formatCurrency" />
          </p>
          <p class="mt-1 text-xs text-gray-400">{{ t('bonusBalance.generalBalanceHint') }}</p>
        </div>
        <!-- 各范围赠送余额 -->
        <TransitionGroup name="list" appear>
          <div
            v-for="scope in overview?.scopes || []"
            :key="scopeKey(scope)"
            class="rounded-xl border border-amber-200 bg-amber-50/60 p-4 dark:border-amber-500/30 dark:bg-amber-500/10"
            data-testid="bonus-scope-card"
          >
            <p class="truncate text-xs text-amber-700 dark:text-amber-300" :title="bonusScopeLabel(t, scope)">{{ bonusScopeLabel(t, scope) }}</p>
            <p class="mt-1 text-lg font-semibold tabular-nums text-amber-900 dark:text-amber-100">
              <AnimatedNumber :value="scope.remaining" :format="formatCurrency" />
            </p>
            <p
              class="mt-1 text-xs"
              :class="isExpiringSoon(scope.next_expires_at) ? 'font-medium text-rose-600 dark:text-rose-400' : 'text-amber-700/70 dark:text-amber-300/70'"
            >
              <template v-if="scope.next_expires_at">
                {{ t('bonusBalance.nextExpiresAt') }} {{ formatDateTime(scope.next_expires_at) }}
              </template>
              <template v-else>{{ t('bonusBalance.neverExpires') }}</template>
              <span v-if="scope.count > 1"> · {{ t('bonusBalance.count', { count: scope.count }) }}</span>
            </p>
          </div>
        </TransitionGroup>
      </div>

      <!-- 流水 -->
      <Transition name="dropdown">
        <div v-if="showLedger" class="mt-4 border-t border-gray-100 pt-4 dark:border-dark-700">
          <div class="mb-3 flex items-center justify-between gap-3">
            <p class="text-sm font-medium text-gray-900 dark:text-white">{{ t('bonusBalance.ledger') }}</p>
            <Select v-model="logType" :options="logTypeOptions" class="w-36" @change="loadLogs(1)" />
          </div>
          <div v-if="loadingLogs && logs.length === 0" class="space-y-2">
            <Skeleton v-for="i in 4" :key="i" variant="text" />
          </div>
          <p v-else-if="logs.length === 0" class="py-6 text-center text-sm text-gray-500">{{ t('bonusBalance.noLedger') }}</p>
          <ul v-else class="divide-y divide-gray-100 dark:divide-dark-700">
            <li v-for="log in logs" :key="log.id" class="flex items-center justify-between gap-3 py-2 text-sm">
              <div class="min-w-0">
                <p class="text-gray-900 dark:text-white">
                  {{ t(`bonusBalance.logType.${log.type}`) }}
                  <span class="text-xs text-gray-500 dark:text-dark-400">· {{ bonusScopeLabel(t, log) }}</span>
                </p>
                <p class="text-xs text-gray-400">{{ formatDateTime(log.created_at) }}</p>
              </div>
              <div class="text-right">
                <p :class="['font-medium tabular-nums', log.amount >= 0 ? 'text-emerald-600 dark:text-emerald-400' : 'text-rose-600 dark:text-rose-400']">
                  {{ log.amount >= 0 ? '+' : '-' }}{{ formatCurrency(Math.abs(log.amount)) }}
                </p>
                <p class="text-xs tabular-nums text-gray-400">{{ t('bonusBalance.remaining') }} {{ formatCurrency(log.remaining_after) }}</p>
              </div>
            </li>
          </ul>
          <div v-if="logTotalPages > 1" class="flex items-center justify-center gap-2 pt-3">
            <button :disabled="logPage <= 1" class="btn btn-secondary px-3 py-1 text-sm" @click="loadLogs(logPage - 1)">{{ t('pagination.previous') }}</button>
            <span class="text-sm text-gray-500">{{ logPage }} / {{ logTotalPages }}</span>
            <button :disabled="logPage >= logTotalPages" class="btn btn-secondary px-3 py-1 text-sm" @click="loadLogs(logPage + 1)">{{ t('pagination.next') }}</button>
          </div>
        </div>
      </Transition>
    </section>
  </Transition>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AnimatedNumber from '@/components/common/AnimatedNumber.vue'
import Select from '@/components/common/Select.vue'
import Skeleton from '@/components/common/Skeleton.vue'
import { bonusBalanceAPI } from '@/api/bonusBalance'
import { formatDateTime } from '@/utils/format'
import { bonusScopeLabel, formatBonusUSD as formatCurrency, isExpiringSoon } from '@/utils/bonusBalance'
import type { BonusBalanceLog, BonusBalanceLogType, BonusBalanceOverview, BonusBalanceScopeSummary } from '@/types/bonusBalance'

const props = defineProps<{ generalBalance: number }>()
const emit = defineEmits<{ (e: 'loaded', overview: BonusBalanceOverview): void }>()
const { t } = useI18n()

const overview = ref<BonusBalanceOverview | null>(null)
const loading = ref(false)
const showLedger = ref(false)
const logs = ref<BonusBalanceLog[]>([])
const loadingLogs = ref(false)
const logPage = ref(1)
const logTotal = ref(0)
const logPageSize = 10
const logType = ref<BonusBalanceLogType | ''>('')
let version = 0
onUnmounted(() => { version++ })

// 从未获得过赠送余额的用户不显示该面板，避免干扰。
const visible = computed(() => !!overview.value && overview.value.balances.length > 0)
const generalBalance = computed(() => props.generalBalance)
const logTotalPages = computed(() => Math.max(1, Math.ceil(logTotal.value / logPageSize)))
const logTypeOptions = computed(() => [
  { value: '', label: t('bonusBalance.allTypes') },
  ...(['grant', 'consume', 'revoke', 'expire'] as const).map((type) => ({ value: type, label: t(`bonusBalance.logType.${type}`) }))
])

function scopeKey(scope: BonusBalanceScopeSummary): string {
  return `${scope.scope_type}:${scope.scope_id ?? ''}:${scope.platform ?? ''}`
}

async function load() {
  const v = ++version
  loading.value = true
  try {
    const data = await bonusBalanceAPI.getOverview()
    if (v !== version) return
    overview.value = data
    emit('loaded', data)
  } catch {
    // 面板是辅助信息：加载失败时保持隐藏，不打扰用户。
  } finally {
    if (v === version) loading.value = false
  }
}

async function loadLogs(page: number) {
  const v = ++version
  loadingLogs.value = true
  logPage.value = page
  try {
    const res = await bonusBalanceAPI.getLogs(page, logPageSize, logType.value)
    if (v !== version) return
    logs.value = res.items || []
    logTotal.value = res.total || 0
  } catch {
    if (v === version) logs.value = []
  } finally {
    if (v === version) loadingLogs.value = false
  }
}

function toggleLedger() {
  showLedger.value = !showLedger.value
  if (showLedger.value && logs.value.length === 0) void loadLogs(1)
}

onMounted(load)

defineExpose({ reload: load })
</script>
