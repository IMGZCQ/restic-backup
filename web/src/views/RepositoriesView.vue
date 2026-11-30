<script setup>
import { computed, ref } from 'vue'
import { Archive, CirclePlus, Pencil, RefreshCw, Search, Trash2 } from 'lucide-vue-next'
import EmptyState from '../components/EmptyState.vue'
import ModalShell from '../components/ModalShell.vue'
import StatusPill from '../components/StatusPill.vue'
import { formatDate } from '../format'
import { repositoryLocationLabel } from '../repository-location'

const props = defineProps({
  repositories: { type: Array, default: () => [] },
  jobs: { type: Array, default: () => [] },
})

const emit = defineEmits(['create', 'open', 'edit', 'delete', 'refresh'])

const search = ref('')
const deleting = ref(null)
const filtered = computed(() => {
  const query = search.value.trim().toLowerCase()
  if (!query) return props.repositories
  return props.repositories.filter((repository) =>
    `${repository.name} ${repository.location}`.toLowerCase().includes(query),
  )
})

function jobForRepository(id) {
  return props.jobs.find(
    (job) => job.repositoryId === id && ['queued', 'running'].includes(job.status),
  )
}
</script>

<template>
  <div class="page">
    <header class="page-head">
      <div class="page-title">
        <h2>备份仓库</h2>
        <p>管理 restic 仓库配置。删除配置只会移除本应用保存的信息和密码文件，不会删除仓库中的实际备份数据。</p>
      </div>
      <div class="page-actions">
        <button class="btn" type="button" @click="$emit('refresh')">
          <RefreshCw :size="16" />
          刷新
        </button>
        <button class="btn primary" type="button" @click="$emit('create')">
          <CirclePlus :size="16" />
          添加仓库
        </button>
      </div>
    </header>

    <section class="panel">
      <header class="panel-head">
        <div>
          <h3>全部仓库</h3>
          <p>共 {{ repositories.length }} 个配置</p>
        </div>
        <label class="search-box">
          <Search :size="15" aria-hidden="true" />
          <span class="sr-only">搜索仓库</span>
          <input v-model="search" type="search" placeholder="搜索名称或位置" />
        </label>
      </header>

      <div v-if="filtered.length" class="table-wrap">
        <table class="data-table repositories-table">
          <thead>
            <tr>
              <th>仓库</th>
              <th>最近状态</th>
              <th>上次备份</th>
              <th>创建时间</th>
              <th aria-label="操作"></th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="repository in filtered" :key="repository.id">
              <td>
                <div class="repo-cell">
                  <div class="repo-glyph"><Archive :size="17" /></div>
                  <div class="repo-copy">
                    <div class="repo-name">{{ repository.name }}</div>
                    <span class="repo-location">{{ repositoryLocationLabel(repository) }}</span>
                  </div>
                </div>
              </td>
              <td data-label="最近状态">
                <StatusPill :status="jobForRepository(repository.id)?.status || repository.lastStatus" />
                <span v-if="jobForRepository(repository.id)" class="running-label">
                  {{ jobForRepository(repository.id).message }}
                </span>
              </td>
              <td data-label="上次备份">{{ formatDate(repository.lastBackupAt) }}</td>
              <td data-label="创建时间">{{ formatDate(repository.createdAt) }}</td>
              <td data-label="操作">
                <div class="row-actions">
                  <button
                    class="icon-btn"
                    type="button"
                    aria-label="编辑仓库信息"
                    title="编辑仓库信息"
                    :disabled="Boolean(jobForRepository(repository.id))"
                    @click="$emit('edit', repository)"
                  >
                    <Pencil :size="16" />
                  </button>
                  <button
                    class="btn small"
                    type="button"
                    :disabled="jobForRepository(repository.id)?.action === 'init'"
                    @click="$emit('open', repository.id)"
                  >
                    打开
                  </button>
                  <button
                    class="icon-btn"
                    type="button"
                    aria-label="删除仓库配置"
                    :disabled="Boolean(jobForRepository(repository.id))"
                    @click="deleting = repository"
                  >
                    <Trash2 :size="16" />
                  </button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>

      <EmptyState
        v-else
        :title="repositories.length ? '没有匹配的仓库' : '还没有备份仓库'"
        :description="repositories.length ? '换一个名称或位置关键词试试。' : '建立第一个仓库后，就可以创建快照和执行还原。'"
      >
        <button v-if="!repositories.length" class="btn primary" type="button" @click="$emit('create')">
          <CirclePlus :size="16" />
          添加仓库
        </button>
      </EmptyState>
    </section>

    <ModalShell
      v-if="deleting"
      title="删除仓库配置"
      description="这个操作不会删除远端或本机仓库中的实际备份数据。"
      @close="deleting = null"
    >
      <div class="section-stack">
        <div class="notice danger">
          <Trash2 :size="16" />
          <span>
            将移除“{{ deleting.name }}”的应用配置、保存的密码和后端环境变量。之后需要重新填写密码才能再次访问仓库。
          </span>
        </div>
        <div class="delete-location mono">{{ deleting.location }}</div>
      </div>
      <template #footer>
        <button class="btn" type="button" @click="deleting = null">取消</button>
        <button
          class="btn danger"
          type="button"
          @click="$emit('delete', deleting.id); deleting = null"
        >
          删除本地配置
        </button>
      </template>
    </ModalShell>
  </div>
</template>

<style scoped>
.search-box {
  display: flex;
  align-items: center;
  gap: 7px;
  min-width: min(260px, 40vw);
  height: 34px;
  padding: 0 10px;
  border: 1px solid var(--line);
  border-radius: 6px;
  background: var(--surface-2);
  color: var(--muted);
}

.search-box input {
  width: 100%;
  border: 0;
  outline: 0;
  background: transparent;
  font-size: 12px;
}

.repo-cell {
  display: flex;
  align-items: center;
  gap: 10px;
}

.repo-glyph {
  width: 34px;
  height: 34px;
  border-radius: 6px;
  display: grid;
  place-items: center;
  color: var(--accent);
  background: var(--accent-soft);
  flex: none;
}

.repo-copy {
  min-width: 0;
}

.repositories-table td:first-child {
  min-width: 280px;
}

.running-label {
  display: block;
  color: var(--muted);
  font-size: 10px;
  margin-top: 5px;
}

.delete-location {
  font-size: 12px;
  color: var(--muted);
  overflow-wrap: anywhere;
}

@media (max-width: 700px) {
  .panel-head {
    align-items: flex-start;
    flex-direction: column;
  }

  .search-box {
    width: 100%;
    min-width: 0;
  }

  .repositories-table,
  .repositories-table tbody,
  .repositories-table tr,
  .repositories-table td {
    display: block;
    width: 100%;
  }

  .repositories-table thead {
    display: none;
  }

  .repositories-table tr {
    padding: 12px 14px;
    border-top: 1px solid var(--line);
  }

  .repositories-table td,
  .repositories-table td:first-child {
    min-width: 0;
    padding: 6px 0;
    border: 0;
  }

  .repositories-table td:first-child {
    padding-bottom: 10px;
  }

  .repositories-table td:not(:first-child) {
    display: grid;
    grid-template-columns: 82px minmax(0, 1fr);
    align-items: center;
    gap: 10px;
  }

  .repositories-table td:not(:first-child)::before {
    content: attr(data-label);
    color: var(--muted);
    font-size: 11px;
  }

  .repositories-table td:last-child {
    display: block;
    padding-top: 9px;
  }

  .repositories-table .row-actions {
    justify-content: flex-start;
  }
}
</style>
