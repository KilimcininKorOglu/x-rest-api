<script setup lang="ts">
// Renders one OpenAPI document with Scalar. Scalar touches window and document
// when it loads, so it is imported on the client only. The test-request
// client, the agent chat and the MCP button are off: the site has no API of its
// own and the server sends no CORS headers, so a request from the browser
// cannot reach a reader's instance.
import { computed, watch } from 'vue'
import { defineClientComponent, useData, withBase } from 'vitepress'

const props = defineProps<{ spec: string }>()
const { isDark } = useData()

// Scalar reads forceDarkModeState once, when it mounts, and marks <body> with
// .light-mode or .dark-mode. Mirror later VitePress toggles onto <body> so the
// reference follows the site theme without a reload.
watch(isDark, (dark) => {
  document.body.classList.toggle('dark-mode', dark)
  document.body.classList.toggle('light-mode', !dark)
})

const Scalar = defineClientComponent(async () => {
  await import('@scalar/api-reference/style.css')
  const mod = await import('@scalar/api-reference')
  return mod.ApiReference
})

const configuration = computed(() => ({
  url: withBase(props.spec),
  hideTestRequestButton: true,
  hideClientButton: true,
  hideDarkModeToggle: true,
  forceDarkModeState: isDark.value ? 'dark' : 'light',
  documentDownloadType: 'json',
  // Cmd/Ctrl+K belongs to the site search; Scalar's own search takes Cmd/Ctrl+J
  // so one key press never opens two dialogs.
  searchHotKey: 'j',
  showDeveloperTools: 'never',
  telemetry: false,
  agent: { disabled: true },
  mcp: { disabled: true }
}))
</script>

<template>
  <div class="api-reference">
    <ClientOnly>
      <Scalar :configuration="configuration" />
    </ClientOnly>
  </div>
</template>
