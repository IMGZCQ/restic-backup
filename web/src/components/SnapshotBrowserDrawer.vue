<script setup>
import {
  ChevronLeft,
  ChevronRight,
  Clock3,
  File,
  FileDown,
  Files,
  Folder,
  FolderOpen,
  HardDriveDownload,
  LoaderCircle,
  RotateCw,
  Search,
  Server,
  Tag,
  TriangleAlert,
  X,
} from 'lucide-vue-next'
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { api, errorMessage } from '../api'
import { formatBytes, formatDate, formatNumber, shortID } from '../format'
import ModalShell from './ModalShell.vue'

const props = defineProps({
  repositoryId: { type: String, required: true },
  snapshot: { type: Object, required: true },
})

const emit = defineEmits(['close', 'restore-path'])

const PAGE_SIZE = 500
const snapshotID = ref(props.snapshot.id || props.snapshot.short_id || '')
const snapshotData = ref({ ...props.snapshot })
const loadingDetail = ref(true)
const detailError = ref('')
const entries = ref([])
const currentPath = ref('/')
const currentParent = ref('')
const offset = ref(0)
const hasMore = ref(false)
const loadingEntries = ref(false)
const entriesError = ref('')
const searchQuery = ref('')
const searchResult = ref(null)
const searching = ref(false)
const searchError = ref('')
const searchCancelled = ref(false)

let detailRequest = null
let entriesRequest = null
let searchRequest = null
let entriesRequestID = 0
let searchRequestID = 0

const breadcrumbs = computed(() => {
  const parts = String(currentPath.value || '/')
    .split('/')
    .filter(Boolean)
  const result = [{ label: '根目录', path: '/' }]
  let path = ''
  for (const part of parts) {
    path += `/${part}`
    result.push({ label: part, path })
  }
  return result
})

const activeEntries = computed(() => (
  searchResult.value ? searchResult.value.entries || [] : entries.value
))

const searchSummary = computed(() => {
  if (!searchResult.value) return ''
  const scanned = formatNumber(searchResult.value.scanned)
  const count = formatNumber((searchResult.value.entries || []).length)
  return `已扫描 ${scanned} 个条目，找到 ${count} 个结果`
})

const emptyTitle = computed(() => (
  searchResult.value ? '没有匹配的文件或文件夹' : '这个目录是空的'
))

const emptyDescription = computed(() => (
  searchResult.value
    ? '换一个关键词试试，搜索会匹配快照内的完整路径。'
    : '可以返回上一级目录，或从其他目录继续浏览。'
))

function entryID(entry) {
  return `${entry.type || 'file'}:${entry.path || entry.name}`
}

function entryName(entry) {
  return entry.name || String(entry.path || '').split('/').filter(Boolean).at(-1) || '/'
}

function entryTypeLabel(entry) {
  return entry.type === 'dir' ? '文件夹' : '文件'
}

function requestError(error) {
  if (error?.name === 'AbortError') return ''
  return errorMessage(error)
}

async function loadDetail() {
  detailRequest?.abort()
  const controller = new AbortController()
  detailRequest = controller
  loadingDetail.value = true
  detailError.value = ''
  try {
    const data = await api.snapshotDetail(props.repositoryId, snapshotID.value, {
      signal: controller.signal,
    })
    if (detailRequest !== controller) return
    if (data && typeof data === 'object') snapshotData.value = data
    if (data?.id) snapshotID.value = data.id
  } catch (error) {
    if (detailRequest !== controller) return
    detailError.value = requestError(error)
  } finally {
    if (detailRequest === controller) {
      loadingDetail.value = false
      detailRequest = null
    }
  }
}

async function loadEntries(path, append = false) {
  const requestID = ++entriesRequestID
  entriesRequest?.abort()
  const controller = new AbortController()
  entriesRequest = controller
  loadingEntries.value = true
  entriesError.value = ''
  if (!append) {
    entries.value = []
    offset.value = 0
    hasMore.value = false
  }

  try {
    const data = await api.snapshotEntries(
      props.repositoryId,
      snapshotID.value,
      path || '/',
      append ? offset.value : 0,
      PAGE_SIZE,
      { signal: controller.signal },
    )
    if (entriesRequest !== controller || requestID !== entriesRequestID) return
    const nextEntries = data?.entries || []
    entries.value = append ? [...entries.value, ...nextEntries] : nextEntries
    currentPath.value = data?.path || path || '/'
    currentParent.value = data?.parent || ''
    offset.value = Number(data?.offset || 0) + nextEntries.length
    hasMore.value = Boolean(data?.hasMore)
  } catch (error) {
    if (entriesRequest !== controller || requestID !== entriesRequestID) return
    const message = requestError(error)
    if (message) entriesError.value = message
  } finally {
    if (entriesRequest === controller) {
      loadingEntries.value = false
      entriesRequest = null
    }
  }
}

function navigateTo(path) {
  clearSearch()
  loadEntries(path)
}

function goParent() {
  if (currentParent.value) navigateTo(currentParent.value)
}

async function submitSearch() {
  const query = searchQuery.value.trim()
  if (!query) {
    clearSearch()
    return
  }
  searchRequest?.abort()
  const requestID = ++searchRequestID
  const controller = new AbortController()
  searchRequest = controller
  searching.value = true
  searchCancelled.value = false
  searchError.value = ''
  searchResult.value = null
  try {
    const result = await api.snapshotSearch(
      props.repositoryId,
      snapshotID.value,
      query,
      { signal: controller.signal },
    )
    if (searchRequest !== controller || requestID !== searchRequestID) return
    searchResult.value = {
      ...result,
      entries: Array.isArray(result?.entries) ? result.entries : [],
    }
  } catch (error) {
    if (searchRequest !== controller || requestID !== searchRequestID) return
    const message = requestError(error)
    if (message) searchError.value = message
  } finally {
    if (searchRequest === controller) {
      searching.value = false
      searchRequest = null
    }
  }
}

function cancelSearch() {
  searchRequest?.abort()
  searchRequest = null
  searchRequestID += 1
  searching.value = false
  searchCancelled.value = true
}

function clearSearch() {
  searchRequest?.abort()
  searchRequest = null
  searchRequestID += 1
  searchQuery.value = ''
  searchResult.value = null
  searchError.value = ''
  searchCancelled.value = false
  searching.value = false
}

function browseCurrentDirectory() {
  clearSearch()
  loadEntries(currentPath.value)
}

function restoreEntry(entry) {
  if (!entry?.path) return
  emit('restore-path', entry.path)
}

function downloadEntryURL(entry) {
  if (!entry?.path || entry.type === 'dir') return ''
  return api.snapshotDownloadURL(props.repositoryId, snapshotID.value, entry.path)
}

function close() {
  entriesRequest?.abort()
  searchRequest?.abort()
  detailRequest?.abort()
  emit('close')
}

onMounted(() => {
  loadDetail()
  loadEntries('/')
})

onBeforeUnmount(() => {
  detailRequest?.abort()
  entriesRequest?.abort()
  searchRequest?.abort()
})
</script>

<template>
  <ModalShell
    drawer
    title="浏览快照"
    :description="`${shortID(snapshotData.short_id || snapshotData.id || snapshotID)} · 只读文件浏览`"
    @close="close"
  >
    <div class="snapshot-browser">
      <div v-if="loadingDetail" class="browser-state compact" role="status" aria-live="polite">
        <LoaderCircle :size="18" class="spin" />
        <span>正在读取快照信息…</span>
      </div>
      <div v-else-if="detailError" class="browser-state error-state">
        <TriangleAlert :size="20" />
        <span>{{ detailError }}</span>
        <button class="btn small" type="button" @click="loadDetail">
          <RotateCw :size="14" />
          重试
        </button>
      </div>

      <div class="snapshot-meta">
        <div class="meta-item">
          <span class="meta-label">快照 ID</span>
          <code>{{ snapshotData.id || snapshotID }}</code>
        </div>
        <div class="meta-item">
          <span class="meta-label"><Clock3 :size="13" /> 创建时间</span>
          <span>{{ formatDate(snapshotData.time) }}</span>
        </div>
        <div class="meta-item">
          <span class="meta-label"><Server :size="13" /> 主机名</span>
          <span>{{ snapshotData.hostname || '未知主机' }}</span>
        </div>
        <div class="meta-item meta-item-wide">
          <span class="meta-label"><Tag :size="13" /> 标签</span>
          <div class="meta-values inline">
            <span v-for="tag in snapshotData.tags || []" :key="tag" class="tag">{{ tag }}</span>
            <span v-if="!(snapshotData.tags || []).length" class="muted">无</span>
          </div>
        </div>
      </div>

      <form class="snapshot-search" role="search" @submit.prevent="submitSearch">
        <div class="search-input-wrap">
          <Search :size="16" />
          <input
            v-model="searchQuery"
            class="input"
            type="search"
            placeholder="按快照内完整路径搜索"
            :disabled="searching"
            aria-label="搜索快照文件"
          />
        </div>
        <button class="btn small" type="submit" :disabled="searching || !searchQuery.trim()">
          <Search :size="14" />
          {{ searching ? '搜索中…' : '搜索' }}
        </button>
        <button
          v-if="searching"
          class="btn small"
          type="button"
          @click="cancelSearch"
        >
          <X :size="14" />
          取消搜索
        </button>
        <button
          v-else-if="searchResult || searchCancelled"
          class="btn small"
          type="button"
          @click="browseCurrentDirectory"
        >
          <FolderOpen :size="14" />
          返回浏览
        </button>
      </form>

      <div v-if="searchSummary" class="search-summary" role="status">
        <span>{{ searchSummary }}</span>
        <span v-if="searchResult?.truncated" class="warning-text">
          结果较多，仅显示前 {{ searchResult?.entries?.length || 0 }} 个
        </span>
      </div>
      <div v-else-if="searchCancelled" class="search-summary muted" role="status">
        搜索已取消。
      </div>
      <div v-if="searchError" class="notice danger" role="alert">
        <TriangleAlert :size="16" />
        <span>{{ searchError }}</span>
      </div>

      <div v-if="!searchResult" class="directory-nav">
        <button
          class="icon-btn"
          type="button"
          aria-label="返回上级目录"
          title="返回上级目录"
          :disabled="!currentParent || loadingEntries"
          @click="goParent"
        >
          <ChevronLeft :size="17" />
        </button>
        <div class="breadcrumbs" aria-label="当前目录">
          <template v-for="(crumb, index) in breadcrumbs" :key="crumb.path">
            <button
              class="breadcrumb"
              :class="{ current: index === breadcrumbs.length - 1 }"
              type="button"
              :disabled="loadingEntries || index === breadcrumbs.length - 1"
              @click="navigateTo(crumb.path)"
            >
              {{ crumb.label }}
            </button>
            <ChevronRight
              v-if="index < breadcrumbs.length - 1"
              :size="14"
              class="breadcrumb-separator"
            />
          </template>
        </div>
        <button
          class="btn small"
          type="button"
          :disabled="loadingEntries"
          @click="loadEntries(currentPath)"
        >
          <RotateCw :size="14" />
          刷新
        </button>
      </div>

      <div v-if="loadingEntries" class="browser-state list-state" role="status" aria-live="polite">
        <LoaderCircle :size="22" class="spin" />
        <span>正在读取目录…</span>
      </div>
      <div v-else-if="entriesError" class="browser-state error-state">
        <TriangleAlert :size="20" />
        <span>{{ entriesError }}</span>
        <button class="btn small" type="button" @click="loadEntries(currentPath)">
          <RotateCw :size="14" />
          重试
        </button>
      </div>
      <div v-else-if="activeEntries.length" class="snapshot-entry-list">
        <div
          v-for="entry in activeEntries"
          :key="entryID(entry)"
          class="snapshot-entry"
          :class="{ directory: entry.type === 'dir' }"
        >
          <button
            class="entry-main"
            type="button"
            :disabled="entry.type !== 'dir'"
            :aria-label="entry.type === 'dir' ? `打开文件夹 ${entryName(entry)}` : entryName(entry)"
            @click="entry.type === 'dir' && navigateTo(entry.path)"
          >
            <Folder v-if="entry.type === 'dir'" :size="18" />
            <File v-else :size="17" />
            <span class="entry-copy">
              <strong>{{ entryName(entry) }}</strong>
              <small>{{ entryTypeLabel(entry) }}<template v-if="entry.type !== 'dir'"> · {{ formatBytes(entry.size) }}</template></small>
            </span>
          </button>
          <code class="entry-path">{{ entry.path }}</code>
          <a
            v-if="entry.type !== 'dir'"
            class="btn small entry-download"
            :href="downloadEntryURL(entry)"
            :download="entryName(entry)"
          >
            <FileDown :size="14" />
            下载文件
          </a>
          <button
            class="btn small"
            type="button"
            @click="restoreEntry(entry)"
          >
            <HardDriveDownload :size="14" />
            还原此项
          </button>
        </div>
      </div>
      <div v-else class="browser-empty">
        <Files :size="28" />
        <strong>{{ emptyTitle }}</strong>
        <span>{{ emptyDescription }}</span>
      </div>

      <div v-if="hasMore && !searchResult" class="load-more-row">
        <button class="btn small" type="button" :disabled="loadingEntries" @click="loadEntries(currentPath, true)">
          <ChevronRight :size="14" />
          加载更多
        </button>
      </div>

      <p class="browser-note">
        浏览和搜索均为只读操作。选择文件或文件夹后，会把它作为还原的“只还原路径”。
      </p>
    </div>

    <template #footer>
      <button class="btn" type="button" @click="close">关闭</button>
    </template>
  </ModalShell>
</template>

<style scoped>
.snapshot-browser {
  display: grid;
  gap: 14px;
}

.snapshot-meta {
  display: grid;
  grid-template-columns: minmax(0, 1.2fr) minmax(0, 1fr) minmax(0, 1fr);
  gap: 10px 16px;
  padding: 13px 14px;
  border: 1px solid var(--line);
  border-radius: 7px;
  background: var(--surface-2);
}

.meta-item {
  display: grid;
  gap: 5px;
  min-width: 0;
}

.meta-item-wide {
  grid-column: span 2;
}

.meta-label {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  color: var(--muted);
  font-size: 10px;
  font-weight: 650;
}

.meta-item > code,
.meta-item > span:not(.meta-label) {
  overflow-wrap: anywhere;
  color: var(--ink);
  font-size: 11px;
}

.meta-values {
  display: grid;
  gap: 3px;
}

.meta-values.inline {
  display: flex;
  flex-wrap: wrap;
}

.snapshot-search {
  display: flex;
  align-items: center;
  gap: 7px;
}

.search-input-wrap {
  position: relative;
  flex: 1;
  min-width: 0;
}

.search-input-wrap > svg {
  position: absolute;
  left: 10px;
  top: 50%;
  transform: translateY(-50%);
  color: var(--muted);
  pointer-events: none;
}

.search-input-wrap .input {
  padding-left: 32px;
}

.search-summary {
  display: flex;
  flex-wrap: wrap;
  gap: 8px 14px;
  color: var(--muted);
  font-size: 11px;
}

.warning-text {
  color: var(--warning);
}

.directory-nav {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.breadcrumbs {
  display: flex;
  align-items: center;
  gap: 2px;
  min-width: 0;
  overflow: hidden;
}

.breadcrumb {
  min-width: 0;
  max-width: 180px;
  overflow: hidden;
  border: 0;
  background: transparent;
  color: var(--muted);
  padding: 3px 4px;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 11px;
  cursor: pointer;
}

.breadcrumb:hover:not(:disabled),
.breadcrumb.current {
  color: var(--ink);
}

.breadcrumb:disabled {
  cursor: default;
}

.breadcrumb-separator {
  flex: none;
  color: var(--faint);
}

.snapshot-entry-list {
  display: grid;
  border: 1px solid var(--line);
  border-radius: 7px;
  overflow: hidden;
}

.snapshot-entry {
  display: grid;
  grid-template-columns: minmax(170px, 1fr) minmax(120px, 1.4fr) auto auto;
  align-items: center;
  gap: 10px;
  min-width: 0;
  padding: 9px 11px;
  border-bottom: 1px solid var(--line);
  background: var(--surface);
}

.snapshot-entry:last-child {
  border-bottom: 0;
}

.snapshot-entry:hover {
  background: var(--surface-2);
}

.entry-main {
  display: flex;
  align-items: center;
  gap: 9px;
  min-width: 0;
  border: 0;
  background: transparent;
  color: var(--ink);
  padding: 0;
  text-align: left;
  cursor: pointer;
}

.entry-main:disabled {
  cursor: default;
}

.entry-main > svg {
  flex: none;
  color: var(--muted);
}

.snapshot-entry.directory .entry-main > svg {
  color: var(--accent);
}

.entry-copy {
  display: grid;
  gap: 3px;
  min-width: 0;
}

.entry-copy strong {
  overflow: hidden;
  font-size: 12px;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.entry-copy small {
  color: var(--muted);
  font-size: 10px;
}

.entry-path {
  overflow: hidden;
  color: var(--muted);
  font-size: 10px;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.snapshot-entry > button.btn {
  order: 1;
}

.snapshot-entry > a.btn {
  order: 2;
}

.browser-state,
.browser-empty {
  min-height: 120px;
  display: grid;
  place-items: center;
  align-content: center;
  gap: 7px;
  color: var(--muted);
  font-size: 12px;
  text-align: center;
}

.browser-state.compact {
  min-height: 38px;
  display: flex;
  justify-content: flex-start;
}

.browser-state.list-state {
  min-height: 160px;
}

.error-state {
  color: var(--danger);
}

.error-state .btn {
  margin-top: 3px;
}

.browser-empty {
  border: 1px dashed var(--line-strong);
  border-radius: 7px;
  background: var(--surface-2);
}

.browser-empty svg {
  color: var(--faint);
}

.browser-empty strong {
  color: var(--ink);
  font-size: 13px;
}

.load-more-row {
  display: flex;
  justify-content: center;
}

.browser-note {
  color: var(--muted);
  font-size: 11px;
  line-height: 1.6;
}

.spin {
  animation: browser-spin 0.8s linear infinite;
}

@keyframes browser-spin {
  to {
    transform: rotate(360deg);
  }
}

@media (max-width: 760px) {
  .snapshot-meta {
    grid-template-columns: 1fr 1fr;
  }

  .meta-item-wide {
    grid-column: 1 / -1;
  }

  .snapshot-search {
    flex-wrap: wrap;
  }

  .search-input-wrap {
    flex-basis: 100%;
  }

  .directory-nav {
    flex-wrap: wrap;
  }

  .breadcrumbs {
    order: 3;
    width: 100%;
    padding-left: 32px;
  }

  .snapshot-entry {
    grid-template-columns: minmax(0, 1fr) auto auto;
  }

  .entry-path {
    grid-column: 1 / -1;
    padding-left: 26px;
  }
}

@media (max-width: 520px) {
  .snapshot-meta {
    grid-template-columns: 1fr;
  }

  .meta-item-wide {
    grid-column: auto;
  }

  .snapshot-entry {
    grid-template-columns: minmax(0, 1fr);
  }

  .snapshot-entry .entry-main {
    grid-column: 1 / -1;
  }

  .snapshot-entry .btn {
    justify-self: start;
  }
}
</style>
