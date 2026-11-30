<script setup>
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { X } from 'lucide-vue-next'

let openModalCount = 0
let previousBodyOverflow = ''
const modalStack = []
const modalID = Symbol('modal')
const backdrop = ref(null)

defineProps({
  title: { type: String, required: true },
  description: { type: String, default: '' },
  wide: { type: Boolean, default: false },
  drawer: { type: Boolean, default: false },
})

const emit = defineEmits(['close'])

function onKeydown(event) {
  if (event.key !== 'Escape' || modalStack.at(-1) !== modalID) return
  if (backdrop.value?.querySelector('.modal-backdrop')) return

  event.preventDefault()
  event.stopImmediatePropagation()
  emit('close')
}

onMounted(() => {
  if (openModalCount === 0) {
    previousBodyOverflow = document.body.style.overflow
  }
  openModalCount += 1
  modalStack.push(modalID)
  document.addEventListener('keydown', onKeydown)
  document.body.style.overflow = 'hidden'
})

onBeforeUnmount(() => {
  document.removeEventListener('keydown', onKeydown)
  const stackIndex = modalStack.lastIndexOf(modalID)
  if (stackIndex >= 0) modalStack.splice(stackIndex, 1)
  openModalCount = Math.max(0, openModalCount - 1)
  if (openModalCount === 0) {
    document.body.style.overflow = previousBodyOverflow
  }
})
</script>

<template>
  <div ref="backdrop" class="modal-backdrop" role="presentation" @mousedown.self="emit('close')">
    <section class="modal" :class="{ wide, drawer }" role="dialog" aria-modal="true" :aria-label="title">
      <header class="modal-head">
        <div>
          <h3>{{ title }}</h3>
          <p v-if="description">{{ description }}</p>
        </div>
        <button class="icon-btn" type="button" aria-label="关闭" @click="emit('close')">
          <X :size="18" />
        </button>
      </header>
      <div class="modal-body">
        <slot />
      </div>
      <footer v-if="$slots.footer" class="modal-foot">
        <slot name="footer" />
      </footer>
    </section>
  </div>
</template>
