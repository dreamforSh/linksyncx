<template>
  <span class="animated-number">
    <template v-if="isAnimating">
      <!-- 过渡中的逐帧数字只给视觉；读屏只读最终值，避免在 aria-live 区域里逐帧播报 -->
      <span aria-hidden="true">{{ displayText }}</span>
      <span class="sr-only">{{ finalText }}</span>
    </template>
    <template v-else>{{ finalText }}</template>
  </span>
</template>

<script lang="ts">
// 模块级缓存：每帧格式化都复用同一个 Intl.NumberFormat，多个实例也共享
const formatterCache = new Map<number, Intl.NumberFormat>()
function fixedFormatter(decimals: number): Intl.NumberFormat {
  let formatter = formatterCache.get(decimals)
  if (!formatter) {
    formatter = new Intl.NumberFormat(undefined, {
      minimumFractionDigits: decimals,
      maximumFractionDigits: decimals
    })
    formatterCache.set(decimals, formatter)
  }
  return formatter
}
</script>

<script setup lang="ts">
import { computed, toRef } from 'vue'
import { useAnimatedNumber } from '@/composables/useAnimatedNumber'

/**
 * 数字变化时缓动滚动到新值（requestAnimationFrame + easeOutCubic）。
 *
 * <AnimatedNumber :value="balance" :format="formatUSD" />
 * <AnimatedNumber :value="count" />                         整数原样、小数默认两位
 * <AnimatedNumber :value="rate" :decimals="1" suffix="%" />
 * <AnimatedNumber :value="amount" :decimals="2" prefix="$" />
 *
 * - 首次渲染直接显示 value，之后 value 变化才滚动（animate-on-mount 可改为从 0 滚动）。
 * - value 为 null/undefined/NaN 时显示 placeholder（默认 “—”）。
 * - 系统开启「减少动态效果」或页面不可见时直接跳到新值。
 */
const props = withDefaults(
  defineProps<{
    value: number | null | undefined
    /** 自定义格式化（优先于 decimals）；每帧都会调用，应保持轻量（复用缓存的 Intl.NumberFormat） */
    format?: (value: number) => string
    /** 固定小数位数；不传时整数目标值显示为整数，否则两位小数 */
    decimals?: number
    prefix?: string
    suffix?: string
    /** 动画时长（毫秒） */
    duration?: number
    /** value 无效时显示的文本 */
    placeholder?: string
    animateOnMount?: boolean
  }>(),
  {
    format: undefined,
    decimals: undefined,
    prefix: '',
    suffix: '',
    duration: 500,
    placeholder: '—',
    animateOnMount: false
  }
)

const { current, target, isAnimating } = useAnimatedNumber(toRef(props, 'value'), {
  duration: props.duration,
  animateOnMount: props.animateOnMount
})

// 小数位数按终点值决定，过渡途中不会在整数/小数之间来回跳
const resolvedDecimals = computed(() => {
  if (props.decimals !== undefined) return Math.max(0, Math.min(20, Math.floor(props.decimals)))
  const to = target.value
  return to === null || Number.isInteger(to) ? 0 : 2
})

function formatValue(value: number | null): string {
  if (value === null) return props.placeholder
  const body = props.format ? props.format(value) : fixedFormatter(resolvedDecimals.value).format(value)
  return `${props.prefix}${body}${props.suffix}`
}

const displayText = computed(() => formatValue(current.value))
const finalText = computed(() => formatValue(target.value))
</script>
