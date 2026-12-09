<script setup>
import {
  Activity,
  Camera,
  CheckCircle2,
  CircleEllipsis,
  Database,
  FileSearch,
  FolderInput,
  ListChecks,
  RefreshCw,
  Scissors,
  ShieldCheck,
  Trash2,
} from 'lucide-vue-next'
import { computed, ref, watch } from 'vue'
import EmptyState from '../components/EmptyState.vue'
import JobDetailBody from '../components/JobDetailBody.vue'
import JobProgress from '../components/JobProgress.vue'
import ModalShell from '../components/ModalShell.vue'
import StatusPill from '../components/StatusPill.vue'
import { api, errorMessage } from '../api'
import { friendlyJobMessage } from '../error-message'
import { actionLabel, formatDate, formatNumber, statusLabel } from '../format'

const props = defineProps({
  jobs: { type: Array, default: () => [] },
  repositories: { type: Array, default: () => [] },
})

const emit = defineEmits(['notify', 'refresh'])

const filter = ref('all')
const selectedID = ref('')
const cancelling = ref(false)
const deleting = ref(false)
const deleteDialog = ref(null)

const finishedStatuses = ['success', 'partial', 'failed', 'cancelled']

const finishedCount = computed(
  () => props.jobs.filter((job) => finishedStatuses.includes(job.status)).length,
)

const filteredJobs = computed(() => {
  if (filter.value === 'active') {
    return props.jobs.filter((job) => ['queued', 'running'].includes(job.status))
  }
  if (filter.value === 'finished') {
    return props.jobs.filter((job) => ['success', 'partial', 'failed', 'cancelled'].includes(job.status))
  }
  return props.jobs
})

const selectedJob = computed(() => props.jobs.find((job) => job.id === selectedID.value) || null)

const actionIcons = {
  init: Database,
  backup: Camera,
  restore: FolderInput,
  check: ShieldCheck,
  forget: Trash2,
  prune: Scissors,
}

function repositoryName(id) {
  return props.repositories.find((repository) => repository.id === id)?.name || '未知仓库'
}

function iconFor(action) {
  return actionIcons[action] || ListChecks
}

function selectJob(job) {
  selectedID.value = job.id
}

async function cancelJob() {
  if (!selectedJob.value) return
  cancelling.value = true
  try {
    await api.cancelJob(selectedJob.value.id)
    emit('notify', { type: 'success', message: '已请求取消任务。' })
    emit('refresh')
  } catch (error) {
    emit('notify', { type: 'error', message: errorMessage(error) })
  } finally {
    cancelling.value = false
  }
}

function requestDeleteJob(job) {
  deleteDialog.value = { kind: 'single', job }
}

function requestClearJobs() {
  deleteDialog.value = { kind: 'all' }
}

function closeDeleteDialog() {
  if (deleting.value) return
  deleteDialog.value = null
}

async function confirmDelete() {
  const dialog = deleteDialog.value
  if (!dialog) return
  deleting.value = true
  try {
    if (dialog.kind === 'single') {
      await api.deleteJob(dialog.job.id)
      emit('notify', { type: 'success', message: '任务记录已删除。' })
    } else {
      const result = await api.clearJobs()
      emit('notify', {
        type: 'success',
        message: `已清空 ${formatNumber(result.deleted || 0)} 条任务记录。`,
      })
    }
    selectedID.value = ''
    deleteDialog.value = null
    emit('refresh')
  } catch (error) {
    emit('notify', { type: 'error', message: errorMessage(error) })
  } finally {
    deleting.value = false
  }
}

watch(
  filteredJobs,
  (jobs) => {
    if (!selectedID.value && jobs.length) selectedID.value = jobs[0].id
    if (selectedID.value && !props.jobs.some((job) => job.id === selectedID.value)) {
      selectedID.value = jobs[0]?.id || ''
    }
  },
  { immediate: true },
)
</script>

<template>
  <div class="page">
    <header class="page-head">
      <div class="page-title">
        <h2>任务活动</h2>
        <p>查看备份、还原和维护任务的状态、进度与日志。任务历史保存在应用数据目录。</p>
      </div>
      <div class="page-actions">
        <button class="btn" type="button" @click="$emit('refresh')">
          <RefreshCw :size="16" />
          刷新
        </button>
      </div>
    </header>

    <div class="filter-row" role="group" aria-label="任务筛选">
      <button
        v-for="item in [
          ['all', '全部'],
          ['active', '进行中'],
          ['finished', '已完成'],
        ]"
        :key="item[0]"
        class="filter-chip"
        :class="{ active: filter === item[0] }"
        type="button"
        @click="filter = item[0]"
      >
        {{ item[1] }}
        <span v-if="item[0] === 'active'">
          {{ jobs.filter((job) => ['queued', 'running'].includes(job.status)).length }}
        </span>
      </button>
    </div>

    <div class="activity-layout">
      <section class="panel">
        <header class="panel-head">
          <div>
            <h3>任务记录</h3>
            <p>显示最近 {{ formatNumber(jobs.length) }} 条任务</p>
          </div>
          <button
            class="btn small"
            type="button"
            :disabled="!finishedCount || deleting"
            @click="requestClearJobs"
          >
            <Trash2 :size="15" />
            清空全部
          </button>
        </header>

        <div v-if="filteredJobs.length">
          <article
            v-for="job in filteredJobs"
            :key="job.id"
            class="activity-entry"
            :class="{ active: selectedID === job.id }"
          >
            <div class="activity-entry-head">
              <button class="activity-item" type="button" @click="selectJob(job)">
                <div class="activity-item-top">
                  <span class="activity-action-icon">
                    <component :is="iconFor(job.action)" :size="16" />
                  </span>
                  <span class="activity-copy">
                    <strong>{{ actionLabel(job.action) }} · {{ repositoryName(job.repositoryId) }}</strong>
                    <span>{{ friendlyJobMessage(job) || statusLabel(job.status) }}</span>
                  </span>
                  <StatusPill :status="job.status" />
                </div>
                <JobProgress :progress="job.progress" :status="job.status" />
                <div class="job-meta">
                  <span>{{ formatDate(job.createdAt) }}</span>
                  <span class="mono">{{ job.id }}</span>
                </div>
              </button>
              <button
                v-if="finishedStatuses.includes(job.status)"
                class="icon-btn activity-delete"
                type="button"
                :disabled="deleting"
                title="删除这条任务记录"
                aria-label="删除这条任务记录"
                @click="requestDeleteJob(job)"
              >
                <Trash2 :size="15" />
              </button>
            </div>
            <div v-if="selectedID === job.id" class="activity-inline-detail">
              <div class="inline-detail-head">
                <strong>任务详情</strong>
                <StatusPill :status="job.status" />
              </div>
              <div class="panel-body">
                <JobDetailBody
                  :job="job"
                  :cancelling="cancelling"
                  @cancel="cancelJob"
                />
              </div>
            </div>
          </article>
        </div>

        <EmptyState
          v-else
          :title="filter === 'active' ? '没有进行中的任务' : '还没有任务记录'"
          description="执行备份、还原或仓库维护后，任务会显示在这里。"
        >
          <template #icon><Activity :size="21" /></template>
        </EmptyState>
      </section>

      <aside v-if="selectedJob" class="panel job-detail-side">
        <header class="panel-head">
          <div>
            <h3>{{ actionLabel(selectedJob.action) }}</h3>
            <p>{{ repositoryName(selectedJob.repositoryId) }}</p>
          </div>
          <StatusPill :status="selectedJob.status" />
        </header>
        <div class="panel-body">
          <JobDetailBody
            :job="selectedJob"
            :cancelling="cancelling"
            @cancel="cancelJob"
          />
        </div>
      </aside>

      <aside v-else class="panel job-detail-side">
        <EmptyState title="选择一个任务" description="任务详情、进度和日志会显示在这里。">
          <template #icon><FileSearch :size="21" /></template>
        </EmptyState>
      </aside>
    </div>

    <ModalShell
      v-if="deleteDialog"
      :title="deleteDialog.kind === 'single' ? '删除任务记录' : '清空任务记录'"
      @close="closeDeleteDialog"
    >
      <div class="delete-copy">
        <div class="delete-icon"><Trash2 :size="20" /></div>
        <div>
          <strong v-if="deleteDialog.kind === 'single'">确认删除这条任务记录？</strong>
          <strong v-else>确认清空全部任务记录？</strong>
          <p v-if="deleteDialog.kind === 'single'">
            只删除这条任务的记录和日志，不会影响仓库、快照或备份任务配置。
          </p>
          <p v-else>
            会删除全部已完成的任务记录和日志；进行中的任务会保留。此操作不能撤销。
          </p>
        </div>
      </div>
      <template #footer>
        <button class="btn" type="button" :disabled="deleting" @click="closeDeleteDialog">
          取消
        </button>
        <button class="btn danger" type="button" :disabled="deleting" @click="confirmDelete">
          <Trash2 :size="16" />
          {{ deleting ? '正在删除...' : (deleteDialog.kind === 'single' ? '确认删除' : '确认清空') }}
        </button>
      </template>
    </ModalShell>
  </div>
</template>

<style scoped>
.filter-row {
  display: flex;
  gap: 6px;
  margin-bottom: 14px;
}

.filter-chip {
  min-height: 33px;
  padding: 5px 11px;
  border: 1px solid var(--line);
  border-radius: 999px;
  background: transparent;
  color: var(--muted);
  display: inline-flex;
  align-items: center;
  gap: 6px;
  cursor: pointer;
  font-size: 12px;
}

.filter-chip.active {
  background: var(--surface);
  color: var(--ink);
  border-color: var(--line-strong);
  font-weight: 650;
}

.filter-chip span {
  min-width: 18px;
  height: 18px;
  border-radius: 999px;
  display: grid;
  place-items: center;
  background: var(--surface-3);
  font-size: 10px;
}

.activity-entry-head {
  display: flex;
  align-items: flex-start;
}

.activity-entry-head .activity-item {
  flex: 1;
  min-width: 0;
}

.activity-delete {
  width: 30px;
  height: 30px;
  margin: 13px 12px 0 0;
}

.activity-delete:hover:not(:disabled) {
  color: var(--danger);
  border-color: #d8b6ad;
}

.delete-copy {
  display: flex;
  align-items: flex-start;
  gap: 12px;
}

.delete-icon {
  width: 40px;
  height: 40px;
  border-radius: 7px;
  display: grid;
  place-items: center;
  color: var(--danger);
  background: var(--danger-soft);
  flex: none;
}

.delete-copy strong {
  font-size: 14px;
}

.delete-copy p {
  color: var(--muted);
  font-size: 12px;
  line-height: 1.65;
  margin-top: 6px;
}

.activity-inline-detail {
  border-top: 1px solid var(--line);
  background: var(--surface-2);
}

.inline-detail-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 14px 16px 0;
}

.inline-detail-head strong {
  font-size: 13px;
}

.log-title {
  font-size: 12px;
  font-weight: 650;
  margin-bottom: 7px;
}

.detail-kv dd {
  margin: 0;
  min-width: 0;
  overflow-wrap: anywhere;
}

@media (max-width: 560px) {
  .activity-item-top {
    flex-wrap: wrap;
  }

  .activity-item-top > .status {
    margin-left: 42px;
  }

  .inline-detail-head {
    align-items: flex-start;
  }
}
</style>
