<template>
  <!-- 纯装饰：读屏由外层容器的 aria-busy / 加载文案负责 -->
  <div v-if="isLine && lineCount > 1" :class="['space-y-2', customClass]" :style="wrapperStyle" aria-hidden="true">
    <div
      v-for="index in lineCount"
      :key="index"
      class="skeleton rounded"
      :style="lineStyle(index === lineCount)"
    ></div>
  </div>
  <div
    v-else
    :class="['skeleton', variant === 'circle' ? 'rounded-full' : isLine ? 'rounded' : 'rounded-lg', customClass]"
    :style="singleStyle"
    aria-hidden="true"
  ></div>
</template>

<script setup lang="ts">
import { computed } from 'vue'

/**
 * 骨架屏占位（高光条扫过，见 style.css 的 .skeleton）。
 *
 * <Skeleton variant="line" :lines="3" />            三行文字，末行 60% 宽
 * <Skeleton variant="block" height="120" />          块（卡片、图表）
 * <Skeleton variant="circle" :width="40" />          圆形（头像、图标），高度默认等于宽度
 */
type SkeletonVariant = 'line' | 'text' | 'block' | 'rect' | 'circle'

interface Props {
  /** line/text：文字行；block/rect：矩形块；circle：圆形 */
  variant?: SkeletonVariant
  width?: string | number
  height?: string | number
  /** 仅 line/text：行数 */
  lines?: number
  class?: string
}

const props = withDefaults(defineProps<Props>(), {
  variant: 'rect',
  width: undefined,
  height: undefined,
  lines: 1,
  class: ''
})

const customClass = computed(() => props.class)
const isLine = computed(() => props.variant === 'line' || props.variant === 'text')
const lineCount = computed(() => Math.max(1, Math.floor(props.lines)))

function toCss(value: string | number | undefined): string | undefined {
  if (value === undefined || value === '') return undefined
  return typeof value === 'number' || /^\d+(\.\d+)?$/.test(value) ? `${value}px` : value
}

const width = computed(() => toCss(props.width) ?? (props.variant === 'circle' ? '2.5rem' : '100%'))

const singleStyle = computed(() => {
  const height = toCss(props.height)
  if (props.variant === 'circle') return { width: width.value, height: height ?? width.value }
  if (isLine.value) return { width: width.value, height: height ?? '0.875rem' }
  return { width: width.value, height: height ?? '1rem' }
})

const wrapperStyle = computed(() => ({ width: width.value }))

function lineStyle(last: boolean) {
  return { width: last ? '60%' : '100%', height: toCss(props.height) ?? '0.875rem' }
}
</script>
