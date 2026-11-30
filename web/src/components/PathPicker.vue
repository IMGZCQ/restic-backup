<script setup>
import {
  ArrowUp,
  Check,
  File,
  Folder,
  FolderOpen,
  FolderPlus,
  House,
  LoaderCircle,
  TriangleAlert,
} from 'lucide-vue-next'
import { computed, onMounted, ref } from 'vue'
import { api, errorMessage } from '../api'
import ModalShell from './ModalShell.vue'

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
})

const emit = defineEmits(['close', 'select'])

const currentPath = ref('')
const pathInput = ref('')
const parentPath = ref('')
const entries = ref([])
const selectedPaths = ref([])
const selectedKinds = ref({})
const loading = ref(false)
const error = ref('')
const truncated = ref(false)
const createDirectoryOpen = ref(false)
const newDirectoryName = ref('')
const createDirectoryError = ref('')
const creatingDirectory = ref(false)

const allowsDirectories = computed(() => props.selection !== 'files')
const allowsFiles = computed(() => props.selection !== 'directories')
const showsCurrentDirectoryAction = computed(
  () => allowsDirectories.value && props.multiple,
)
const confirmLabel = computed(() => {
  if (props.confirmText) return props.confirmText
  if (props.multiple) {
    const kinds = selectedPaths.value
      .map((selectedPath) => selectedKinds.value[selectedPath])
      .filter(Boolean)
    if (kinds.length === selectedPaths.value.length && kinds.length > 0) {
      if (kinds.every((kind) => kind === 'directory')) return '添加选中目录'
      if (kinds.every((kind) => kind === 'file')) return '添加选中文件'
    }
    if (!allowsFiles.value) return '添加选中目录'
    if (!allowsDirectories.value) return '添加选中文件'
    return '添加选中路径'
  }
  if (props.selection === 'directories') return '使用当前目录'
  if (props.selection === 'files') return '使用选中文件'
  return '使用选中路径'
})
const canConfirm = computed(() => {
  if (loading.value) return false
  if (props.selection === 'directories' && !props.multiple) {
    return Boolean(currentPath.value)
  }
  return Boolean(selectedPaths.value.length)
})

function parentOf(value) {
  const normalized = String(value || '').replace(/[\\/]+$/, '')
  if (!normalized) return ''
  const slash = Math.max(normalized.lastIndexOf('/'), normalized.lastIndexOf('\\'))
  if (slash < 0) return ''
  if (slash === 0) return '/'
  return normalized.slice(0, slash)
}

function isSelectable(entry) {
  if (entry.kind === 'directory') return allowsDirectories.value
  if (entry.kind === 'file') return allowsFiles.value
  return false
}

function isSelected(entry) {
  return selectedPaths.value.includes(entry.path)
}

function toggleSelection(entry) {
  if (!isSelectable(entry)) return
  if (!props.multiple) {
    const wasSelected = isSelected(entry)
    selectedPaths.value = wasSelected ? [] : [entry.path]
    if (wasSelected) {
      const nextKinds = { ...selectedKinds.value }
      delete nextKinds[entry.path]
      selectedKinds.value = nextKinds
    } else {
      selectedKinds.value = { ...selectedKinds.value, [entry.path]: entry.kind }
    }
    return
  }
  if (isSelected(entry)) {
    selectedPaths.value = selectedPaths.value.filter((item) => item !== entry.path)
    const nextKinds = { ...selectedKinds.value }
    delete nextKinds[entry.path]
    selectedKinds.value = nextKinds
    return
  }
  selectedPaths.value = [...selectedPaths.value, entry.path]
  selectedKinds.value = { ...selectedKinds.value, [entry.path]: entry.kind }
}

function showsSelectionCheckbox(entry) {
  return props.multiple && isSelectable(entry)
}

async function loadPath(nextPath, allowFallback = true) {
  const requestedPath = String(nextPath || '').trim() || '/'
  loading.value = true
  error.value = ''
  try {
    const listing = await api.filesystem(requestedPath)
    currentPath.value = listing.path
    pathInput.value = listing.path
    parentPath.value = listing.parent || ''
    entries.value = listing.entries || []
    truncated.value = Boolean(listing.truncated)
  } catch (loadError) {
    const fallback = parentOf(requestedPath)
    if (allowFallback && fallback && fallback !== requestedPath) {
      await loadPath(fallback, false)
      return
    }
    error.value = errorMessage(loadError)
  } finally {
    loading.value = false
  }
}

function enterDirectory(entry) {
  if (entry.kind === 'directory') {
    loadPath(entry.path)
    return
  }
  toggleSelection(entry)
}

function goUp() {
  if (parentPath.value) loadPath(parentPath.value)
}

function submitPath() {
  loadPath(pathInput.value)
}

function openCreateDirectory() {
  createDirectoryOpen.value = true
  newDirectoryName.value = ''
  createDirectoryError.value = ''
}

function closeCreateDirectory() {
  if (creatingDirectory.value) return
  createDirectoryOpen.value = false
  newDirectoryName.value = ''
  createDirectoryError.value = ''
}

function validateDirectoryName(name) {
  if (!name) return '请填写目录名称。'
  if (name === '.' || name === '..' || /[\\/\x00\r\n]/.test(name)) {
    return '目录名称不能包含斜杠或特殊字符。'
  }
  if (new TextEncoder().encode(name).length > 255) {
    return '目录名称太长，请使用不超过 255 个字节的名称。'
  }
  return ''
}

async function createDirectory() {
  if (creatingDirectory.value) return
  const name = newDirectoryName.value.trim()
  const validationError = validateDirectoryName(name)
  if (validationError) {
    createDirectoryError.value = validationError
    return
  }

  creatingDirectory.value = true
  createDirectoryError.value = ''
  try {
    const created = await api.createFilesystemDirectory(currentPath.value, name)
    createDirectoryOpen.value = false
    newDirectoryName.value = ''
    await loadPath(created.path)
  } catch (createError) {
    createDirectoryError.value = errorMessage(createError)
  } finally {
    creatingDirectory.value = false
  }
}

function selectCurrentDirectory() {
  if (!currentPath.value) return
  if (props.multiple) {
    if (!selectedPaths.value.includes(currentPath.value)) {
      selectedPaths.value = [...selectedPaths.value, currentPath.value]
      selectedKinds.value = {
        ...selectedKinds.value,
        [currentPath.value]: 'directory',
      }
    }
    return
  }
  emit('select', [currentPath.value])
}

function confirmSelection() {
  if (props.selection === 'directories' && !props.multiple) {
    selectCurrentDirectory()
    return
  }
  if (!selectedPaths.value.length) return
  emit('select', [...selectedPaths.value])
}

function formatBytes(value) {
  const bytes = Number(value) || 0
  if (bytes < 1024) return `${bytes} B`
  const units = ['KB', 'MB', 'GB', 'TB']
  let size = bytes
  let unit = 'B'
  for (const nextUnit of units) {
    if (size < 1024) break
    size /= 1024
    unit = nextUnit
  }
  return `${size >= 10 ? size.toFixed(0) : size.toFixed(1)} ${unit}`
}

function formatModified(value) {
  if (!value) return ''
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? '' : date.toLocaleString()
}

onMounted(() => loadPath(props.initialPath))
</script>

<template>
  <ModalShell
    :title="title"
    description="浏览并选择服务器目录，也可以新建文件夹；不会读取文件内容，也不会修改或删除现有文件。"
    wide
    @close="$emit('close')"
  >
    <div class="path-picker">
      <form class="path-toolbar" @submit.prevent="submitPath">
        <button
          class="icon-btn"
          type="button"
          aria-label="上一级"
          title="上一级"
          :disabled="!parentPath || loading"
          @click="goUp"
        >
          <ArrowUp :size="17" />
        </button>
        <button
          class="icon-btn"
          type="button"
          aria-label="根目录"
          title="根目录"
          :disabled="loading || currentPath === '/'"
          @click="loadPath('/')"
        >
          <House :size="16" />
        </button>
        <input
          v-model="pathInput"
          class="input mono"
          aria-label="目录路径"
          placeholder="/vol1/1000"
          autocomplete="off"
          spellcheck="false"
          :disabled="loading"
        />
        <button class="btn" type="submit" :disabled="loading">前往</button>
      </form>

      <div class="path-current">
        <FolderOpen :size="15" />
        <span class="mono">{{ currentPath || '正在读取...' }}</span>
      </div>

      <div v-if="createDirectoryOpen" class="path-create">
        <div class="path-create-copy">
          <strong>新建目录</strong>
          <span>会在当前目录下建立一个新的单层文件夹。</span>
        </div>
        <form class="path-create-form" @submit.prevent="createDirectory">
          <input
            v-model="newDirectoryName"
            class="input"
            type="text"
            aria-label="新目录名称"
            placeholder="输入目录名称"
            autocomplete="off"
            :disabled="creatingDirectory"
          />
          <button class="btn primary" type="submit" :disabled="creatingDirectory">
            <LoaderCircle v-if="creatingDirectory" :size="15" class="spin" />
            <FolderPlus v-else :size="15" />
            {{ creatingDirectory ? '正在建立...' : '建立目录' }}
          </button>
          <button
            class="btn"
            type="button"
            :disabled="creatingDirectory"
            @click="closeCreateDirectory"
          >
            取消
          </button>
        </form>
        <div v-if="createDirectoryError" class="notice danger" role="alert">
          <TriangleAlert :size="16" />
          <span>{{ createDirectoryError }}</span>
        </div>
      </div>

      <div v-if="error" class="notice danger" role="alert">
        <TriangleAlert :size="16" />
        <span>{{ error }}</span>
      </div>

      <div class="file-list" :class="{ loading }">
        <div v-if="loading" class="file-list-state">
          <LoaderCircle :size="20" class="spin" />
          <span>正在读取目录...</span>
        </div>
        <template v-else-if="entries.length">
          <div
            v-for="entry in entries"
            :key="entry.path"
            class="file-row"
            :class="{ selected: isSelected(entry), muted: entry.kind === 'other' }"
          >
            <label
              v-if="showsSelectionCheckbox(entry)"
              class="selection-cell"
              :title="isSelected(entry) ? '取消选择' : '选择'"
            >
              <input
                type="checkbox"
                :checked="isSelected(entry)"
                :aria-label="isSelected(entry) ? `取消选择 ${entry.name}` : `选择 ${entry.name}`"
                @change="toggleSelection(entry)"
              />
            </label>
            <button
              class="file-main"
              type="button"
              :aria-label="entry.kind === 'directory' ? `进入 ${entry.name}` : entry.name"
              @click="enterDirectory(entry)"
            >
              <Folder v-if="entry.kind === 'directory'" :size="18" />
              <File v-else :size="17" />
              <span class="file-copy">
                <strong>{{ entry.name }}</strong>
                <small>
                  <span v-if="entry.kind === 'directory'">目录</span>
                  <span v-else-if="entry.kind === 'file'">{{ formatBytes(entry.size) }}</span>
                  <span v-else>无法读取此条目</span>
                  <span v-if="entry.modified">{{ formatModified(entry.modified) }}</span>
                  <span v-if="entry.symlink">符号链接</span>
                </small>
              </span>
            </button>
          </div>
        </template>
        <div v-else class="file-list-state">
          <Folder :size="22" />
          <span>这个目录是空的。</span>
        </div>
      </div>

      <div v-if="truncated" class="notice warning">
        <TriangleAlert :size="16" />
        <span>目录内容较多，仅显示前 1000 项。可输入更具体的路径继续浏览。</span>
      </div>
    </div>

    <template #footer>
      <button class="btn" type="button" @click="$emit('close')">取消</button>
      <button
        class="btn"
        type="button"
        :disabled="!currentPath || loading || creatingDirectory"
        @click="createDirectoryOpen ? closeCreateDirectory() : openCreateDirectory()"
      >
        <FolderPlus :size="16" />
        新建目录
      </button>
      <button
        v-if="showsCurrentDirectoryAction"
        class="btn"
        type="button"
        :disabled="!currentPath || loading"
        @click="selectCurrentDirectory"
      >
        <FolderOpen :size="16" />
        使用当前目录
      </button>
      <button
        class="btn primary"
        type="button"
        :disabled="!canConfirm"
        @click="confirmSelection"
      >
        <Check :size="16" />
        {{ confirmLabel }}
      </button>
    </template>
  </ModalShell>
</template>

<style scoped>
.path-picker {
  display: grid;
  gap: 12px;
}

.path-toolbar {
  display: grid;
  grid-template-columns: 36px 36px minmax(0, 1fr) auto;
  gap: 7px;
}

.path-current {
  min-height: 34px;
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 7px 10px;
  border: 1px solid var(--line);
  border-radius: 6px;
  background: var(--surface-2);
  color: var(--muted);
  font-size: 11px;
  overflow-wrap: anywhere;
}

.path-current svg {
  flex: none;
  color: var(--accent);
}

.path-create {
  display: grid;
  gap: 9px;
  padding: 11px;
  border: 1px solid #c7ddce;
  border-radius: 7px;
  background: var(--accent-soft);
}

.path-create-copy {
  display: grid;
  gap: 3px;
}

.path-create-copy strong {
  color: var(--ink);
  font-size: 12px;
}

.path-create-copy span {
  color: var(--muted);
  font-size: 11px;
}

.path-create-form {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto auto;
  gap: 7px;
}

.file-list {
  min-height: 300px;
  max-height: min(52vh, 520px);
  overflow-y: auto;
  border: 1px solid var(--line);
  border-radius: 7px;
  background: #fff;
}

.file-list.loading {
  overflow: hidden;
}

.file-row {
  min-height: 54px;
  display: flex;
  align-items: stretch;
  border-bottom: 1px solid #ebe7de;
  background: #fff;
}

.file-row:last-child {
  border-bottom: 0;
}

.file-row:hover {
  background: var(--surface-2);
}

.file-row.selected {
  background: var(--accent-soft);
}

.file-row.muted {
  color: var(--muted);
}

.file-main {
  min-width: 0;
  flex: 1;
  border: 0;
  background: transparent;
  color: inherit;
  padding: 9px 12px;
  display: flex;
  align-items: center;
  gap: 10px;
  text-align: left;
  cursor: pointer;
}

.selection-cell {
  width: 42px;
  flex: none;
  display: grid;
  place-items: center;
  border-right: 1px solid transparent;
}

.selection-cell input {
  width: 16px;
  height: 16px;
  margin: 0;
  accent-color: var(--accent);
  cursor: pointer;
}

.file-row.selected .selection-cell {
  border-right-color: #c7ddce;
  background: rgba(47, 111, 83, 0.08);
}

.file-main > svg {
  flex: none;
  color: var(--accent);
}

.file-copy {
  min-width: 0;
  display: grid;
  gap: 3px;
}

.file-copy strong {
  font-size: 12px;
  font-weight: 650;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.file-copy small {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 12px;
  color: var(--muted);
  font-size: 10px;
}

.file-list-state {
  min-height: 300px;
  display: grid;
  place-content: center;
  justify-items: center;
  gap: 8px;
  color: var(--muted);
  font-size: 12px;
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
  .path-toolbar {
    grid-template-columns: 36px 36px minmax(0, 1fr);
  }

  .path-toolbar .btn {
    grid-column: 1 / -1;
  }

  .path-create-form {
    grid-template-columns: 1fr;
  }

  .file-list,
  .file-list-state {
    min-height: 240px;
  }
}
</style>
