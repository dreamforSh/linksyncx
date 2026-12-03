<template>
  <div class="grid gap-3 sm:grid-cols-[minmax(0,10rem)_minmax(0,1fr)]">
    <div>
      <label v-if="showLabels" class="input-label">{{ t('bonusBalance.admin.scopeType') }}</label>
      <Select
        :model-value="modelValue.scope_type"
        :options="typeOptions"
        :disabled="disabled"
        :aria-label="t('bonusBalance.admin.scopeType')"
        data-testid="bonus-scope-type"
        @update:model-value="onTypeChange"
      />
    </div>
    <div v-if="modelValue.scope_type">
      <label v-if="showLabels" class="input-label">{{ t('bonusBalance.admin.scopeTarget') }}</label>
      <Select
        :model-value="targetValue"
        :options="targetOptions"
        :loading="loading"
        :disabled="disabled"
        :placeholder="targetPlaceholder"
        :empty-text="t('bonusBalance.admin.noTargets')"
        :aria-label="t('bonusBalance.admin.scopeTarget')"
        searchable
        data-testid="bonus-scope-target"
        @update:model-value="onTargetChange"
      />
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Select from '@/components/common/Select.vue'
import { adminAPI } from '@/api/admin'
import { listPlatforms } from '@/constants/platformCatalog'
import type { BonusScopeType } from '@/types/bonusBalance'

export interface BonusScopeValue {
  scope_type: BonusScopeType | ''
  scope_id?: number
  platform?: string
}

const props = withDefaults(
  defineProps<{
    modelValue: BonusScopeValue
    /** 允许选择「通用余额」（不绑定范围），用于兑换码 / 优惠码 */
    allowGeneral?: boolean
    disabled?: boolean
    showLabels?: boolean
  }>(),
  { allowGeneral: false, disabled: false, showLabels: true }
)
const emit = defineEmits<{ (e: 'update:modelValue', v: BonusScopeValue): void }>()
const { t } = useI18n()

const channels = ref<{ id: number; name: string; status?: string }[]>([])
const groups = ref<{ id: number; name: string; platform?: string }[]>([])
const loading = ref(false)
let loaded = false

const typeOptions = computed(() => {
  const opts: { value: string; label: string }[] = []
  if (props.allowGeneral) opts.push({ value: '', label: t('bonusBalance.issueAsGeneral') })
  for (const type of ['channel', 'group', 'platform'] as const) {
    opts.push({ value: type, label: t(`bonusBalance.scopeType.${type}`) })
  }
  return opts
})

const targetValue = computed(() =>
  props.modelValue.scope_type === 'platform' ? props.modelValue.platform ?? null : props.modelValue.scope_id ?? null
)

const targetOptions = computed(() => {
  switch (props.modelValue.scope_type) {
    case 'channel':
      return channels.value.map((c) => ({ value: c.id, label: `${c.name} (#${c.id})` }))
    case 'group':
      return groups.value.map((g) => ({ value: g.id, label: g.platform ? `${g.name} · ${g.platform}` : g.name }))
    case 'platform':
      return listPlatforms().map((p) => ({ value: p.id, label: p.display_name || p.id }))
    default:
      return []
  }
})

const targetPlaceholder = computed(() => {
  switch (props.modelValue.scope_type) {
    case 'channel':
      return t('bonusBalance.admin.selectChannel')
    case 'group':
      return t('bonusBalance.admin.selectGroup')
    default:
      return t('bonusBalance.admin.selectPlatform')
  }
})

async function ensureLoaded() {
  if (loaded || loading.value) return
  loading.value = true
  try {
    const [channelPage, groupList] = await Promise.all([
      adminAPI.channels.list(1, 1000).catch(() => ({ items: [] as { id: number; name: string }[] })),
      adminAPI.groups.getAll().catch(() => [])
    ])
    channels.value = (channelPage.items || []).map((c) => ({ id: c.id, name: c.name }))
    groups.value = (groupList || []).map((g) => ({ id: g.id, name: g.name, platform: g.platform }))
    loaded = true
  } finally {
    loading.value = false
  }
}

function onTypeChange(value: string | number | boolean | null) {
  const type = (value || '') as BonusScopeType | ''
  emit('update:modelValue', { scope_type: type })
  if (type === 'channel' || type === 'group') void ensureLoaded()
}

function onTargetChange(value: string | number | boolean | null) {
  if (props.modelValue.scope_type === 'platform') {
    emit('update:modelValue', { scope_type: 'platform', platform: value ? String(value) : undefined })
  } else {
    emit('update:modelValue', {
      scope_type: props.modelValue.scope_type,
      scope_id: typeof value === 'number' ? value : value ? Number(value) : undefined
    })
  }
}

onMounted(() => {
  if (props.modelValue.scope_type === 'channel' || props.modelValue.scope_type === 'group') void ensureLoaded()
})
watch(
  () => props.modelValue.scope_type,
  (type) => {
    if (type === 'channel' || type === 'group') void ensureLoaded()
  }
)
</script>
