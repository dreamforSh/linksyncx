<template>
  <div v-if="shell" class="app-page page-enter">
    <slot />
  </div>
  <AppShell v-else standalone>
    <div class="app-page page-enter">
      <slot />
    </div>
  </AppShell>
</template>

<script setup lang="ts">
import { inject, onBeforeUnmount } from 'vue'
import AppShell from './AppShell.vue'
import { APP_SHELL_KEY } from './appShellContext'

// 外层有常驻 AppShell（App.vue）时只登记并渲染页面内容，侧边栏/顶栏跨路由保持挂载；
// 没有常驻壳（如单独挂载组件）时自带完整布局。
const shell = inject(APP_SHELL_KEY, null)
if (shell) {
  shell.register()
  onBeforeUnmount(shell.unregister)
}
</script>

