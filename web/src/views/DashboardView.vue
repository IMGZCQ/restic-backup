<script setup>
import { computed } from 'vue'
import {
  Archive,
  ArrowRight,
  Box,
  CirclePlus,
  Clock3,
  Database,
  HardDrive,
  ListChecks,
  RotateCw,
  ShieldCheck,
} from 'lucide-vue-next'
import EmptyState from '../components/EmptyState.vue'
import JobProgress from '../components/JobProgress.vue'
import StatusPill from '../components/StatusPill.vue'
import { friendlyJobMessage } from '../error-message'
import { actionLabel, formatBytes, formatDate, formatNumber, statusLabel } from '../format'
import { repositoryLocationLabel } from '../repository-location'

const props = defineProps({
  system: { type: Object, default: () => ({}) },
  repositories: { type: Array, default: () => [] },
  jobs: { type: Array, default: () => [] },
})

defineEmits(['create', 'open-repository', 'open-activity', 'refresh'])

const activeJobs = computed(() => props.jobs.filter((job) => ['queued', 'running'].includes(job.status)))
const latestJobs = computed(() => props.jobs.slice(0, 6))
const recentRepositories = computed(() => props.repositories.slice(0, 6))
const lastSuccessfulBackup = computed(() => {
  const values = props.repositories
    .map((repository) => repository.lastBackupAt)
    .filter(Boolean)
    .sort()
  return values.at(-1)
})
const healthyRepositories = computed(
  () => props.repositories.filter((repository) => repository.lastStatus !== 'failed').length,
)

function repositoryName(id) {
  return props.repositories.find((repository) => repository.id === id)?.name || '仓库'
}

function initializingRepository(id) {
  return props.jobs.some(
    (job) =>
      job.repositoryId === id &&
      job.action === 'init' &&
      ['queued', 'running'].includes(job.status),
  )
}
</script>

<template>
  <div class="page">
    <header class="page-head">
      <div class="page-title">
        <h2>备份总览</h2>
        <p>集中查看仓库、快照和运行中任务。所有数据由本机 restic 引擎处理，不上传到第三方服务。</p>
      </div>
      <div class="page-actions">
        <button class="btn" type="button" @click="$emit('refresh')">
          <RotateCw :size="16" />
          刷新
        </button>
        <button class="btn primary" type="button" @click="$emit('create')">
          <CirclePlus :size="16" />
          添加仓库
        </button>
      </div>
    </header>

    <section class="stats-grid" aria-label="备份概况">
      <article class="metric">
        <div class="metric-label">
          <span>仓库</span>
          <Archive :size="17" />
        </div>
        <div class="metric-value">{{ formatNumber(system.repositoryCount ?? repositories.length) }}</div>
        <div class="metric-note">{{ healthyRepositories }} 个最近无失败记录</div>
      </article>
      <article class="metric">
        <div class="metric-label">
          <span>运行中任务</span>
          <ListChecks :size="17" />
        </div>
        <div class="metric-value">{{ formatNumber(activeJobs.length) }}</div>
        <div class="metric-note">{{ activeJobs.length ? '可在活动页查看进度' : '当前没有执行中的操作' }}</div>
      </article>
      <article class="metric">
        <div class="metric-label">
          <span>最近备份</span>
          <Clock3 :size="17" />
        </div>
        <div class="metric-value metric-date">{{ formatDate(lastSuccessfulBackup, '未备份') }}</div>
        <div class="metric-note">以成功完成的备份任务为准</div>
      </article>
      <article class="metric">
        <div class="metric-label">
          <span>restic 引擎</span>
          <ShieldCheck :size="17" />
        </div>
        <div class="metric-value metric-engine">
          {{ system.resticVersion?.includes('unavailable') ? '不可用' : '已就绪' }}
        </div>
        <div class="metric-note mono">{{ system.resticVersion || '正在检测' }}</div>
      </article>
    </section>

    <div class="dashboard-grid">
      <section class="panel">
        <header class="panel-head">
          <div>
            <h3>仓库</h3>
            <p>最近配置的备份目标</p>
          </div>
          <button class="text-link" type="button" @click="$emit('open-activity')">
            查看活动
            <ArrowRight :size="13" />
          </button>
        </header>
        <div v-if="recentRepositories.length" class="table-wrap">
          <table class="data-table dashboard-repositories-table">
            <thead>
              <tr>
                <th>名称</th>
                <th>上次备份</th>
                <th>状态</th>
                <th aria-label="操作"></th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="repository in recentRepositories" :key="repository.id">
                <td>
                  <div class="repo-name">{{ repository.name }}</div>
                  <span class="repo-location">{{ repositoryLocationLabel(repository) }}</span>
                </td>
                <td data-label="上次备份">{{ formatDate(repository.lastBackupAt) }}</td>
                <td data-label="状态"><StatusPill :status="repository.lastStatus" /></td>
                <td data-label="操作">
                  <div class="row-actions">
                    <button
                      class="btn small"
                      type="button"
                      :disabled="initializingRepository(repository.id)"
                      @click="$emit('open-repository', repository.id)"
                    >
                      打开
                    </button>
                  </div>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <EmptyState
          v-else
          title="先建立一个备份仓库"
          description="仓库可以位于本机磁盘、SSH、S3、Backblaze B2、Azure 或其他 restic 支持的存储。"
        >
          <button class="btn primary" type="button" @click="$emit('create')">
            <CirclePlus :size="16" />
            添加仓库
          </button>
        </EmptyState>
      </section>

      <div class="stack">
        <section class="panel">
          <header class="panel-head">
            <div>
              <h3>最近任务</h3>
              <p>备份与维护操作</p>
            </div>
            <button class="icon-btn" type="button" aria-label="查看所有活动" @click="$emit('open-activity')">
              <ArrowRight :size="17" />
            </button>
          </header>
          <div v-if="latestJobs.length" class="job-list">
            <div v-for="job in latestJobs" :key="job.id" class="job-row">
              <div>
                <div class="job-topline">
                  <strong>{{ actionLabel(job.action) }}</strong>
                  <StatusPill :status="job.status" />
                </div>
                <div class="job-repo">{{ repositoryName(job.repositoryId) }}</div>
                <div class="job-message">{{ friendlyJobMessage(job) || statusLabel(job.status) }}</div>
                <JobProgress :progress="job.progress" :status="job.status" />
                <div class="job-meta">
                  <span>{{ formatDate(job.createdAt) }}</span>
                </div>
              </div>
            </div>
          </div>
          <EmptyState v-else title="还没有任务" description="初始化仓库或执行备份后，任务会显示在这里。">
            <template #icon><Database :size="21" /></template>
          </EmptyState>
        </section>

        <section class="panel">
          <div class="panel-body">
            <div class="notice">
              <HardDrive :size="16" />
              <span>仓库密码和云存储密钥只写入应用私有数据目录，不会返回给浏览器。</span>
            </div>
          </div>
        </section>
      </div>
    </div>
  </div>
</template>

<style scoped>
.metric-date {
  font-size: 16px;
  line-height: 1.35;
}

.metric-engine {
  font-size: 20px;
}

.metric-engine + .metric-note {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.text-link {
  display: inline-flex;
  align-items: center;
  gap: 3px;
}

@media (max-width: 700px) {
  .dashboard-repositories-table,
  .dashboard-repositories-table tbody,
  .dashboard-repositories-table tr,
  .dashboard-repositories-table td {
    display: block;
    width: 100%;
  }

  .dashboard-repositories-table thead {
    display: none;
  }

  .dashboard-repositories-table tr {
    padding: 12px 14px;
    border-top: 1px solid var(--line);
  }

  .dashboard-repositories-table td {
    padding: 6px 0;
    border: 0;
  }

  .dashboard-repositories-table td:first-child {
    padding-bottom: 10px;
  }

  .dashboard-repositories-table td:not(:first-child) {
    display: grid;
    grid-template-columns: 74px minmax(0, 1fr);
    align-items: center;
    gap: 10px;
  }

  .dashboard-repositories-table td:not(:first-child)::before {
    content: attr(data-label);
    color: var(--muted);
    font-size: 11px;
  }

  .dashboard-repositories-table td:last-child {
    display: block;
    padding-top: 9px;
  }

  .dashboard-repositories-table .row-actions {
    justify-content: flex-start;
  }
}
</style>
