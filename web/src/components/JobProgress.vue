<script setup>
import { computed } from 'vue'
import { formatBytes, percent } from '../format'

const props = defineProps({
  progress: { type: Object, default: () => ({}) },
  status: { type: String, default: '' },
})

const width = computed(() => percent(props.progress?.percentDone))
const text = computed(() => {
  const progress = props.progress || {}
  if (progress.totalBytes > 0) {
    return `${formatBytes(progress.bytesDone)} / ${formatBytes(progress.totalBytes)}`
  }
  if (progress.totalFiles > 0) {
    return `${progress.filesDone || 0} / ${progress.totalFiles} 个文件`
  }
  return ''
})
</script>

<template>
  <div v-if="status === 'running' || progress?.percentDone > 0">
    <div class="progress-track" aria-hidden="true">
      <span :style="{ width }"></span>
    </div>
    <div class="job-meta">
      <span>{{ width }}</span>
      <span v-if="text">{{ text }}</span>
    </div>
  </div>
</template>
