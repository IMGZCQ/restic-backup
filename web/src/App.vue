<script setup>
import {
  Activity,
  Archive,
  CheckCircle2,
  CircleAlert,
  DatabaseBackup,
  House,
  Info,
  Menu,
  RefreshCw,
  Settings,
  X,
} from 'lucide-vue-next'
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { api, errorMessage } from './api'
import { friendlyErrorMessage } from './error-message'
import RepositoryForm from './components/RepositoryForm.vue'
import AboutView from './views/AboutView.vue'
import ActivityView from './views/ActivityView.vue'
import DashboardView from './views/DashboardView.vue'
import RepositoriesView from './views/RepositoriesView.vue'
import RepositoryDetailView from './views/RepositoryDetailView.vue'
import SettingsView from './views/SettingsView.vue'
import { getCheckFailureNotification } from './check-guidance'
import { repositoryLocationLabel } from './repository-location'

const view = ref('dashboard')
const selectedRepositoryID = ref('')
const repositories = ref([])
const jobs = ref([])
const system = reactive({})
const loading = ref(true)
const refreshing = ref(false)
const repositoryFormOpen = ref(false)
const editingRepository = ref(null)
const repositoryConfigRevision = ref(0)
const mobileOpen = ref(false)
const toasts = ref([])
let pollTimer = null
let refreshPromise = null
let toastID = 0
let pollStopped = false
const knownJobStatuses = new Map()

const selectedRepository = computed(
  () => repositories.value.find((repository) => repository.id === selectedRepositoryID.value) || null,
)

const activeJobCount = computed(
  () => jobs.value.filter((job) => ['queued', 'running'].includes(job.status)).length,
)

const navItems = computed(() => [
  { id: 'dashboard', label: '总览', icon: House },
  { id: 'repositories', label: '备份仓库', icon: Archive, badge: repositories.value.length || '' },
  { id: 'activity', label: '任务活动', icon: Activity, badge: activeJobCount.value || '' },
  { id: 'settings', label: '设置', icon: Settings },
])

const pageTitle = computed(() => {
  if (view.value === 'repository') return selectedRepository.value?.name || '仓库'
  return {
    dashboard: '总览',
    repositories: '备份仓库',
    activity: '任务活动',
    settings: '设置',
    about: '关于',
  }[view.value]
})

const pageSubtitle = computed(() => {
  if (view.value === 'repository') return repositoryLocationLabel(selectedRepository.value)
  return {
    dashboard: '仓库式加密备份',
    repositories: '仓库与凭据配置',
    activity: '任务进度与日志',
    settings: '应用运行设置',
    about: '应用介绍与使用指南',
  }[view.value]
})

function notify({ type = 'success', message }) {
  const id = ++toastID
  const displayMessage = ['error', 'warning'].includes(type)
    ? friendlyErrorMessage(message)
    : message
  toasts.value.push({ id, type, message: displayMessage })
  window.setTimeout(() => {
    toasts.value = toasts.value.filter((toast) => toast.id !== id)
  }, 4500)
}

function updateJobNotifications(nextJobs) {
  for (const job of nextJobs) {
    const previous = knownJobStatuses.get(job.id)
    if (previous && ['queued', 'running'].includes(previous) && !['queued', 'running'].includes(job.status)) {
      if (job.status === 'success') {
        notify({ type: 'success', message: `${actionName(job.action)}任务已完成。` })
      } else if (job.status === 'partial') {
        notify({
          type: 'warning',
          message: job.warning || `${actionName(job.action)}任务部分完成，请查看任务日志。`,
        })
      } else if (job.status === 'failed') {
        const checkNotification = getCheckFailureNotification(job)
        notify(checkNotification || { type: 'error', message: job.error || `${actionName(job.action)}任务失败。` })
      }
    }
    knownJobStatuses.set(job.id, job.status)
  }
}

function actionName(action) {
  return {
    init: '仓库初始化',
    backup: '备份',
    restore: '还原',
    check: '完整性检查',
    forget: '快照清理',
    prune: '仓库整理',
  }[action] || '任务'
}

async function loadAll(initial = false) {
  if (refreshPromise) return refreshPromise
  if (initial) loading.value = true
  refreshing.value = true
  refreshPromise = Promise.all([api.system(), api.repositories(), api.jobs()])
    .then(([systemData, repositoryData, jobData]) => {
      Object.assign(system, systemData || {})
      repositories.value = repositoryData.repositories || []
      const nextJobs = jobData.jobs || []
      updateJobNotifications(nextJobs)
      jobs.value = nextJobs
      if (
        selectedRepositoryID.value &&
        !repositories.value.some((repository) => repository.id === selectedRepositoryID.value)
      ) {
        selectedRepositoryID.value = ''
        view.value = 'repositories'
      }
    })
    .catch((error) => {
      if (initial) notify({ type: 'error', message: errorMessage(error) })
    })
    .finally(() => {
      loading.value = false
      refreshing.value = false
      refreshPromise = null
    })
  return refreshPromise
}

function navigate(nextView) {
  view.value = nextView
  mobileOpen.value = false
  if (nextView !== 'repository') selectedRepositoryID.value = ''
}

function openRepository(id) {
  selectedRepositoryID.value = id
  view.value = 'repository'
  mobileOpen.value = false
}

function openCreateRepository() {
  editingRepository.value = null
  repositoryFormOpen.value = true
}

function openEditRepository(repository) {
  editingRepository.value = repository
  repositoryFormOpen.value = true
}

function closeRepositoryForm() {
  repositoryFormOpen.value = false
  editingRepository.value = null
}

function onRepositoryCreated(response) {
  closeRepositoryForm()
  notify({
    type: 'success',
    message: response?.existingRepository
      ? '已连接已有仓库。'
      : '仓库配置已创建，初始化完成后即可打开。',
  })
  loadAll()
}

async function onRepositoryUpdated() {
  closeRepositoryForm()
  notify({ type: 'success', message: '仓库配置已保存。' })
  await loadAll()
  repositoryConfigRevision.value += 1
}

async function deleteRepository(id) {
  try {
    await api.deleteRepository(id)
    notify({ type: 'success', message: '仓库配置已删除，实际备份数据未改动。' })
    if (selectedRepositoryID.value === id) {
      selectedRepositoryID.value = ''
      view.value = 'repositories'
    }
    await loadAll()
  } catch (error) {
    notify({ type: 'error', message: errorMessage(error) })
  }
}

function onJobCreated(job) {
  if (job?.id) {
    knownJobStatuses.set(job.id, job.status)
    jobs.value = [job, ...jobs.value.filter((item) => item.id !== job.id)]
  }
  loadAll()
}

function schedulePoll(delay) {
  if (pollStopped || pollTimer) return
  pollTimer = window.setTimeout(async () => {
    pollTimer = null
    await loadAll(false)
    schedulePoll(activeJobCount.value ? 750 : 2500)
  }, delay)
}

onMounted(() => {
  loadAll(true)
  schedulePoll(2500)
})

onBeforeUnmount(() => {
  pollStopped = true
  if (pollTimer) window.clearTimeout(pollTimer)
  pollTimer = null
})
</script>

<template>
  <div class="app-shell">
    <div v-if="loading" class="loading-line" aria-label="正在加载"></div>
    <div v-if="mobileOpen" class="mobile-scrim" @click="mobileOpen = false"></div>

    <aside class="sidebar" :class="{ open: mobileOpen }">
      <div class="brand">
        <div class="brand-mark"><DatabaseBackup :size="20" /></div>
        <div class="brand-copy">
          <strong>Restic Backup</strong>
          <span>仓库式加密备份</span>
        </div>
        <button class="icon-btn mobile-close" type="button" aria-label="关闭菜单" @click="mobileOpen = false">
          <X :size="18" />
        </button>
      </div>

      <nav class="nav-list" aria-label="主导航">
        <button
          v-for="item in navItems"
          :key="item.id"
          class="nav-item"
          :class="{ active: view === item.id || (view === 'repository' && item.id === 'repositories') }"
          type="button"
          @click="navigate(item.id)"
        >
          <component :is="item.icon" :size="18" />
          <span>{{ item.label }}</span>
          <span v-if="item.badge" class="nav-badge">{{ item.badge }}</span>
        </button>
      </nav>

      <div class="sidebar-foot">
        <button
          class="sidebar-about"
          :class="{ active: view === 'about' }"
          type="button"
          @click="navigate('about')"
        >
          <Info :size="16" />
          <span>关于</span>
          <small>v{{ system.version || '未知' }}</small>
        </button>
      </div>
    </aside>

    <div class="main-shell">
      <header class="topbar">
        <button class="icon-btn mobile-menu" type="button" aria-label="打开菜单" @click="mobileOpen = true">
          <Menu :size="19" />
        </button>
        <div class="topbar-title">
          <h1>{{ pageTitle }}</h1>
          <p>{{ pageSubtitle }}</p>
        </div>
        <div class="topbar-actions">
          <span class="engine-state">
            <span class="engine-dot"></span>
            <span>{{ activeJobCount ? `${activeJobCount} 个任务运行中` : '服务已连接' }}</span>
          </span>
          <button class="icon-btn" type="button" aria-label="刷新" :disabled="refreshing" @click="loadAll(false)">
            <RefreshCw :size="17" :class="{ spinning: refreshing }" />
          </button>
        </div>
      </header>

      <main>
        <DashboardView
          v-if="view === 'dashboard'"
          :system="system"
          :repositories="repositories"
          :jobs="jobs"
          @create="openCreateRepository"
          @open-repository="openRepository"
          @open-activity="navigate('activity')"
          @refresh="loadAll(false)"
        />

        <RepositoriesView
          v-else-if="view === 'repositories'"
          :repositories="repositories"
          :jobs="jobs"
          @create="openCreateRepository"
          @edit="openEditRepository"
          @open="openRepository"
          @delete="deleteRepository"
          @refresh="loadAll(false)"
        />

        <RepositoryDetailView
          v-else-if="view === 'repository' && selectedRepository"
          :repository="selectedRepository"
          :jobs="jobs"
          :config-revision="repositoryConfigRevision"
          :runtime-mode="system.runtimeMode || 'root'"
          @back="navigate('repositories')"
          @edit="openEditRepository(selectedRepository)"
          @job-created="onJobCreated"
          @notify="notify"
          @refresh="loadAll(false)"
        />

        <ActivityView
          v-else-if="view === 'activity'"
          :jobs="jobs"
          :repositories="repositories"
          @notify="notify"
          @refresh="loadAll(false)"
        />

        <SettingsView
          v-else-if="view === 'settings'"
          :system="system"
          @notify="notify"
          @refresh="loadAll(false)"
        />

        <AboutView
          v-else-if="view === 'about'"
          :system="system"
        />
      </main>
    </div>

    <RepositoryForm
      v-if="repositoryFormOpen"
      :repository="editingRepository"
      :runtime-mode="system.runtimeMode || 'root'"
      @close="closeRepositoryForm"
      @created="onRepositoryCreated"
      @updated="onRepositoryUpdated"
    />

    <div class="toast-stack" aria-live="polite">
      <div v-for="toast in toasts" :key="toast.id" class="toast" :class="toast.type">
        <CheckCircle2 v-if="toast.type === 'success'" :size="17" />
        <CircleAlert v-else :size="17" />
        <span>{{ toast.message }}</span>
      </div>
    </div>
  </div>
</template>

<style scoped>
.mobile-close {
  display: none;
  margin-left: auto;
  background: transparent;
  border-color: rgba(255, 255, 255, 0.15);
  color: var(--sidebar-text);
}

.spinning {
  animation: spin 0.8s linear infinite;
}

@keyframes spin {
  to {
    transform: rotate(360deg);
  }
}

@media (max-width: 800px) {
  .mobile-close {
    display: inline-grid;
  }
}
</style>
