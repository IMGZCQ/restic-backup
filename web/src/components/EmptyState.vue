<script setup>
import { Archive } from 'lucide-vue-next'

defineProps({
  title: { type: String, default: '这里还没有内容' },
  description: { type: String, default: '' },
})
</script>

<template>
  <div class="empty-state">
    <div>
      <div class="empty-icon">
        <slot name="icon"><Archive :size="21" /></slot>
      </div>
      <h3>{{ title }}</h3>
      <p v-if="description">{{ description }}</p>
      <slot />
    </div>
  </div>
</template>
