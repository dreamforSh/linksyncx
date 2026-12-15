import { computed, ref, watch, type Ref } from 'vue'
import { useI18n } from 'vue-i18n'

export function useAntigravityThinking(platform: () => string | undefined, model: Ref<string>) {
  const { t } = useI18n()
  const selectedThinkingLevel = ref('')
  const isTieredClaude = computed(() => /^claude-(opus|sonnet)-5-5$/i.test(model.value))
  const supportsThinkingLevelSelect = computed(() => {
    if (platform() !== 'antigravity') return false
    const id = model.value.toLowerCase()
    return isTieredClaude.value || (/^gemini-[34]/.test(id) && !id.includes('-image'))
  })
  const thinkingLevelOptions = computed(() => {
    const options = [
      { value: '', label: t('admin.accounts.thinkingLevelDefault') },
      { value: 'minimal', label: t('admin.accounts.thinkingLevelMinimal') },
      { value: 'low', label: t('admin.accounts.thinkingLevelLow') },
      { value: 'medium', label: t('admin.accounts.thinkingLevelMedium') },
      { value: 'high', label: t('admin.accounts.thinkingLevelHigh') },
      { value: 'xhigh', label: t('admin.accounts.thinkingLevelXHigh') },
      { value: 'none', label: t('admin.accounts.thinkingLevelNone') }
    ]
    return isTieredClaude.value
      ? options.filter(({ value }) => ['', 'low', 'medium', 'high'].includes(value))
      : options
  })
  watch(model, () => {
    if (!supportsThinkingLevelSelect.value ||
      !thinkingLevelOptions.value.some(({ value }) => value === selectedThinkingLevel.value)) {
      selectedThinkingLevel.value = ''
    }
  })
  return { selectedThinkingLevel, thinkingLevelOptions, supportsThinkingLevelSelect }
}
