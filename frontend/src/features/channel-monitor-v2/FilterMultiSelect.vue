<template>
  <div
    ref="containerRef"
    class="filter-menu relative"
    :class="compact ? 'min-w-[6.5rem] sm:min-w-[7.25rem]' : 'min-w-[150px] sm:min-w-[160px]'"
  >
    <button
      ref="triggerRef"
      type="button"
      class="select-trigger flex cursor-pointer list-none items-center justify-between gap-1.5 text-left"
      :class="[
        isOpen ? 'select-trigger-open' : '',
        compact ? 'h-8 rounded-lg !px-2 !py-1 text-xs' : 'h-[42px]',
      ]"
      :aria-expanded="isOpen"
      aria-haspopup="listbox"
      :aria-label="label"
      @click="toggleOpen"
      @keydown.down.prevent="openAndFocus(0)"
      @keydown.up.prevent="openAndFocus(-1)"
    >
      <span
        class="select-value min-w-0 truncate"
        :class="compact ? 'max-w-[5.5rem] sm:max-w-[6.5rem]' : 'max-w-[11rem]'"
      >
        {{ t('channelMonitorV2.filters.labelValue', { label, value: selectionLabel }) }}
      </span>
      <span class="select-icon shrink-0 text-gray-400 transition-transform" :class="isOpen ? 'rotate-180' : ''">
        <Icon name="chevronDown" size="sm" />
      </span>
    </button>

    <Teleport to="body">
      <Transition name="dropdown">
        <div
          v-if="isOpen"
          ref="dropdownRef"
          class="select-dropdown-portal filter-dropdown"
          :data-placement="placementSide"
          :style="dropdownStyle"
          role="listbox"
          aria-multiselectable="true"
          @click.stop
          @mousedown.stop
          @keydown="onListKeydown"
        >
          <button
            type="button"
            class="dropdown-item select-option select-option-group flex w-full items-center justify-between border-b border-gray-100 px-4 py-2 text-left text-sm font-semibold text-gray-700 hover:bg-gray-100 dark:border-dark-700 dark:text-gray-300 dark:hover:bg-dark-700"
            @click="clear"
          >
            <span>{{ allLabel }}</span>
            <Icon v-if="modelValue.length === 0" name="check" size="sm" class="text-primary-500" />
          </button>

          <button
            v-for="option in options"
            :key="option.value"
            type="button"
            role="option"
            class="dropdown-item select-option flex w-full items-center justify-between gap-3 px-4 py-2 text-left text-sm text-gray-700 hover:bg-gray-100 dark:text-gray-300 dark:hover:bg-dark-700"
            :class="modelValue.includes(option.value) ? 'select-option-selected' : ''"
            :aria-selected="modelValue.includes(option.value)"
            @click="toggle(option.value)"
          >
            <span class="flex min-w-0 flex-1 items-center gap-2">
              <span
                class="checkbox flex h-4 w-4 items-center justify-center rounded border border-gray-300 bg-white text-primary-500 dark:border-dark-600 dark:bg-dark-900"
                :class="modelValue.includes(option.value) ? 'border-primary-500 bg-primary-50 dark:bg-primary-900/30' : ''"
              >
                <Icon v-if="modelValue.includes(option.value)" name="check" size="sm" class="text-primary-500" />
              </span>
              <span class="min-w-0 flex-1 truncate">{{ option.label }}</span>
            </span>
            <small v-if="option.count != null" class="text-xs text-gray-400">{{ formatCount(option.count) }}</small>
          </button>
          <p v-if="options.length === 0" class="px-4 py-3 text-center text-xs text-gray-400">{{ t('channelMonitorV2.filters.empty') }}</p>
        </div>
      </Transition>
    </Teleport>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { computed, nextTick, ref } from 'vue'
import Icon from '@/components/icons/Icon.vue'
import { useDropdownDismiss } from '@/composables/useDropdownDismiss'
import { useDropdownPlacement } from '@/composables/useDropdownPlacement'
import { monitorIntlLocale } from '@/features/channel-monitor-v2/monitorFormat'

interface FilterOption {
  value: string
  label: string
  count?: number
}

const props = withDefaults(
  defineProps<{
    label: string
    allLabel: string
    modelValue: string[]
    /** Options for this picker (parent may cascade by platform). */
    options: FilterOption[]
    /** Compact trigger for single-row toolbars. */
    compact?: boolean
  }>(),
  { compact: false },
)
const emit = defineEmits<{ 'update:modelValue': [value: string[]] }>()
const { t, locale } = useI18n()

const containerRef = ref<HTMLElement | null>(null)
const triggerRef = ref<HTMLButtonElement | null>(null)
const dropdownRef = ref<HTMLElement | null>(null)
const isOpen = ref(false)

const selectionLabel = computed(() => {
  if (props.modelValue.length === 0) return props.allLabel
  if (props.modelValue.length === 1) {
    return props.options.find((item) => item.value === props.modelValue[0])?.label || props.modelValue[0]
  }
  return t('channelMonitorV2.filters.selectedCount', { count: props.modelValue.length })
})

// Shared placement: flips above near the viewport bottom and follows the trigger on scroll.
const { style: dropdownStyle, side: placementSide } = useDropdownPlacement({
  open: isOpen,
  trigger: triggerRef,
  panel: dropdownRef,
  minWidth: 200,
  widthMode: 'min',
  // Same cap as the .filter-dropdown class (min(50vh, 360px)), which an inline max-height would override.
  maxHeightCap: () => Math.min(window.innerHeight * 0.5, 360),
  onTriggerHidden: () => close(),
})

// Click outside / Escape close only this menu (capture phase, see useDropdownDismiss).
useDropdownDismiss(isOpen, { inside: [containerRef, dropdownRef], returnFocus: triggerRef })

function clear() {
  emit('update:modelValue', [])
  // Stay open so users can re-select without reopening.
}

function toggle(value: string) {
  const selected = new Set(props.modelValue)
  if (selected.has(value)) selected.delete(value)
  else selected.add(value)
  emit('update:modelValue', [...selected])
  // Stay open on toggle (multi-select).
}

function toggleOpen() {
  if (isOpen.value) close()
  else isOpen.value = true
}

function close() {
  isOpen.value = false
}

const optionButtons = () => [...(dropdownRef.value?.querySelectorAll<HTMLButtonElement>('button') ?? [])]

/** Opens the menu and focuses its first (0) or last (-1) entry, like a native listbox. */
function openAndFocus(index: 0 | -1) {
  isOpen.value = true
  void nextTick(() => optionButtons().at(index)?.focus())
}

function onListKeydown(event: KeyboardEvent) {
  const buttons = optionButtons()
  if (buttons.length === 0) return
  const current = buttons.indexOf(document.activeElement as HTMLButtonElement)
  let next = -1
  if (event.key === 'ArrowDown') next = current < 0 ? 0 : Math.min(buttons.length - 1, current + 1)
  else if (event.key === 'ArrowUp') next = current < 0 ? buttons.length - 1 : Math.max(0, current - 1)
  else if (event.key === 'Home') next = 0
  else if (event.key === 'End') next = buttons.length - 1
  else if (event.key === 'Tab') close()
  if (next < 0) return
  event.preventDefault()
  buttons[next].focus()
}

// Option counts render on every open; never build an Intl formatter per option per render.
const countFormats = new Map<string, Intl.NumberFormat>()
function formatCount(value: number) {
  const notation = value >= 10000 ? 'compact' : 'standard'
  const loc = locale.value || monitorIntlLocale()
  const key = `${loc}|${notation}`
  let format = countFormats.get(key)
  if (!format) {
    format = new Intl.NumberFormat(loc, { notation })
    countFormats.set(key, format)
  }
  return format.format(value)
}
</script>

<style scoped>
.select-trigger {
  @apply flex w-full items-center justify-between gap-2;
  @apply rounded-xl px-4 py-2.5 text-sm;
  @apply bg-white dark:bg-dark-800;
  @apply border border-gray-200 dark:border-dark-600;
  @apply text-gray-900 dark:text-gray-100;
  @apply transition-all duration-200;
  @apply focus:border-primary-500 focus:outline-none focus:ring-2 focus:ring-primary-500/30;
  @apply hover:border-gray-300 dark:hover:border-dark-500;
  @apply cursor-pointer;
}

.select-trigger-open {
  @apply border-primary-500 ring-2 ring-primary-500/30;
}

.filter-menu summary::-webkit-details-marker {
  display: none;
}

.filter-dropdown {
  @apply w-max min-w-[200px] max-h-[min(50vh,360px)] overflow-y-auto overscroll-contain rounded-xl border border-gray-200 bg-white py-1 shadow-lg shadow-black/10 dark:border-dark-600 dark:bg-dark-800 dark:shadow-black/30;
}

.filter-dropdown .dropdown-item:focus-visible {
  @apply bg-gray-100 outline-none dark:bg-dark-700;
}

.dropdown-item {
  @apply cursor-pointer;
}

.checkbox {
  flex: none;
}

@media (max-width: 640px) {
  .filter-menu {
    min-width: 100%;
  }
}
</style>
