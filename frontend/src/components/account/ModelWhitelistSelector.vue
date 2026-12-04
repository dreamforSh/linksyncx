<template>
  <div>
    <!-- Multi-select Dropdown -->
    <div class="relative mb-3">
      <div
        ref="triggerRef"
        tabindex="0"
        aria-haspopup="listbox"
        :aria-expanded="showDropdown"
        :aria-controls="showDropdown ? listboxId : undefined"
        :aria-label="t('admin.accounts.searchModels')"
        @click="toggleDropdown"
        @keydown="onTriggerKeydown"
        :class="[
          'cursor-pointer rounded-lg border bg-white px-3 py-2 transition-colors duration-150 focus:outline-none focus-visible:ring-2 focus-visible:ring-primary-500/30 dark:bg-dark-700',
          showDropdown
            ? 'border-primary-500 ring-2 ring-primary-500/20'
            : 'border-gray-300 hover:border-gray-400 dark:border-dark-500 dark:hover:border-dark-400'
        ]"
      >
        <div class="grid grid-cols-2 gap-1.5">
          <span
            v-for="model in modelValue"
            :key="model"
            class="inline-flex items-center justify-between gap-1 rounded bg-gray-100 px-2 py-1 text-xs text-gray-700 dark:bg-dark-600 dark:text-gray-300"
          >
            <span class="flex items-center gap-1 truncate">
              <ModelIcon :model="model" size="14px" />
              <span class="truncate">{{ model }}</span>
            </span>
            <button
              type="button"
              @click.stop="removeModel(model)"
              class="shrink-0 rounded-full hover:bg-gray-200 dark:hover:bg-dark-500"
            >
              <Icon name="x" size="xs" class="h-3.5 w-3.5" :stroke-width="2" />
            </button>
          </span>
        </div>
        <div class="mt-2 flex items-center justify-between border-t border-gray-200 pt-2 dark:border-dark-600">
          <span class="text-xs text-gray-400">{{ t('admin.accounts.modelCount', { count: modelValue.length }) }}</span>
          <Icon
            name="chevronDown"
            size="md"
            :class="['whitelist-chevron text-gray-400', showDropdown && 'rotate-180']"
          />
        </div>
      </div>
      <!-- Dropdown List: teleported so a dialog body cannot clip it; flips above near the bottom -->
      <Teleport to="body">
        <Transition name="dropdown">
          <div
            v-if="showDropdown"
            ref="panelRef"
            :data-placement="placementSide"
            :style="panelStyle"
            data-testid="model-whitelist-panel"
            class="flex flex-col overflow-hidden rounded-xl border border-gray-200 bg-white shadow-lg shadow-black/10 dark:border-dark-600 dark:bg-dark-700 dark:shadow-black/30"
          >
            <div class="flex-shrink-0 border-b border-gray-200 bg-white p-2 dark:border-dark-600 dark:bg-dark-700">
              <input
                ref="searchInputRef"
                v-model="searchQuery"
                type="text"
                role="combobox"
                aria-autocomplete="list"
                aria-expanded="true"
                :aria-controls="listboxId"
                :aria-activedescendant="activeOptionId"
                class="input w-full text-sm"
                :placeholder="t('admin.accounts.searchModels')"
                @click.stop
                @keydown="onSearchKeydown"
              />
            </div>
            <div
              :id="listboxId"
              ref="listRef"
              role="listbox"
              aria-multiselectable="true"
              class="max-h-52 min-h-0 flex-1 overflow-auto overscroll-contain"
            >
              <div
                v-for="(model, index) in filteredModels"
                :id="optionId(index)"
                :key="model.value"
                data-testid="model-option"
                role="option"
                :aria-selected="modelValue.includes(model.value)"
                :class="[
                  'group flex items-center transition-colors duration-100',
                  activeIndex === index ? 'bg-gray-100 dark:bg-dark-600' : 'hover:bg-gray-100 dark:hover:bg-dark-600'
                ]"
                @mousemove="activeIndex = index"
              >
                <button
                  type="button"
                  data-testid="select-model"
                  tabindex="-1"
                  class="flex min-w-0 flex-1 items-center gap-2 px-3 py-2 text-left text-sm"
                  @click="toggleModel(model.value)"
                >
                  <span
                    :class="[
                      'flex h-4 w-4 shrink-0 items-center justify-center rounded border transition-colors duration-100',
                      modelValue.includes(model.value)
                        ? 'border-primary-500 bg-primary-500 text-white'
                        : 'border-gray-300 dark:border-dark-500'
                    ]"
                  >
                    <svg v-if="modelValue.includes(model.value)" class="h-3 w-3" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                      <path stroke-linecap="round" stroke-linejoin="round" stroke-width="3" d="M5 13l4 4L19 7" />
                    </svg>
                  </span>
                  <ModelIcon :model="model.value" size="18px" />
                  <span :title="model.label" class="truncate text-gray-900 dark:text-white">{{ model.value }}</span>
                </button>
                <button
                  type="button"
                  data-testid="copy-model-id"
                  class="mr-2 rounded p-1.5 text-gray-400 opacity-70 transition-colors hover:bg-gray-200 hover:text-primary-600 focus-visible:opacity-100 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary-500 group-hover:opacity-100 dark:text-gray-500 dark:hover:bg-dark-500 dark:hover:text-primary-400"
                  :title="`${t('common.copy')} ${model.value}`"
                  :aria-label="`${t('common.copy')} ${model.value}`"
                  @click="copyModelId(model.value)"
                >
                  <Icon name="copy" size="sm" />
                </button>
              </div>
              <div v-if="filteredModels.length === 0" class="px-3 py-4 text-center text-sm text-gray-500">
                {{ t('admin.accounts.noMatchingModels') }}
              </div>
            </div>
          </div>
        </Transition>
      </Teleport>
    </div>

    <!-- Quick Actions -->
    <div class="mb-4 flex flex-wrap gap-2">
      <button
        type="button"
        @click="fillRelated"
        class="rounded-lg border border-blue-200 px-3 py-1.5 text-sm text-blue-600 hover:bg-blue-50 dark:border-blue-800 dark:text-blue-400 dark:hover:bg-blue-900/30"
      >
        {{ t('admin.accounts.fillRelatedModels') }}
      </button>
      <button
        v-if="canSyncUpstream && showSyncButton"
        type="button"
        data-testid="sync-upstream-models"
        @click="syncUpstreamModels"
        :disabled="isSyncingUpstream"
        class="rounded-lg border border-emerald-200 px-3 py-1.5 text-sm text-emerald-600 hover:bg-emerald-50 disabled:cursor-not-allowed disabled:opacity-60 dark:border-emerald-800 dark:text-emerald-400 dark:hover:bg-emerald-900/30"
      >
        {{ isSyncingUpstream ? t('admin.accounts.syncUpstreamModelsLoading') : t('admin.accounts.syncUpstreamModels') }}
      </button>
      <button
        type="button"
        @click="clearAll"
        class="rounded-lg border border-red-200 px-3 py-1.5 text-sm text-red-600 hover:bg-red-50 dark:border-red-800 dark:text-red-400 dark:hover:bg-red-900/30"
      >
        {{ t('admin.accounts.clearAllModels') }}
      </button>
    </div>

    <!-- Custom Model Input -->
    <div class="mb-3">
      <label class="mb-1.5 block text-sm font-medium text-gray-700 dark:text-gray-300">{{ t('admin.accounts.customModelName') }}</label>
      <div class="flex gap-2">
        <input
          v-model="customModel"
          type="text"
          class="input flex-1"
          :placeholder="t('admin.accounts.enterCustomModelName')"
          @keydown.enter.prevent="handleEnter"
          @compositionstart="isComposing = true"
          @compositionend="isComposing = false"
        />
        <button
          type="button"
          @click="addCustom"
          class="rounded-lg bg-primary-50 px-4 py-2 text-sm font-medium text-primary-600 hover:bg-primary-100 dark:bg-primary-900/30 dark:text-primary-400 dark:hover:bg-primary-900/50"
        >
          {{ t('admin.accounts.addModel') }}
        </button>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, watch, nextTick, onBeforeUnmount } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores/app'
import { accountsAPI } from '@/api/admin/accounts'
import type { SyncUpstreamPreviewParams } from '@/api/admin/accounts'
import { useClipboard } from '@/composables/useClipboard'
import { useDropdownDismiss } from '@/composables/useDropdownDismiss'
import { useDropdownPlacement } from '@/composables/useDropdownPlacement'
import { extractApiErrorMessage } from '@/utils/apiError'
import ModelIcon from '@/components/common/ModelIcon.vue'
import Icon from '@/components/icons/Icon.vue'
import { allModels, fetchAntigravityDefaultMappings, getModelsByPlatform } from '@/composables/useModelWhitelist'
import { supportsUpstreamModelSync } from '@/constants/platformCatalog'

const { t } = useI18n()

const props = withDefaults(defineProps<{
  modelValue: string[]
  modelMappings?: { from: string; to: string }[]
  platform?: string
  platforms?: string[]
  accountId?: number
  syncCredentials?: SyncUpstreamPreviewParams
  showSyncButton?: boolean
}>(), { showSyncButton: true })

const emit = defineEmits<{
  'update:modelValue': [value: string[]]
  'upstream-synced': []
  'upstream-sync-finished': []
}>()

const appStore = useAppStore()
const { copyToClipboard } = useClipboard()

const showDropdown = ref(false)
const searchQuery = ref('')
const customModel = ref('')
const isComposing = ref(false)
const isSyncingUpstream = ref(false)
const syncedOptions = ref<Array<{ value: string; label: string }>>([])
let syncGeneration = 0

watch([
  () => props.accountId,
  () => props.platform,
  () => props.platforms?.join(','),
  () => props.syncCredentials?.platform,
  () => props.syncCredentials?.type,
  () => props.syncCredentials?.base_url,
  () => props.syncCredentials?.api_key,
  () => props.syncCredentials?.csrf_token,
  () => props.syncCredentials?.proxy_id
], () => {
  syncGeneration += 1
  syncedOptions.value = []
  isSyncingUpstream.value = false
}, { flush: 'sync' })

onBeforeUnmount(() => { syncGeneration += 1 })

const normalizedPlatforms = computed(() => {
  const rawPlatforms =
    props.platforms && props.platforms.length > 0
      ? props.platforms
      : props.platform
        ? [props.platform]
        : []

  return Array.from(
    new Set(
      rawPlatforms
        .map(platform => platform?.trim())
        .filter((platform): platform is string => Boolean(platform))
    )
  )
})

// 平台清单（platformCatalog）只覆盖上游的平台；本分支自有平台的「同步上游模型」能力在此补充，
// 与后端 buildUpstreamModelsRequest 保持一致。
const forkUpstreamSyncPlatforms = new Set(['perplexity', 'codebuddy'])
const platformSupportsUpstreamSync = (platform: string | null | undefined) => {
  const normalized = platform?.trim().toLowerCase() ?? ''
  return supportsUpstreamModelSync(normalized) || forkUpstreamSyncPlatforms.has(normalized)
}

const canSyncUpstream = computed(() => {
  if (props.accountId) {
    if (normalizedPlatforms.value.length === 0) return true
    return normalizedPlatforms.value.some(platformSupportsUpstreamSync)
  }
  if (props.syncCredentials) {
    return platformSupportsUpstreamSync(props.syncCredentials.platform)
  }
  return false
})

watch(normalizedPlatforms, (platforms) => {
  if (platforms.includes('antigravity')) {
    void fetchAntigravityDefaultMappings()
  }
}, { immediate: true })

const allModelsMap = new Map(allModels.map(model => [model.value, model]))

const availableOptions = computed(() => {
  const platforms = normalizedPlatforms.value
  const options = new Map<string, { value: string; label: string }>()
  if (platforms.length === 0) {
    for (const model of allModels) {
      options.set(model.value, model)
    }
  } else {
    for (const platform of platforms) {
      for (const rawModel of getModelsByPlatform(platform)) {
        const model = rawModel.trim()
        if (!model || model.includes('*')) continue
        if (!options.has(model)) {
          options.set(model, allModelsMap.get(model) ?? { value: model, label: model })
        }
      }
    }
  }
  for (const model of syncedOptions.value) {
    options.set(model.value, model)
  }
  for (const rawSelected of props.modelValue) {
    const selected = rawSelected.trim()
    if (!selected || options.has(selected)) continue
    options.set(selected, allModelsMap.get(selected) ?? { value: selected, label: selected })
  }
  return [...options.values()]
})

const filteredModels = computed(() => {
  const query = searchQuery.value.toLowerCase().trim()
  if (!query) return availableOptions.value
  return availableOptions.value.filter(
    m => m.value.toLowerCase().includes(query) || m.label.toLowerCase().includes(query)
  )
})

// ==================== Dropdown ====================

const triggerRef = ref<HTMLElement | null>(null)
const panelRef = ref<HTMLElement | null>(null)
const searchInputRef = ref<HTMLInputElement | null>(null)
const listRef = ref<HTMLElement | null>(null)
const activeIndex = ref(-1)
const listboxId = `model-whitelist-${Math.random().toString(36).slice(2, 9)}`
const optionId = (index: number) => `${listboxId}-opt-${index}`
const activeOptionId = computed(() =>
  activeIndex.value >= 0 && activeIndex.value < filteredModels.value.length ? optionId(activeIndex.value) : undefined
)

const { style: panelStyle, side: placementSide } = useDropdownPlacement({
  open: showDropdown,
  trigger: triggerRef,
  panel: panelRef,
  minWidth: 280,
  onTriggerHidden: () => {
    showDropdown.value = false
  }
})

// Click outside / Escape close only the list, never the account dialog around it.
useDropdownDismiss(showDropdown, { inside: [triggerRef, panelRef], returnFocus: triggerRef })

watch(showDropdown, (open) => {
  if (!open) {
    searchQuery.value = ''
    activeIndex.value = -1
    return
  }
  nextTick(() => searchInputRef.value?.focus({ preventScroll: true }))
})

// Typing highlights the first match.
watch(searchQuery, () => {
  activeIndex.value = searchQuery.value.trim() && filteredModels.value.length > 0 ? 0 : -1
})

const toggleDropdown = () => {
  showDropdown.value = !showDropdown.value
}

const scrollActiveIntoView = () => {
  nextTick(() => {
    const list = listRef.value
    const el = activeIndex.value >= 0 ? (list?.children[activeIndex.value] as HTMLElement | undefined) : undefined
    if (!list || !el) return
    if (el.offsetTop < list.scrollTop) list.scrollTop = el.offsetTop
    else if (el.offsetTop + el.offsetHeight > list.scrollTop + list.clientHeight) {
      list.scrollTop = el.offsetTop + el.offsetHeight - list.clientHeight
    }
  })
}

const onTriggerKeydown = (event: KeyboardEvent) => {
  // Keys pressed on the chips' remove buttons belong to them.
  if (event.target !== triggerRef.value) return
  if (event.key === 'Enter' || event.key === ' ' || event.key === 'ArrowDown') {
    event.preventDefault()
    showDropdown.value = true
  }
}

const onSearchKeydown = (event: KeyboardEvent) => {
  if (event.isComposing) return
  const count = filteredModels.value.length
  switch (event.key) {
    case 'ArrowDown':
    case 'ArrowUp':
      event.preventDefault()
      if (count === 0) return
      activeIndex.value = event.key === 'ArrowDown'
        ? (activeIndex.value + 1) % count
        : (activeIndex.value - 1 + count) % count
      scrollActiveIntoView()
      break
    case 'Enter':
      event.preventDefault()
      // Multi-select: Enter toggles the highlighted model and keeps the list open.
      if (activeIndex.value >= 0 && activeIndex.value < count) toggleModel(filteredModels.value[activeIndex.value].value)
      break
    case 'Tab':
      showDropdown.value = false
      break
  }
}

const removeModel = (model: string) => {
  emit('update:modelValue', props.modelValue.filter(m => m !== model))
}

const toggleModel = (model: string) => {
  if (props.modelValue.includes(model)) {
    removeModel(model)
  } else {
    emit('update:modelValue', [...props.modelValue, model])
  }
}

const copyModelId = async (model: string) => {
  await copyToClipboard(model)
}

const addCustom = () => {
  const model = customModel.value.trim()
  if (!model) return
  if (model.includes('*')) {
    appStore.showInfo(t('admin.accounts.modelWildcardNotSupported'))
    return
  }
  if (props.modelValue.includes(model)) {
    appStore.showInfo(t('admin.accounts.modelExists'))
    return
  }
  const conflict = props.modelMappings?.find(mapping => mapping.from.trim() === model && mapping.to.trim() && mapping.to.trim() !== model)
  if (conflict) {
    appStore.showInfo(t('admin.accounts.modelMappingConflict', { from: model, to: conflict.to.trim() }))
    return
  }
  emit('update:modelValue', [...props.modelValue, model])
  customModel.value = ''
}

const handleEnter = () => {
  if (!isComposing.value) addCustom()
}

const fillRelated = async () => {
  if (
    normalizedPlatforms.value.includes('antigravity') &&
    getModelsByPlatform('antigravity').length === 0
  ) {
    await fetchAntigravityDefaultMappings()
  }
  const newModels = [...props.modelValue]
  for (const platform of normalizedPlatforms.value) {
    for (const rawModel of getModelsByPlatform(platform)) {
      const model = rawModel.trim()
      if (!model || model.includes('*')) continue
      if (!newModels.includes(model)) {
        newModels.push(model)
      }
    }
  }
  emit('update:modelValue', newModels)
}

const syncUpstreamModels = async () => {
  if (isSyncingUpstream.value || !canSyncUpstream.value) return

  const accountId = props.accountId
  const previewCredentials = props.syncCredentials
  isSyncingUpstream.value = true
  const generation = ++syncGeneration
  const isCurrentSync = () => generation === syncGeneration
  try {
    let result
    if (accountId) {
      result = await accountsAPI.syncUpstreamModels(accountId)
    } else if (previewCredentials) {
      result = await accountsAPI.syncUpstreamModelsPreview(previewCredentials)
    } else {
      return
    }
    if (!isCurrentSync()) return

    if (result.discovery_source === 'configured_fallback') {
      appStore.showWarning(t('admin.accounts.grokModelDiagnostics.configuredFallback'))
      return
    }

    const upstreamModels = result.models.map(model => model.trim()).filter(Boolean)
    syncedOptions.value = upstreamModels.map(id => ({
      value: id,
      label: result.metadata?.[id]?.display_name || id
    }))
    if (upstreamModels.length === 0) {
      appStore.showInfo(t('admin.accounts.syncUpstreamModelsEmpty'))
      return
    }

    if (!accountId) {
      emit('upstream-synced')
    }

    // Thinking-tier variants folded into a bare model (gemini-4-neon-xhigh -> gemini-4-neon)
    // are dropped: the tier is chosen by the request's reasoning effort, not the model ID.
    const superseded = new Set(
      (result.superseded_models ?? [])
        .map(model => model.trim())
        .filter(model => model && !upstreamModels.includes(model))
    )
    const newModels = props.modelValue.filter(model => !superseded.has(model.trim()))
    const removedCount = props.modelValue.length - newModels.length
    let addedCount = 0
    for (const model of upstreamModels) {
      if (!newModels.includes(model)) {
        newModels.push(model)
        addedCount += 1
      }
    }

    emit('update:modelValue', newModels)
    const warnings = result.warnings ?? []
    const hasPartialMetadata = warnings.some(
      warning => warning.code === 'upstream_model_metadata_partial'
    )
    const hasIncompleteMetadata = warnings.some(
      warning => warning.code === 'upstream_model_metadata_incomplete'
    )
    if (hasIncompleteMetadata) {
      appStore.showWarning(t('admin.accounts.syncUpstreamModelsMetadataIncomplete'))
      return
    }
    if (addedCount > 0) {
      appStore.showSuccess(t('admin.accounts.syncUpstreamModelsSuccess', { count: addedCount, total: upstreamModels.length }))
    } else if (removedCount === 0) {
      appStore.showInfo(t('admin.accounts.syncUpstreamModelsNoChanges', { count: upstreamModels.length }))
    }
    if (removedCount > 0) {
      appStore.showInfo(t('admin.accounts.syncUpstreamModelsTierFolded', { count: removedCount }))
    }
    if (hasPartialMetadata) {
      appStore.showWarning(t('admin.accounts.syncUpstreamModelsMetadataPartial'))
    }
  } catch (error) {
    if (!isCurrentSync()) return
    const message = extractApiErrorMessage(error, t('admin.accounts.syncUpstreamModelsFailed'))
    appStore.showError(t('admin.accounts.syncUpstreamModelsError', { message }))
  } finally {
    if (isCurrentSync()) {
      isSyncingUpstream.value = false
      if (accountId) {
        emit('upstream-sync-finished')
      }
    }
  }
}

defineExpose({ syncUpstreamModels, isSyncingUpstream })

const clearAll = () => {
  emit('update:modelValue', [])
}

</script>

<style scoped>
.whitelist-chevron {
  transition: transform 200ms cubic-bezier(0.2, 0, 0, 1);
}

@media (prefers-reduced-motion: reduce) {
  .whitelist-chevron {
    transition: none;
  }
}
</style>
