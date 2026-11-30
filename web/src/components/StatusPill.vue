<script setup>
import { computed } from 'vue'
import { statusLabel } from '../format'

const props = defineProps({
  status: { type: String, default: '' },
  label: { type: String, default: '' },
})

const tone = computed(() => {
  if (
    ['success', 'partial', 'failed', 'running', 'queued', 'cancelled', 'skipped'].includes(
      props.status,
    )
  ) {
    return props.status
  }
  return 'idle'
})
</script>

<template>
  <span class="status" :class="tone">{{ label || statusLabel(status) }}</span>
</template>
