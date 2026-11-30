<script setup>
import { File, FolderOpen, LoaderCircle, TriangleAlert, X } from 'lucide-vue-next'
import { computed, ref } from 'vue'
import { pickAuthorizedPaths } from '../app-auth'
import ModalShell from './ModalShell.vue'
import PathPicker from './PathPicker.vue'

const props = defineProps({
  title: { type: String, default: '选择路径' },
  initialPath: { type: String, default: '/' },
  selection: {
    type: String,
    default: 'directories',
    validator: (value) => ['directories', 'files', 'all'].includes(value),
  },
  multiple: { type: Boolean, default: false },
  confirmText: { type: String, default: '' },
  runtimeMode: { type: String, default: 'root' },
})

const emit = defineEmits(['close', 'select'])

const picking = ref(false)
const error = ref('')
const selectedPaths = ref([])
const isPackageMode = computed(() => props.runtimeMode === 'package')

const pickerDescription = computed(() => {
  if (props.selection === 'all') {
    return '通过飞牛文件中心选择文件或文件夹；选定后，飞牛只向本应用授权对应路径。'
  }
  if (props.selection === 'files') {
    return '通过飞牛文件中心选择一个文件；选定后，飞牛只向本应用授权该文件。'
  }
  return '通过飞牛文件中心选择一个文件夹；选定后，飞牛只向本应用授权该目录。'
})

const popupTitle = computed(() => {
  if (props.selection === 'files') return '选择授权文件'
  if (props.selection === 'directories') return '选择授权目录'
  return '选择授权路径'
})

const confirmLabel = computed(() => {
  if (props.confirmText) return props.confirmText
  return props.multiple ? `确认添加（${selectedPaths.value.length}）` : '确认选择'
})

function errorText(value, directory) {
  if (value instanceof Error && value.message) return value.message
  const kind = directory ? '文件夹' : '文件'
  return `无法打开飞牛${kind}授权选择器，请稍后重试。`
}

function close() {
  if (picking.value) return
  emit('close')
}

function mergeSelectedPaths(paths) {
  selectedPaths.value = [...new Set([...selectedPaths.value, ...paths])]
}

function removeSelectedPath(path) {
  selectedPaths.value = selectedPaths.value.filter((item) => item !== path)
}

async function pickAuthorizedPath(kind) {
  if (picking.value) return
  const kindDirectory = kind === 'directories'
  picking.value = true
  error.value = ''

  try {
    const paths = await pickAuthorizedPaths({
      directory: kindDirectory,
      sidebarGroup: ['myFiles', 'otherShare', 'external', 'favorites'],
    })

    if (!paths.length) return
    if (props.multiple) {
      mergeSelectedPaths(paths)
      return
    }
    emit('select', paths.slice(0, 1))
  } catch (pickError) {
    error.value = errorText(pickError, kindDirectory)
  } finally {
    picking.value = false
  }
}

function chooseKind(kind) {
  pickAuthorizedPath(kind)
}

function confirmMultipleSelection() {
  if (!selectedPaths.value.length) return
  emit('select', [...selectedPaths.value])
}
</script>

<template>
  <PathPicker
    v-if="!isPackageMode"
    :title="title"
    :initial-path="initialPath"
    :selection="selection"
    :multiple="multiple"
    :confirm-text="confirmText"
    @close="$emit('close')"
    @select="$emit('select', $event)"
  />

  <ModalShell
    v-else
    :title="title"
    :description="pickerDescription"
    @close="close"
  >
    <div v-if="picking" class="authorized-picker-state" aria-live="polite">
      <LoaderCircle :size="24" class="spin" />
      <strong>正在等待飞牛文件授权...</strong>
      <span>请在飞牛文件中心完成选择并允许访问。</span>
    </div>

    <div v-else-if="error" class="authorized-picker-state">
      <TriangleAlert :size="22" />
      <strong>未能获得授权路径</strong>
      <span>{{ error }}</span>
    </div>

    <div v-else class="authorized-picker-body">
      <div v-if="selection === 'all'" class="authorized-picker-choice">
        <button class="picker-choice" type="button" @click="chooseKind('directories')">
          <FolderOpen :size="22" />
          <span>
            <strong>授权文件夹</strong>
            <small>适合备份整个目录或选择还原目录</small>
          </span>
        </button>
        <button class="picker-choice" type="button" @click="chooseKind('files')">
          <File :size="21" />
          <span>
            <strong>授权文件</strong>
            <small>适合只备份指定的一个或多个文件</small>
          </span>
        </button>
      </div>

      <button
        v-else
        class="picker-primary"
        type="button"
        @click="pickAuthorizedPath(selection)"
      >
        <FolderOpen v-if="selection === 'directories'" :size="22" />
        <File v-else :size="21" />
        <span>
          <strong>{{ popupTitle }}</strong>
          <small>将打开飞牛文件中心，由你确认授权路径</small>
        </span>
      </button>

      <div v-if="selectedPaths.length" class="selected-authorized-paths">
        <div class="selected-authorized-heading">
          <strong>已授权路径</strong>
          <span>{{ selectedPaths.length }} 项</span>
        </div>
        <div v-for="path in selectedPaths" :key="path" class="selected-authorized-row">
          <span class="mono">{{ path }}</span>
          <button
            class="icon-btn"
            type="button"
            :aria-label="`移除 ${path}`"
            title="移除"
            @click="removeSelectedPath(path)"
          >
            <X :size="15" />
          </button>
        </div>
      </div>

      <p class="authorized-picker-note">
        授权只对所选路径生效。若目录内仍有其他用户创建的受限子目录，需要分别选择并授权。
      </p>
    </div>

    <template #footer>
      <button class="btn" type="button" :disabled="picking" @click="close">取消</button>
      <button v-if="error" class="btn primary" type="button" @click="error = ''">
        重试
      </button>
      <button
        v-else-if="multiple"
        class="btn primary"
        type="button"
        :disabled="picking || !selectedPaths.length"
        @click="confirmMultipleSelection"
      >
        {{ confirmLabel }}
      </button>
    </template>
  </ModalShell>
</template>

<style scoped>
.authorized-picker-body {
  display: grid;
  gap: 12px;
}

.authorized-picker-choice {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px;
}

.picker-choice,
.picker-primary {
  min-height: 92px;
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 14px;
  border: 1px solid var(--line);
  border-radius: 7px;
  background: var(--surface-2);
  color: var(--ink);
  text-align: left;
  cursor: pointer;
}

.picker-primary {
  width: 100%;
}

.picker-choice:hover,
.picker-primary:hover {
  border-color: var(--accent);
  background: var(--accent-soft);
}

.picker-choice > svg,
.picker-primary > svg {
  flex: none;
  color: var(--accent);
}

.picker-choice span,
.picker-primary span {
  min-width: 0;
  display: grid;
  gap: 4px;
}

.picker-choice strong,
.picker-primary strong {
  font-size: 13px;
}

.picker-choice small,
.picker-primary small,
.authorized-picker-state span {
  color: var(--muted);
  font-size: 11px;
  line-height: 1.5;
}

.authorized-picker-state {
  min-height: 124px;
  display: grid;
  place-content: center;
  justify-items: center;
  gap: 8px;
  color: var(--muted);
  text-align: center;
}

.authorized-picker-state strong {
  color: var(--ink);
  font-size: 13px;
}

.selected-authorized-paths {
  overflow: hidden;
  border: 1px solid var(--line);
  border-radius: 7px;
  background: #fff;
}

.selected-authorized-heading,
.selected-authorized-row {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 9px 11px;
}

.selected-authorized-heading {
  justify-content: space-between;
  border-bottom: 1px solid var(--line);
  background: var(--surface-2);
  color: var(--muted);
  font-size: 11px;
}

.selected-authorized-heading strong {
  color: var(--ink);
  font-size: 12px;
}

.selected-authorized-row {
  border-bottom: 1px solid #ebe7de;
  font-size: 11px;
}

.selected-authorized-row:last-child {
  border-bottom: 0;
}

.selected-authorized-row span {
  min-width: 0;
  flex: 1;
  overflow-wrap: anywhere;
}

.spin {
  animation: spin 0.8s linear infinite;
}

@keyframes spin {
  to {
    transform: rotate(360deg);
  }
}

@media (max-width: 560px) {
  .authorized-picker-choice {
    grid-template-columns: 1fr;
  }
}

.authorized-picker-note {
  margin: 0;
  color: var(--muted);
  font-size: 11px;
  line-height: 1.6;
}
</style>
