<script setup>
import {
  ArrowLeft,
  CalendarClock,
  Camera,
  CheckCircle2,
  CirclePlus,
  Database,
  Eye,
  FolderInput,
  HardDriveDownload,
  History,
  Pencil,
  Play,
  RotateCw,
  ShieldCheck,
  SlidersHorizontal,
  Trash2,
  TriangleAlert,
  Wifi,
} from 'lucide-vue-next'
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import AuthorizedPathPicker from '../components/AuthorizedPathPicker.vue'
import EmptyState from '../components/EmptyState.vue'
import JobProgress from '../components/JobProgress.vue'
import ModalShell from '../components/ModalShell.vue'
import SnapshotBrowserDrawer from '../components/SnapshotBrowserDrawer.vue'
import StatusPill from '../components/StatusPill.vue'
import { api, errorMessage } from '../api'
import { friendlyErrorMessage } from '../error-message'
import {
  actionLabel,
  formatBytes,
  formatDate,
  formatNumber,
  shortID,
  splitLines,
  splitList,
} from '../format'
import { repositoryLocationLabel } from '../repository-location'
import { snapshotRestoreTarget } from '../snapshot-restore-target'

const props = defineProps({
  repository: { type: Object, required: true },
  jobs: { type: Array, default: () => [] },
  configRevision: { type: Number, default: 0 },
  runtimeMode: { type: String, default: 'root' },
})

const emit = defineEmits(['back', 'edit', 'job-created', 'notify', 'refresh'])

const tab = ref('snapshots')
const snapshots = ref([])
const tasks = ref([])
const stats = ref({})
const loadingSnapshots = ref(false)
const loadingTasks = ref(false)
const loadingStats = ref(false)
const snapshotsReady = ref(false)
const tasksReady = ref(false)
const statsReady = ref(false)
const snapshotError = ref('')
const taskError = ref('')
const statsError = ref('')
const submitting = ref('')
const maintenanceError = ref('')
const testingConnection = ref(false)
const connectionResult = ref(null)
const connectionError = ref('')
const pathPickerTarget = ref('')
const taskDialogOpen = ref(false)
const editingTaskID = ref('')
const restoreDialogOpen = ref(false)
const browserSnapshot = ref(null)
const deleteDialog = ref(null)
const pendingSnapshotDelete = ref(null)
const pendingSnapshotDeleteIDs = ref([])
const forgetConfirmOpen = ref(false)
const forgetConfirmError = ref('')
const taskFormError = ref('')
const restoreFormError = ref('')
const checkPercent = ref(10)
const watchedJobID = ref('')
const repositoryHealth = ref(null)
const loadingHealth = ref(false)
const checkingHealth = ref(false)
const healthError = ref('')
const statsRetryDelays = [350, 900]
const retryTimers = new Set()
let disposed = false
let healthTimer = null
let taskRefreshTimer = null
let snapshotRequestID = 0
let taskRequestID = 0
let statsRequestID = 0
let healthRequestID = 0
let snapshotAbortController = null
let taskAbortController = null
let statsAbortController = null

const weekdayOptions = [
  { value: 1, label: '周一' },
  { value: 2, label: '周二' },
  { value: 3, label: '周三' },
  { value: 4, label: '周四' },
  { value: 5, label: '周五' },
  { value: 6, label: '周六' },
  { value: 0, label: '周日' },
]

const retentionOptions = [
  {
    value: 'last',
    label: '按快照数量清理',
    quantityLabel: '保留最新多少份',
    example: (amount) => `填 ${amount}：保留最新 ${amount} 份快照，只清理更旧的快照。`,
    description: (amount) => `保留最新 ${amount} 份快照，更旧的快照会被删除。`,
  },
  {
    value: 'days',
    label: '清理超过指定天数的快照',
    quantityLabel: '清理多少天前的快照',
    example: (amount) => `填 ${amount}：清理超过 ${amount} 天的快照，最近 ${amount} 天内会保留。`,
    description: (amount) => `清理超过 ${amount} 天的快照；最近 ${amount} 天内的快照会保留。`,
  },
  {
    value: 'weeks',
    label: '清理超过指定星期数的快照',
    quantityLabel: '清理多少星期前的快照',
    example: (amount) => `填 ${amount}：清理超过 ${amount} 星期的快照，最近 ${amount} 星期内会保留。`,
    description: (amount) => `清理超过 ${amount} 星期的快照；最近 ${amount} 星期内的快照会保留。`,
  },
  {
    value: 'months',
    label: '清理超过指定月数的快照',
    quantityLabel: '清理多少个月前的快照',
    example: (amount) => `填 ${amount}：清理超过 ${amount} 个月的快照，最近 ${amount} 个月内会保留。`,
    description: (amount) => `清理超过 ${amount} 个月的快照；最近 ${amount} 个月内的快照会保留。`,
  },
  {
    value: 'years',
    label: '清理超过指定年数的快照',
    quantityLabel: '清理多少年前的快照',
    example: (amount) => `填 ${amount}：清理超过 ${amount} 年的快照，最近 ${amount} 年内会保留。`,
    description: (amount) => `清理超过 ${amount} 年的快照；最近 ${amount} 年内的快照会保留。`,
  },
]

function taskFormDefaults() {
  return {
    name: '',
    paths: '',
    tags: '',
    excludes: '',
    matchOnly: false,
    matchPatterns: '',
    matchCaseInsensitive: false,
    host: '',
    oneFileSystem: true,
    excludeCaches: true,
    scheduleType: 'interval',
    everyHours: 24,
    scheduleTime: '03:00',
    weekdays: [1, 2, 3, 4, 5],
    enabled: false,
    snapshotLimit: 10,
  }
}

const taskForm = reactive(taskFormDefaults())

const restoreForm = reactive({
  snapshot: '',
  snapshotLabel: '',
  target: '',
  include: '',
  exclude: '',
  overwrite: 'if-changed',
  verify: false,
})

const forgetForm = reactive({
  mode: 'last',
  amount: 5,
  prune: false,
})

const selectedRetention = computed(
  () => retentionOptions.find((option) => option.value === forgetForm.mode) || retentionOptions[0],
)

const retentionExample = computed(() => {
  const amount = Number(forgetForm.amount)
  if (!Number.isInteger(amount) || amount < 1) {
    return '输入 1 或以上的整数后，这里会显示实际清理结果。'
  }
  return selectedRetention.value.example(amount)
})

const cleanupRuleDescription = computed(() => {
  const amount = Number(forgetForm.amount)
  if (!Number.isInteger(amount) || amount < 1) return ''
  return selectedRetention.value.description(amount)
})

const activeJob = computed(() =>
  props.jobs.find(
    (job) => job.repositoryId === props.repository.id && ['queued', 'running'].includes(job.status),
  ),
)

const operationLocked = computed(() => Boolean(activeJob.value) || Boolean(submitting.value))
const refreshingData = computed(
  () => loadingSnapshots.value || loadingTasks.value || loadingStats.value,
)
const displayedSnapshots = computed(() => {
  const pendingIDs = new Set(pendingSnapshotDeleteIDs.value)
  return snapshots.value.filter((snapshot) => !pendingIDs.has(snapshot.id || snapshot.short_id))
})
const cleanupCandidateSnapshots = computed(() => {
  const amount = Number(forgetForm.amount)
  if (!Number.isInteger(amount) || amount < 1) return []
  if (forgetForm.mode === 'last') {
    return displayedSnapshots.value.slice(amount)
  }

  const cutoff = new Date()
  switch (forgetForm.mode) {
    case 'days':
      cutoff.setDate(cutoff.getDate() - amount)
      break
    case 'weeks':
      cutoff.setDate(cutoff.getDate() - amount * 7)
      break
    case 'months':
      cutoff.setMonth(cutoff.getMonth() - amount)
      break
    case 'years':
      cutoff.setFullYear(cutoff.getFullYear() - amount)
      break
    default:
      return []
  }
  return displayedSnapshots.value.filter((snapshot) => {
    const createdAt = new Date(snapshot.time)
    return !Number.isNaN(createdAt.getTime()) && createdAt < cutoff
  })
})
const cleanupRemovesAllSnapshots = computed(
  () =>
    snapshotsReady.value &&
    displayedSnapshots.value.length > 0 &&
    cleanupCandidateSnapshots.value.length === displayedSnapshots.value.length,
)
const cleanupPreview = computed(() => {
  if (!snapshotsReady.value) {
    return '正在读取快照。提交后会用仓库内的最新快照重新计算，不需要依赖页面上的预览。'
  }
  const total = displayedSnapshots.value.length
  const removing = cleanupCandidateSnapshots.value.length
  if (total === 0) return '当前仓库没有快照，执行后不会删除任何内容。'
  return `按当前快照列表预计清理 ${removing} 个，保留 ${total - removing} 个。执行时会再用最新列表确认。`
})
const totalSize = computed(() => stats.value.total_size ?? stats.value.totalSize ?? 0)
const totalFiles = computed(
  () => stats.value.total_file_count ?? stats.value.totalFileCount ?? stats.value.files_count ?? 0,
)
const snapshotCount = computed(() => {
  if (snapshotsReady.value) return displayedSnapshots.value.length
  return stats.value.snapshots_count ?? stats.value.snapshotsCount ?? 0
})

function resetTaskForm() {
  Object.assign(taskForm, taskFormDefaults())
  editingTaskID.value = ''
  taskFormError.value = ''
}

function openNewTask() {
  resetTaskForm()
  taskDialogOpen.value = true
}

function openEditTask(task) {
  resetTaskForm()
  editingTaskID.value = task.id
  Object.assign(taskForm, {
    name: task.name || '',
    paths: Array.isArray(task.paths) ? task.paths.join('\n') : '',
    tags: Array.isArray(task.tags) ? task.tags.join(', ') : '',
    excludes: Array.isArray(task.excludes) ? task.excludes.join('\n') : '',
    matchOnly: Array.isArray(task.matchPatterns) && task.matchPatterns.length > 0,
    matchPatterns: Array.isArray(task.matchPatterns) ? task.matchPatterns.join('\n') : '',
    matchCaseInsensitive: Boolean(task.matchCaseInsensitive),
    host: task.host || '',
    oneFileSystem: Boolean(task.oneFileSystem),
    excludeCaches: Boolean(task.excludeCaches),
    scheduleType: task.schedule?.type || 'interval',
    everyHours: task.schedule?.everyHours || 24,
    scheduleTime: task.schedule?.time || '03:00',
    weekdays: Array.isArray(task.schedule?.weekdays) && task.schedule.weekdays.length
      ? [...task.schedule.weekdays]
      : [1, 2, 3, 4, 5],
    enabled: Boolean(task.enabled),
    snapshotLimit: Number(task.snapshotLimit || 0),
  })
  taskDialogOpen.value = true
}

function closeTaskDialog() {
  if (submitting.value) return
  taskDialogOpen.value = false
  pathPickerTarget.value = ''
  taskFormError.value = ''
}

function selectTaskPaths(paths) {
  const merged = splitLines(taskForm.paths)
  for (const path of paths) {
    if (!merged.includes(path)) merged.push(path)
  }
  taskForm.paths = merged.join('\n')
  pathPickerTarget.value = ''
}

function selectRestoreTarget(paths) {
  if (paths[0]) restoreForm.target = paths[0]
  pathPickerTarget.value = ''
}

function toggleWeekday(value) {
  taskForm.weekdays = taskForm.weekdays.includes(value)
    ? taskForm.weekdays.filter((item) => item !== value)
    : [...taskForm.weekdays, value]
}

function taskRequestFromForm() {
  const paths = splitLines(taskForm.paths)
  const matchPatterns = splitLines(taskForm.matchPatterns)
  if (!taskForm.name.trim()) {
    throw new Error('请填写备份任务名称。')
  }
  if (!paths.length) {
    throw new Error('请至少填写一个备份源路径。')
  }
  if (taskForm.matchOnly && !matchPatterns.length) {
    throw new Error('启用只备份匹配文件后，请至少填写一条匹配规则。')
  }
  if (matchPatterns.some((pattern) => pattern.startsWith('!'))) {
    throw new Error('匹配规则不能以 ! 开头。')
  }

  let schedule
  if (taskForm.scheduleType === 'interval') {
    const everyHours = Number(taskForm.everyHours)
    if (!Number.isInteger(everyHours) || everyHours < 1 || everyHours > 8784) {
      throw new Error('间隔必须是 1 到 8784 小时之间的整数。')
    }
    schedule = { type: 'interval', everyHours }
  } else if (taskForm.scheduleType === 'daily') {
    if (!taskForm.scheduleTime) throw new Error('请选择每日执行时间。')
    schedule = { type: 'daily', time: taskForm.scheduleTime }
  } else {
    if (!taskForm.scheduleTime) throw new Error('请选择每周执行时间。')
    if (!taskForm.weekdays.length) throw new Error('请至少选择一个执行日。')
    schedule = {
      type: 'weekly',
      time: taskForm.scheduleTime,
      weekdays: [...taskForm.weekdays].sort((left, right) => left - right),
    }
  }

  const snapshotLimit = Number(taskForm.snapshotLimit)
  if (!Number.isInteger(snapshotLimit) || snapshotLimit < 0 || snapshotLimit > 10000) {
    throw new Error('快照上限必须是 0 到 10000 之间的整数。')
  }

  return {
    name: taskForm.name.trim(),
    paths,
    tags: splitList(taskForm.tags),
    excludes: splitLines(taskForm.excludes),
    matchPatterns: taskForm.matchOnly ? matchPatterns : [],
    matchCaseInsensitive: taskForm.matchOnly && Boolean(taskForm.matchCaseInsensitive),
    host: taskForm.host.trim(),
    oneFileSystem: Boolean(taskForm.oneFileSystem),
    excludeCaches: Boolean(taskForm.excludeCaches),
    schedule,
    enabled: Boolean(taskForm.enabled),
    snapshotLimit,
  }
}

async function saveTask() {
  taskFormError.value = ''
  let body
  try {
    body = taskRequestFromForm()
  } catch (error) {
    taskFormError.value = errorMessage(error)
    return
  }

  submitting.value = editingTaskID.value ? 'task-update' : 'task-create'
  try {
    if (editingTaskID.value) {
      await api.updateTask(props.repository.id, editingTaskID.value, body)
      emit('notify', { type: 'success', message: '备份任务已保存。' })
    } else {
      await api.createTask(props.repository.id, body)
      emit('notify', { type: 'success', message: '备份任务已创建。' })
    }
    tab.value = 'tasks'
    taskDialogOpen.value = false
    await loadTasks(false)
  } catch (error) {
    taskFormError.value = errorMessage(error)
  } finally {
    submitting.value = ''
  }
}

function taskPayload(task, enabled = task.enabled) {
  return {
    name: task.name,
    paths: [...(task.paths || [])],
    tags: [...(task.tags || [])],
    excludes: [...(task.excludes || [])],
    matchPatterns: [...(task.matchPatterns || [])],
    matchCaseInsensitive: Boolean(task.matchCaseInsensitive),
    host: task.host || '',
    oneFileSystem: Boolean(task.oneFileSystem),
    excludeCaches: Boolean(task.excludeCaches),
    schedule: {
      type: task.schedule?.type,
      everyHours: task.schedule?.everyHours || 0,
      time: task.schedule?.time || '',
      weekdays: [...(task.schedule?.weekdays || [])],
    },
    enabled,
    snapshotLimit: Number(task.snapshotLimit || 0),
  }
}

function taskFilterLabel(task) {
  const patterns = Array.isArray(task.matchPatterns) ? task.matchPatterns : []
  if (!patterns.length) return '备份全部文件'
  const caseSuffix = task.matchCaseInsensitive ? '（不区分大小写）' : ''
  return `仅匹配：${patterns.join('、')}${caseSuffix}`
}

async function toggleTask(task, enabled) {
  if (operationLocked.value) return
  submitting.value = `toggle:${task.id}`
  maintenanceError.value = ''
  try {
    await api.updateTask(props.repository.id, task.id, taskPayload(task, enabled))
    emit('notify', {
      type: 'success',
      message: enabled ? '已启用定时备份。' : '已停用定时备份。',
    })
    await loadTasks(false)
  } catch (error) {
    emit('notify', { type: 'error', message: errorMessage(error) })
    await loadTasks(false)
  } finally {
    submitting.value = ''
  }
}

function watchJob(job) {
  if (job?.id) watchedJobID.value = job.id
}

async function runTask(task) {
  if (operationLocked.value) return
  submitting.value = `run:${task.id}`
  try {
    const job = await api.runTask(props.repository.id, task.id)
    watchJob(job)
    emit('job-created', job)
    emit('notify', { type: 'success', message: `备份任务“${task.name}”已开始执行。` })
  } catch (error) {
    emit('notify', { type: 'error', message: errorMessage(error) })
  } finally {
    submitting.value = ''
  }
}

function openRestore(snapshot, selectedPath = '') {
  Object.assign(restoreForm, {
    snapshot: snapshot.id || snapshot.short_id || '',
    snapshotLabel: `${shortID(snapshot.short_id || snapshot.id)} · ${formatDate(snapshot.time)} · ${snapshot.hostname || '未知主机'}`,
    target: snapshotRestoreTarget(snapshot, selectedPath),
    include: selectedPath || '',
    exclude: '',
    overwrite: 'if-changed',
    verify: false,
  })
  restoreFormError.value = ''
  restoreDialogOpen.value = true
}

function openSnapshotBrowser(snapshot) {
  browserSnapshot.value = snapshot
}

function closeSnapshotBrowser() {
  browserSnapshot.value = null
}

function restoreSnapshotPath(path) {
  const snapshot = browserSnapshot.value
  browserSnapshot.value = null
  if (snapshot && path) openRestore(snapshot, path)
}

function closeRestoreDialog() {
  if (submitting.value) return
  restoreDialogOpen.value = false
  pathPickerTarget.value = ''
  restoreFormError.value = ''
}

async function submitRestore() {
  restoreFormError.value = ''
  if (!restoreForm.target.trim()) {
    restoreFormError.value = '请填写还原目标目录。'
    return
  }
  const includes = splitLines(restoreForm.include)
  const excludes = splitLines(restoreForm.exclude)
  if (includes.length && excludes.length) {
    restoreFormError.value = '还原包含路径和排除路径不能同时填写。'
    return
  }

  submitting.value = 'restore'
  try {
    const job = await api.restore(props.repository.id, {
      snapshot: restoreForm.snapshot,
      target: restoreForm.target.trim(),
      include: includes,
      exclude: excludes,
      overwrite: restoreForm.overwrite,
      verify: Boolean(restoreForm.verify),
    })
    watchJob(job)
    emit('job-created', job)
    emit('notify', { type: 'success', message: '还原任务已开始。' })
    restoreDialogOpen.value = false
  } catch (error) {
    restoreFormError.value = errorMessage(error)
  } finally {
    submitting.value = ''
  }
}

function openDeleteDialog(kind, item) {
  deleteDialog.value = {
    kind,
    id: item.id || item.short_id || '',
    name: kind === 'task' ? item.name : shortID(item.short_id || item.id),
  }
}

function closeDeleteDialog() {
  if (submitting.value) return
  deleteDialog.value = null
}

async function confirmDelete() {
  if (!deleteDialog.value || operationLocked.value) return
  const target = deleteDialog.value
  deleteDialog.value = null
  if (target.kind === 'task') {
    const previousTasks = tasks.value
    tasks.value = previousTasks.filter((task) => task.id !== target.id)
    submitting.value = 'delete:task'
    try {
      await api.deleteTask(props.repository.id, target.id)
      emit('notify', {
        type: 'success',
        message: '备份任务已删除；它此前生成的快照仍然保留。',
      })
      await loadTasks(false)
    } catch (error) {
      tasks.value = previousTasks
      emit('notify', { type: 'error', message: errorMessage(error) })
    } finally {
      submitting.value = ''
    }
    return
  }

  pendingSnapshotDeleteIDs.value = [...new Set([...pendingSnapshotDeleteIDs.value, target.id])]
  submitting.value = `delete:snapshot:${target.id}`
  try {
    const job = await api.deleteSnapshot(props.repository.id, target.id)
    pendingSnapshotDelete.value = {
      jobID: job.id,
      snapshotID: target.id,
      name: target.name,
    }
    watchJob(job)
    emit('job-created', job)
  } catch (error) {
    pendingSnapshotDeleteIDs.value = pendingSnapshotDeleteIDs.value.filter((id) => id !== target.id)
    emit('notify', { type: 'error', message: errorMessage(error) })
  } finally {
    submitting.value = ''
  }
}

async function submitCheck() {
  maintenanceError.value = ''
  submitting.value = 'check'
  try {
    const job = await api.check(props.repository.id, {
      readDataPercent: Number(checkPercent.value),
    })
    watchJob(job)
    emit('job-created', job)
    emit('notify', { type: 'success', message: '完整性检查已开始。' })
  } catch (error) {
    maintenanceError.value = errorMessage(error)
  } finally {
    submitting.value = ''
  }
}

function validateForgetForm() {
  maintenanceError.value = ''
  const amount = Number(forgetForm.amount)
  if (!Number.isInteger(amount) || amount < 1 || amount > 10000) {
    maintenanceError.value = '清理数量要填写 1 到 10000 的整数。'
    return false
  }
  if (!retentionOptions.some((option) => option.value === forgetForm.mode)) {
    maintenanceError.value = '请选择一种清理方式。'
    return false
  }
  return true
}

function openForgetConfirm() {
  forgetConfirmError.value = ''
  if (!validateForgetForm()) return
  forgetConfirmOpen.value = true
}

function closeForgetConfirm() {
  if (submitting.value) return
  forgetConfirmOpen.value = false
  forgetConfirmError.value = ''
}

async function submitForget() {
  if (operationLocked.value) return
  forgetConfirmError.value = ''
  if (!validateForgetForm()) {
    forgetConfirmError.value = maintenanceError.value
    return
  }
  const amount = Number(forgetForm.amount)
  submitting.value = 'forget'
  try {
    const payload = {
      mode: forgetForm.mode,
      amount,
      prune: Boolean(forgetForm.prune),
    }
    const job = await api.forget(props.repository.id, payload)
    watchJob(job)
    emit('job-created', job)
    emit('notify', { type: 'success', message: '旧快照清理已开始执行。' })
    forgetConfirmOpen.value = false
  } catch (error) {
    maintenanceError.value = errorMessage(error)
    forgetConfirmError.value = maintenanceError.value
  } finally {
    submitting.value = ''
  }
}

async function submitPrune() {
  maintenanceError.value = ''
  submitting.value = 'prune'
  try {
    const job = await api.prune(props.repository.id)
    watchJob(job)
    emit('job-created', job)
    emit('notify', { type: 'success', message: '回收空间任务已开始。' })
  } catch (error) {
    maintenanceError.value = errorMessage(error)
  } finally {
    submitting.value = ''
  }
}

async function testConnection(quiet = false) {
  testingConnection.value = true
  connectionResult.value = null
  connectionError.value = ''
  try {
    connectionResult.value = await api.testRepository(props.repository.id)
    if (!quiet) {
      const message = connectionResult.value.status === 'uninitialized'
        ? 'SSH 已连通，但目标仓库尚未初始化。'
        : '仓库连接测试通过。'
      emit('notify', { type: 'success', message })
    }
  } catch (error) {
    connectionError.value = errorMessage(error)
    if (!quiet) {
      emit('notify', { type: 'error', message: connectionError.value })
    }
  } finally {
    testingConnection.value = false
  }
}

async function initializeRepository() {
  submitting.value = 'init'
  try {
    const job = await api.initializeRepository(props.repository.id)
    watchJob(job)
    emit('job-created', job)
    emit('notify', { type: 'success', message: '仓库初始化已开始。' })
  } catch (error) {
    emit('notify', { type: 'error', message: errorMessage(error) })
  } finally {
    submitting.value = ''
  }
}

function waitForRetry(delay) {
  return new Promise((resolve) => {
    const timer = window.setTimeout(() => {
      retryTimers.delete(timer)
      resolve()
    }, delay)
    retryTimers.add(timer)
  })
}

async function loadStatsWithRetry(requestID, signal) {
  let lastError
  for (let attempt = 0; attempt <= statsRetryDelays.length; attempt += 1) {
    if (disposed || requestID !== statsRequestID) return null
    try {
      const result = await api.stats(props.repository.id, { signal })
      if (disposed || requestID !== statsRequestID) return null
      return result
    } catch (error) {
      if (disposed || requestID !== statsRequestID) return null
      lastError = error
      if (attempt === statsRetryDelays.length) break
      await waitForRetry(statsRetryDelays[attempt])
    }
  }
  throw lastError
}

async function loadSnapshots(showLoading = true) {
  const requestID = ++snapshotRequestID
  snapshotAbortController?.abort()
  const controller = new AbortController()
  snapshotAbortController = controller
  if (showLoading || snapshotsReady.value) loadingSnapshots.value = true
  snapshotError.value = ''
  try {
    const result = await api.snapshots(props.repository.id, { signal: controller.signal })
    if (disposed || requestID !== snapshotRequestID) return
    snapshots.value = result.snapshots || []
    snapshotsReady.value = true
  } catch (error) {
    if (disposed || requestID !== snapshotRequestID || error?.name === 'AbortError') return
    snapshotError.value = errorMessage(error)
  } finally {
    if (!disposed && requestID === snapshotRequestID) {
      loadingSnapshots.value = false
      snapshotAbortController = null
    }
  }
}

async function loadTasks(showLoading = true, silent = false) {
  if (silent && taskAbortController) return
  const requestID = ++taskRequestID
  taskAbortController?.abort()
  const controller = new AbortController()
  taskAbortController = controller
  if (!silent && (showLoading || tasksReady.value)) loadingTasks.value = true
  if (!silent) taskError.value = ''
  try {
    const result = await api.tasks(props.repository.id, { signal: controller.signal })
    if (disposed || requestID !== taskRequestID) return
    tasks.value = result.tasks || []
    tasksReady.value = true
    taskError.value = ''
  } catch (error) {
    if (disposed || requestID !== taskRequestID || error?.name === 'AbortError') return
    if (!silent) taskError.value = errorMessage(error)
  } finally {
    if (!disposed && requestID === taskRequestID) {
      if (!silent) loadingTasks.value = false
      taskAbortController = null
    }
  }
}

async function loadStats(showLoading = true) {
  const requestID = ++statsRequestID
  statsAbortController?.abort()
  const controller = new AbortController()
  statsAbortController = controller
  if (showLoading) loadingStats.value = true
  statsError.value = ''
  try {
    const result = await loadStatsWithRetry(requestID, controller.signal)
    if (disposed || requestID !== statsRequestID || result === null) return
    stats.value = result || {}
    statsReady.value = true
  } catch (error) {
    if (disposed || requestID !== statsRequestID || error?.name === 'AbortError') return
    statsError.value = errorMessage(error)
  } finally {
    if (!disposed && requestID === statsRequestID) {
      loadingStats.value = false
      statsAbortController = null
    }
  }
}

function applyRepositoryHealth(repositories) {
  const match = (Array.isArray(repositories) ? repositories : []).find(
    (item) => item.repositoryId === props.repository.id,
  )
  if (!match) {
    repositoryHealth.value = null
    return false
  }
  repositoryHealth.value = match
  return true
}

async function loadHealth(force = false) {
  if (disposed) return false
  const requestID = ++healthRequestID
  if (force) checkingHealth.value = true
  else loadingHealth.value = true
  healthError.value = ''
  try {
    const response = force
      ? await api.checkRepositoriesHealth()
      : await api.repositoriesHealth()
    if (disposed || requestID !== healthRequestID) return false
    return applyRepositoryHealth(response?.repositories)
  } catch (error) {
    if (disposed || requestID !== healthRequestID) return false
    healthError.value = errorMessage(error)
    return false
  } finally {
    if (!disposed && requestID === healthRequestID) {
      loadingHealth.value = false
      checkingHealth.value = false
    }
  }
}

async function checkHealthNow() {
  const found = await loadHealth(true)
  if (found) {
    emit('notify', { type: 'success', message: '仓库健康检查已完成。' })
    return
  }
  if (!healthError.value) {
    emit('notify', { type: 'error', message: '健康检查未返回当前仓库结果。' })
  }
}

function refreshRepository() {
  void loadData()
  void loadHealth(false)
}

async function loadData(showLoading = true) {
  await Promise.allSettled([
    loadSnapshots(showLoading),
    loadTasks(showLoading),
    loadStats(showLoading),
  ])
}

function scheduleLabel(schedule) {
  if (!schedule) return '未设置'
  if (schedule.type === 'interval') {
    const hours = Number(schedule.everyHours || 0)
    return hours > 0 && hours % 24 === 0 ? `每 ${hours / 24} 天` : `每 ${hours} 小时`
  }
  if (schedule.type === 'daily') return `每天 ${schedule.time}`
  if (schedule.type === 'weekly') {
    const names = weekdayOptions
      .filter((item) => (schedule.weekdays || []).includes(item.value))
      .map((item) => item.label)
      .join('、')
    return `每${names} ${schedule.time}`
  }
  return '未设置'
}

function taskStatus(task) {
  if (activeJob.value?.taskId === task.id) return activeJob.value.status
  return task.lastStatus || ''
}

function taskStatusLabel(status) {
  return {
    success: '成功',
    partial: '部分成功',
    failed: '失败',
    running: '运行中',
    queued: '等待中',
    cancelled: '已取消',
    skipped: '已跳过',
  }[status] || '尚未运行'
}

function healthStatusLabel(status) {
  return {
    healthy: '可访问',
    unreachable: '不可访问',
    busy: '任务执行中',
    unknown: '等待检查',
  }[status] || '等待检查'
}

function healthStatusClass(status) {
  return {
    healthy: 'healthy',
    unreachable: 'unreachable',
    busy: 'busy',
    unknown: 'unknown',
  }[status] || 'unknown'
}

function healthDaysLabel(health) {
  if (!health?.lastSuccessfulBackupAt) return '尚无成功备份'
  const days = Number(health.daysSinceLastSuccess)
  if (!Number.isFinite(days) || days < 0) return '暂无统计'
  if (days === 0) return '今天'
  return `${Math.floor(days)} 天前`
}

function clearPendingSnapshotDelete(snapshotID) {
  pendingSnapshotDeleteIDs.value = pendingSnapshotDeleteIDs.value.filter(
    (id) => id !== snapshotID,
  )
}

async function refreshAfterJob(job) {
  const action = job?.action
  const refreshes = []
  if (['backup', 'forget', 'init'].includes(action)) refreshes.push(loadSnapshots(false))
  if (['backup', 'forget', 'prune', 'init'].includes(action)) refreshes.push(loadStats(false))
  if (['backup', 'init'].includes(action)) refreshes.push(loadTasks(false))
  refreshes.push(loadHealth(false))
  if (action === 'init') refreshes.push(testConnection(true))
  await Promise.allSettled(refreshes)
}

watch(
  () => props.repository.id,
  async () => {
    tab.value = 'snapshots'
    snapshots.value = []
    tasks.value = []
    stats.value = {}
    loadingSnapshots.value = false
    loadingTasks.value = false
    loadingStats.value = false
    snapshotsReady.value = false
    tasksReady.value = false
    statsReady.value = false
    snapshotError.value = ''
    taskError.value = ''
    statsError.value = ''
    connectionResult.value = null
    connectionError.value = ''
    taskDialogOpen.value = false
    restoreDialogOpen.value = false
    browserSnapshot.value = null
    deleteDialog.value = null
    pendingSnapshotDelete.value = null
    pendingSnapshotDeleteIDs.value = []
    forgetConfirmOpen.value = false
    forgetConfirmError.value = ''
    repositoryHealth.value = null
    loadingHealth.value = false
    checkingHealth.value = false
    healthError.value = ''
    await Promise.allSettled([loadData(), loadHealth(false)])
  },
)

watch(
  () => props.configRevision,
  async (revision, previousRevision) => {
    if (revision === previousRevision) return
    await Promise.allSettled([loadData(false), loadHealth(false), testConnection(true)])
  },
)

watch(
  () => tab.value,
  (currentTab) => {
    if (currentTab === 'tasks') void loadTasks(false, true)
  },
)

watch(
  () => props.jobs,
  async (jobs) => {
    if (disposed || !watchedJobID.value) return
    const watched = jobs.find((job) => job.id === watchedJobID.value)
    if (!watched || !['success', 'partial', 'failed', 'cancelled'].includes(watched.status)) return

    const pendingDelete = pendingSnapshotDelete.value
    if (pendingDelete?.jobID === watched.id) {
      if (watched.status === 'success') {
        snapshots.value = snapshots.value.filter(
          (snapshot) => (snapshot.id || snapshot.short_id) !== pendingDelete.snapshotID,
        )
        emit('notify', { type: 'success', message: '快照已删除。' })
      } else {
        const message = friendlyErrorMessage(watched.error || watched.message || '')
        emit('notify', {
          type: 'error',
          message: message || '快照删除失败，请到活动记录查看详情。',
        })
      }
      clearPendingSnapshotDelete(pendingDelete.snapshotID)
      pendingSnapshotDelete.value = null
    }

    watchedJobID.value = ''
    await refreshAfterJob(watched)
  },
  { deep: true },
)

onMounted(() => {
  void loadData()
  void loadHealth(false)
  healthTimer = window.setInterval(() => {
    if (document.visibilityState === 'visible') void loadHealth(false)
  }, 60000)
  taskRefreshTimer = window.setInterval(() => {
    if (tab.value === 'tasks' && document.visibilityState === 'visible' && !submitting.value) {
      void loadTasks(false, true)
    }
  }, 3000)
})
onBeforeUnmount(() => {
  disposed = true
  snapshotRequestID += 1
  taskRequestID += 1
  statsRequestID += 1
  healthRequestID += 1
  snapshotAbortController?.abort()
  taskAbortController?.abort()
  statsAbortController?.abort()
  snapshotAbortController = null
  taskAbortController = null
  statsAbortController = null
  for (const timer of retryTimers) window.clearTimeout(timer)
  retryTimers.clear()
  if (healthTimer) window.clearInterval(healthTimer)
  healthTimer = null
  if (taskRefreshTimer) window.clearInterval(taskRefreshTimer)
  taskRefreshTimer = null
})
</script>

<template>
  <div class="page">
    <button class="back-link" type="button" @click="$emit('back')">
      <ArrowLeft :size="15" />
      返回仓库
    </button>

    <header class="repo-header">
      <div>
        <h2>{{ repository.name }}</h2>
        <span class="repo-location">{{ repositoryLocationLabel(repository) }}</span>
        <div class="repo-meta-strip">
          <span><Database :size="14" />{{ shortID(repository.id, '仓库') }}</span>
          <span><StatusPill :status="activeJob?.status || repository.lastStatus" /></span>
          <span><History :size="14" />上次备份 {{ formatDate(repository.lastBackupAt) }}</span>
        </div>
      </div>
      <div class="page-actions">
        <button
          class="btn"
          type="button"
          :disabled="refreshingData || loadingHealth"
          @click="refreshRepository()"
        >
          <RotateCw
            :size="16"
            :class="{ 'loading-spinner': refreshingData || loadingHealth }"
          />
          刷新数据
        </button>
        <button
          class="btn"
          type="button"
          :disabled="testingConnection"
          @click="testConnection"
        >
          <Wifi :size="16" />
          {{ testingConnection ? '正在测试...' : '连接测试' }}
        </button>
        <button class="btn" type="button" :disabled="operationLocked" @click="$emit('edit')">
          <Pencil :size="16" />
          编辑仓库
        </button>
        <button class="btn primary" type="button" :disabled="Boolean(submitting)" @click="openNewTask">
          <CirclePlus :size="16" />
          新建备份任务
        </button>
      </div>
    </header>

    <div
      v-if="connectionResult?.status === 'uninitialized'"
      class="notice warning connection-notice connection-warning"
      role="status"
    >
      <TriangleAlert :size="16" />
      <div class="connection-copy">
        <strong>SSH 连接成功，但目标路径尚未初始化</strong>
        <span v-if="connectionResult.endpoint">端点：{{ connectionResult.endpoint }}</span>
        <span v-if="connectionResult.sftpPath">仓库路径：{{ connectionResult.sftpPath }}</span>
        <span>初始化只会创建 restic 仓库结构，不会覆盖普通文件。</span>
      </div>
      <button class="btn small" type="button" :disabled="operationLocked" @click="initializeRepository">
        <CirclePlus :size="14" />
        {{ submitting === 'init' ? '正在提交...' : '初始化仓库' }}
      </button>
    </div>
    <div v-else-if="connectionResult" class="notice connection-notice" role="status">
      <CheckCircle2 :size="16" />
      <span>
        连接测试通过
        <template v-if="connectionResult.endpoint"> · 端点 {{ connectionResult.endpoint }}</template>
        <template v-if="connectionResult.sftpPath"> · 仓库路径 {{ connectionResult.sftpPath }}</template>
      </span>
    </div>
    <div v-if="connectionError" class="notice danger connection-notice" role="alert">
      <TriangleAlert :size="16" />
      <span>{{ connectionError }}</span>
    </div>

    <section
      class="repo-health-panel"
      :class="{ overdue: repositoryHealth?.overdue }"
      aria-labelledby="repo-health-title"
    >
      <header class="repo-health-head">
        <div class="repo-health-title">
          <span class="repo-health-icon">
            <ShieldCheck :size="17" />
          </span>
          <div>
            <h3 id="repo-health-title">备份健康</h3>
            <p v-if="repositoryHealth">
              检查于 {{ formatDate(repositoryHealth.checkedAt, '尚未检查') }}
            </p>
            <p v-else>正在读取备份状态</p>
          </div>
          <span
            v-if="repositoryHealth"
            class="repo-health-state"
            :class="healthStatusClass(repositoryHealth.status)"
          >
            {{ healthStatusLabel(repositoryHealth.status) }}
          </span>
        </div>
        <button
          class="btn small"
          type="button"
          :disabled="checkingHealth || loadingHealth"
          @click="checkHealthNow"
        >
          <RotateCw :size="14" :class="{ 'loading-spinner': checkingHealth }" />
          {{ checkingHealth ? '检查中...' : '立即检查' }}
        </button>
      </header>

      <div
        v-if="loadingHealth && !repositoryHealth"
        class="repo-health-loading"
        role="status"
        aria-live="polite"
      >
        <RotateCw :size="18" class="loading-spinner" />
        <span>正在检查仓库可访问性和备份状态...</span>
      </div>

      <div v-else-if="repositoryHealth" class="repo-health-content">
        <div class="repo-health-metrics">
          <div class="repo-health-metric">
            <span>最近成功备份</span>
            <strong>{{ formatDate(repositoryHealth.lastSuccessfulBackupAt, '尚无成功备份') }}</strong>
            <small>{{ healthDaysLabel(repositoryHealth) }}</small>
          </div>
          <div class="repo-health-metric">
            <span>下次计划</span>
            <strong>{{ formatDate(repositoryHealth.nextScheduledRunAt, '未安排') }}</strong>
            <small>按已启用备份任务计算</small>
          </div>
          <div class="repo-health-metric">
            <span>最近执行</span>
            <strong>{{ taskStatusLabel(repositoryHealth.lastBackupStatus) }}</strong>
            <small v-if="repositoryHealth.consecutiveFailures > 0">
              连续失败 {{ repositoryHealth.consecutiveFailures }} 次
            </small>
            <small v-else>没有连续失败</small>
          </div>
        </div>

        <div v-if="repositoryHealth.overdue" class="repo-health-alert" role="status">
          <CalendarClock :size="16" />
          <span>备份已超过健康阈值，请检查仓库连接和备份任务计划。</span>
        </div>
        <div
          v-if="repositoryHealth.lastBackupError || repositoryHealth.error"
          class="repo-health-error"
          role="alert"
        >
          <TriangleAlert :size="16" />
          <span>{{ friendlyErrorMessage(repositoryHealth.lastBackupError || repositoryHealth.error) }}</span>
        </div>
      </div>

      <div v-if="healthError" class="repo-health-error" role="alert">
        <TriangleAlert :size="16" />
        <span>{{ healthError }}</span>
      </div>
    </section>

    <section class="summary-row" aria-label="仓库摘要">
      <div class="summary-cell">
        <span>快照</span>
        <strong v-if="snapshotsReady || statsReady">{{ formatNumber(snapshotCount) }}</strong>
        <strong v-else class="summary-loading">
          <RotateCw :size="14" class="loading-spinner" />
          读取中
        </strong>
      </div>
      <div class="summary-cell">
        <span>备份任务</span>
        <strong v-if="tasksReady">{{ formatNumber(tasks.length) }}</strong>
        <strong v-else class="summary-loading">
          <RotateCw :size="14" class="loading-spinner" />
          读取中
        </strong>
      </div>
      <div class="summary-cell">
        <span>仓库数据</span>
        <strong v-if="statsReady">{{ formatBytes(totalSize) }}</strong>
        <strong v-else-if="loadingStats" class="summary-loading">
          <RotateCw :size="14" class="loading-spinner" />
          统计中
        </strong>
        <strong v-else :title="statsError">暂不可用</strong>
        <small v-if="statsReady">{{ formatNumber(totalFiles) }} 个文件</small>
        <small v-else-if="statsError">统计暂时无法读取</small>
        <small v-else>正在读取统计</small>
      </div>
    </section>

    <div v-if="statsError" class="notice warning data-notice" role="status">
      <TriangleAlert :size="16" />
      <span>仓库统计暂时无法读取，不影响快照与备份任务操作。{{ statsError }}</span>
    </div>

    <section v-if="activeJob" class="panel active-job-panel">
      <div class="active-job-copy">
        <div class="activity-action-icon"><RotateCw :size="17" /></div>
        <div>
          <div class="job-topline">
            <strong>
              {{ activeJob.taskName || actionLabel(activeJob.action) }}{{ activeJob.status === 'queued' ? '等待执行' : '正在执行' }}
            </strong>
            <StatusPill :status="activeJob.status" />
          </div>
          <div class="job-message">{{ activeJob.message || '任务正在处理，请稍候。' }}</div>
          <JobProgress :progress="activeJob.progress" :status="activeJob.status" />
        </div>
      </div>
    </section>

    <div class="tabs" role="tablist" aria-label="仓库功能">
      <button
        v-for="item in [
          ['snapshots', '快照'],
          ['tasks', '备份任务'],
          ['maintenance', '维护'],
        ]"
        :key="item[0]"
        class="tab"
        :class="{ active: tab === item[0] }"
        type="button"
        role="tab"
        :aria-selected="tab === item[0]"
        @click="tab = item[0]"
      >
        {{ item[1] }}
      </button>
    </div>

    <section v-if="tab === 'snapshots'" class="panel">
      <header class="panel-head">
        <div>
          <h3>备份快照</h3>
          <p>快照由备份任务生成；可在此选择快照还原或删除。</p>
        </div>
        <div class="panel-head-actions">
          <span
            v-if="loadingSnapshots && snapshotsReady"
            class="inline-refresh-status"
            role="status"
            aria-live="polite"
          >
            <RotateCw :size="13" class="loading-spinner" />
            正在刷新
          </span>
          <button class="btn small" type="button" :disabled="loadingSnapshots" @click="loadSnapshots()">
            <RotateCw :size="14" :class="{ 'loading-spinner': loadingSnapshots }" />
            刷新
          </button>
        </div>
      </header>
      <div v-if="snapshotError" class="notice danger data-notice" role="alert">
        <TriangleAlert :size="16" />
        <span>{{ snapshotError }}</span>
      </div>
      <div
        v-if="!snapshotsReady && !displayedSnapshots.length && !snapshotError"
        class="list-loading"
        role="status"
        aria-live="polite"
      >
        <RotateCw :size="22" class="loading-spinner" />
        <span>正在读取仓库快照…</span>
      </div>
      <div
        v-else-if="pendingSnapshotDeleteIDs.length && !displayedSnapshots.length"
        class="list-loading"
        role="status"
        aria-live="polite"
      >
        <RotateCw :size="22" class="loading-spinner" />
        <span>正在移除快照…</span>
      </div>
      <div v-else-if="displayedSnapshots.length" class="table-wrap snapshot-list-wrap">
        <table class="data-table snapshot-table">
          <thead>
            <tr>
              <th>快照</th>
              <th>时间</th>
              <th>主机</th>
              <th>标签</th>
              <th aria-label="操作"></th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="snapshot in displayedSnapshots" :key="snapshot.id || snapshot.short_id">
              <td class="mono" data-label="快照">
                {{ shortID(snapshot.short_id || snapshot.id) }}
              </td>
              <td data-label="时间">{{ formatDate(snapshot.time) }}</td>
              <td data-label="主机">{{ snapshot.hostname || '未知' }}</td>
              <td data-label="标签">
                <div class="tag-list">
                  <span v-for="tag in snapshot.tags || []" :key="tag" class="tag">{{ tag }}</span>
                  <span v-if="!(snapshot.tags || []).length" class="muted">无</span>
                </div>
              </td>
              <td data-label="操作">
                <div class="row-actions">
                  <button
                    class="btn small"
                    type="button"
                    @click="openSnapshotBrowser(snapshot)"
                  >
                    <Eye :size="14" />
                    浏览
                  </button>
                  <button
                    class="btn small"
                    type="button"
                    :disabled="operationLocked"
                    @click="openRestore(snapshot)"
                  >
                    <HardDriveDownload :size="14" />
                    还原
                  </button>
                  <button
                    class="btn small danger"
                    type="button"
                    :disabled="operationLocked"
                    @click="openDeleteDialog('snapshot', snapshot)"
                  >
                    <Trash2 :size="14" />
                    删除
                  </button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <EmptyState
        v-else-if="snapshotsReady"
        title="仓库里还没有快照"
        description="创建一个备份任务并立即执行，成功后生成的快照会显示在这里。"
      >
        <template #icon><Camera :size="21" /></template>
        <button class="btn primary" type="button" :disabled="operationLocked" @click="openNewTask">
          <CirclePlus :size="16" />
          新建备份任务
        </button>
      </EmptyState>
    </section>

    <section v-else-if="tab === 'tasks'" class="panel">
      <header class="panel-head">
        <div>
          <h3>备份任务</h3>
          <p>任务保存备份内容与执行计划；编辑不会立即执行，点击“立即执行”才会生成快照。</p>
        </div>
        <div class="panel-head-actions">
          <span
            v-if="loadingTasks && tasksReady"
            class="inline-refresh-status"
            role="status"
            aria-live="polite"
          >
            <RotateCw :size="13" class="loading-spinner" />
            正在刷新
          </span>
          <button class="btn primary small" type="button" :disabled="operationLocked" @click="openNewTask">
            <CirclePlus :size="14" />
            新建备份任务
          </button>
        </div>
      </header>
      <div v-if="taskError" class="notice danger data-notice" role="alert">
        <TriangleAlert :size="16" />
        <span>{{ taskError }}</span>
      </div>
      <div
        v-if="(loadingTasks || submitting === 'delete:task') && !tasks.length && !taskError"
        class="list-loading"
        role="status"
        aria-live="polite"
      >
        <RotateCw :size="22" class="loading-spinner" />
        <span>{{ submitting === 'delete:task' ? '正在删除备份任务…' : '正在读取备份任务…' }}</span>
      </div>
      <div v-else-if="tasks.length" class="table-wrap task-list-wrap">
        <table class="data-table task-table">
          <thead>
            <tr>
              <th>任务</th>
              <th>执行计划</th>
              <th>快照上限</th>
              <th>最近状态</th>
              <th aria-label="操作"></th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="task in tasks" :key="task.id">
              <td data-label="任务">
                <div class="task-copy">
                  <strong>{{ task.name }}</strong>
                  <span
                    v-for="path in task.paths || []"
                    :key="path"
                    class="task-path mono"
                  >{{ path }}</span>
                  <span class="task-filter" :title="taskFilterLabel(task)">
                    {{ taskFilterLabel(task) }}
                  </span>
                </div>
              </td>
              <td data-label="执行计划">
                <div class="schedule-cell">
                  <span><CalendarClock :size="14" />{{ scheduleLabel(task.schedule) }}</span>
                  <label class="task-switch">
                    <input
                      type="checkbox"
                      :checked="task.enabled"
                      :disabled="operationLocked"
                      @change="toggleTask(task, $event.target.checked)"
                    />
                    <span class="switch-track" aria-hidden="true"></span>
                    <span>{{ task.enabled ? '已启用' : '已停用' }}</span>
                  </label>
                </div>
              </td>
              <td data-label="快照上限">
                {{ task.snapshotLimit ? `${task.snapshotLimit} 个` : '不限制' }}
              </td>
              <td data-label="最近状态">
                <div class="task-status">
                  <StatusPill
                    :status="taskStatus(task)"
                    :label="taskStatusLabel(taskStatus(task))"
                  />
                  <span v-if="task.lastRunAt" class="task-time">
                    {{ formatDate(task.lastRunAt) }}
                  </span>
                  <span
                    v-if="task.lastError"
                    class="task-error"
                    :class="{ warning: taskStatus(task) === 'skipped' }"
                    :title="friendlyErrorMessage(task.lastError)"
                  >{{ friendlyErrorMessage(task.lastError) }}</span>
                </div>
              </td>
              <td data-label="操作">
                <div class="row-actions">
                  <button
                    class="btn small primary"
                    type="button"
                    :disabled="operationLocked"
                    @click="runTask(task)"
                  >
                    <Play :size="14" />
                    {{ submitting === `run:${task.id}` ? '正在启动...' : '立即执行' }}
                  </button>
                  <button
                    class="btn small"
                    type="button"
                    :disabled="operationLocked"
                    @click="openEditTask(task)"
                  >
                    <Pencil :size="14" />
                    编辑
                  </button>
                  <button
                    class="btn small danger"
                    type="button"
                    :disabled="operationLocked"
                    @click="openDeleteDialog('task', task)"
                  >
                    <Trash2 :size="14" />
                    删除
                  </button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <EmptyState
        v-else-if="tasksReady"
        title="还没有备份任务"
        description="备份任务会保存源路径、排除规则、执行计划和保留上限，可重复执行。"
      >
        <template #icon><CalendarClock :size="21" /></template>
        <button class="btn primary" type="button" :disabled="operationLocked" @click="openNewTask">
          <CirclePlus :size="16" />
          新建备份任务
        </button>
      </EmptyState>
    </section>

    <section v-else class="maintenance-wrap">
      <div v-if="maintenanceError" class="notice danger" role="alert">
        <TriangleAlert :size="16" />
        <span>{{ maintenanceError }}</span>
      </div>

      <div class="maintenance-grid">
        <article class="panel">
          <header class="panel-head">
            <div>
              <h3>完整性检查</h3>
              <p>检查仓库有没有损坏或缺失的数据。发现问题时，先暂停备份，不要马上回收空间。</p>
            </div>
          </header>
          <div class="panel-body section-stack">
            <div class="field">
              <label for="check-percent">读取数据比例</label>
              <select
                id="check-percent"
                v-model.number="checkPercent"
                class="select"
                :disabled="operationLocked"
              >
                <option :value="0">只检查结构</option>
                <option :value="5">随机读取 5%</option>
                <option :value="10">随机读取 10%</option>
                <option :value="25">随机读取 25%</option>
                <option :value="100">读取全部数据</option>
              </select>
            </div>
            <button class="btn primary" type="button" :disabled="operationLocked" @click="submitCheck">
              <ShieldCheck :size="16" />
              {{ submitting === 'check' ? '正在提交...' : '开始检查' }}
            </button>
          </div>
        </article>

        <article class="panel retention-panel">
          <header class="panel-head">
            <div>
              <h3>清理旧快照</h3>
              <p>按数量或时间，一次性清理指定范围之外的旧快照。</p>
            </div>
          </header>
          <div class="panel-body section-stack">
            <div class="notice warning">
              <TriangleAlert :size="16" />
              <span>
                清理后会立即移除符合条件的快照，无法撤销。请先确认仓库内仍有需要保留的备份。
              </span>
            </div>
            <div class="field retention-mode-field">
              <label for="retention-mode">清理方式</label>
              <select
                id="retention-mode"
                v-model="forgetForm.mode"
                class="select"
                :disabled="operationLocked"
              >
                <option v-for="option in retentionOptions" :key="option.value" :value="option.value">
                  {{ option.label }}
                </option>
              </select>
              <span class="field-hint">
                这是执行一次的清理，不会定时重复。若想长期限制某个自动任务的快照数量，请编辑该任务的「本任务快照上限」。
              </span>
            </div>
            <div class="retention-quantity-row">
              <div class="field retention-quantity">
                <label for="retention-keep">{{ selectedRetention.quantityLabel }}</label>
                <input
                  id="retention-keep"
                  v-model.number="forgetForm.amount"
                  class="input"
                  type="number"
                  min="1"
                  max="10000"
                  step="1"
                  :disabled="operationLocked"
                />
              </div>
              <p class="retention-example">{{ retentionExample }}</p>
            </div>
            <label class="check-row">
              <input v-model="forgetForm.prune" type="checkbox" :disabled="operationLocked" />
              <span>清理后同时回收空间（可能耗时较长）</span>
            </label>
            <button class="btn danger" type="button" :disabled="operationLocked" @click="openForgetConfirm">
              <Trash2 :size="16" />
              执行清理
            </button>
          </div>
        </article>

        <article class="panel">
          <header class="panel-head">
            <div>
              <h3>回收空间</h3>
              <p>清理不再被快照引用的数据，释放仓库实际占用的空间。</p>
            </div>
          </header>
          <div class="panel-body section-stack">
            <div class="notice warning">
              <TriangleAlert :size="16" />
              <span>回收空间会扫描仓库并清理未引用数据，可能运行较长时间。执行期间不要同时操作同一仓库。</span>
            </div>
            <button class="btn" type="button" :disabled="operationLocked" @click="submitPrune">
              <SlidersHorizontal :size="16" />
              {{ submitting === 'prune' ? '正在提交...' : '立即回收空间' }}
            </button>
          </div>
        </article>
      </div>
    </section>

    <ModalShell
      v-if="forgetConfirmOpen"
      title="确认清理旧快照"
      description="请确认清理范围；执行后不能撤销。"
      @close="closeForgetConfirm"
    >
      <div class="delete-copy">
        <div class="delete-icon"><Trash2 :size="20" /></div>
        <div>
          <strong>{{ cleanupRuleDescription }}</strong>
          <p>{{ cleanupPreview }}</p>
          <p v-if="cleanupRemovesAllSnapshots" class="cleanup-all-warning">
            注意：按当前快照列表，这次会删除仓库内全部快照。
          </p>
          <p>这是执行一次的清理，不会定时重复；已移除的快照不能恢复。</p>
          <p v-if="forgetForm.prune">
            已选择同时回收空间；清理完成后会继续扫描并释放不再被快照引用的数据。
          </p>
        </div>
      </div>
      <div v-if="forgetConfirmError" class="notice danger" role="alert">
        <TriangleAlert :size="16" />
        <span>{{ forgetConfirmError }}</span>
      </div>
      <template #footer>
        <button class="btn" type="button" :disabled="Boolean(submitting)" @click="closeForgetConfirm">
          取消
        </button>
        <button
          class="btn danger"
          type="button"
          :disabled="Boolean(submitting)"
          @click="submitForget"
        >
          <Trash2 :size="16" />
          {{ submitting === 'forget' ? '正在提交...' : '确认清理' }}
        </button>
      </template>
    </ModalShell>

    <ModalShell
      v-if="taskDialogOpen"
      :title="editingTaskID ? '编辑备份任务' : '新建备份任务'"
      description="保存备份内容与执行计划；此操作不会立即生成快照。"
      wide
      @close="closeTaskDialog"
    >
      <form id="task-form" class="section-stack" @submit.prevent="saveTask">
        <div class="form-grid">
          <div class="field">
            <label for="task-name">任务名称</label>
            <input
              id="task-name"
              v-model="taskForm.name"
              class="input"
              maxlength="80"
              placeholder="例如：家庭照片每日备份"
              autofocus
            />
          </div>
          <div class="field">
            <label for="task-host">主机名</label>
            <input
              id="task-host"
              v-model="taskForm.host"
              class="input"
              placeholder="留空则使用当前设备名"
            />
          </div>

          <div class="field full">
            <div class="field-label-row">
              <label for="task-paths">备份源路径</label>
              <button
                class="btn small"
                type="button"
                :disabled="Boolean(submitting)"
                @click="pathPickerTarget = 'task'"
              >
                <FolderInput :size="15" />
                选择文件或文件夹
              </button>
            </div>
            <textarea
              id="task-paths"
              v-model="taskForm.paths"
              class="textarea mono"
              placeholder="/vol1/1000/Photos&#10;/vol1/1000/Documents"
              :disabled="Boolean(submitting)"
            ></textarea>
            <span class="field-hint">每行一个源路径，同一任务可以包含多个文件或目录。</span>
          </div>

          <div class="field full">
            <label for="task-tags">标签</label>
            <input
              id="task-tags"
              v-model="taskForm.tags"
              class="input"
              placeholder="photos, daily"
              :disabled="Boolean(submitting)"
            />
            <span class="field-hint">多个标签使用逗号分隔。</span>
          </div>
          <div class="field full">
            <label class="check-row">
              <input
                id="task-match-only"
                v-model="taskForm.matchOnly"
                type="checkbox"
                :disabled="Boolean(submitting)"
              />
              <span>只备份匹配文件</span>
            </label>
            <span class="field-hint">启用后只备份符合匹配规则的文件；未启用时备份全部文件。</span>
          </div>
          <div v-if="taskForm.matchOnly" class="field full">
            <label for="task-match-patterns">匹配规则</label>
            <textarea
              id="task-match-patterns"
              v-model="taskForm.matchPatterns"
              class="textarea mono"
              placeholder="*.txt&#10;*.md"
              :disabled="Boolean(submitting)"
            ></textarea>
            <span class="field-hint">每行一条 restic 模式；规则不能以 ! 开头。</span>
            <label class="check-row">
              <input
                v-model="taskForm.matchCaseInsensitive"
                type="checkbox"
                :disabled="Boolean(submitting)"
              />
              <span>不区分大小写</span>
            </label>
          </div>
          <div class="field full">
            <label for="task-excludes">排除规则</label>
            <textarea
              id="task-excludes"
              v-model="taskForm.excludes"
              class="textarea mono"
              placeholder="*.tmp&#10;node_modules&#10;.cache"
              :disabled="Boolean(submitting)"
            ></textarea>
            <span class="field-hint">
              {{ taskForm.matchOnly ? '每行一条排除规则；排除规则优先于匹配规则。' : '每行一条 restic 排除规则。' }}
            </span>
          </div>

          <div class="field full">
            <label class="check-row">
              <input v-model="taskForm.excludeCaches" type="checkbox" :disabled="Boolean(submitting)" />
              <span>遵循 CACHEDIR.TAG 排除缓存目录</span>
            </label>
            <label class="check-row">
              <input v-model="taskForm.oneFileSystem" type="checkbox" :disabled="Boolean(submitting)" />
              <span>不跨越文件系统边界</span>
            </label>
          </div>
        </div>

        <label class="check-row schedule-toggle">
          <input v-model="taskForm.enabled" type="checkbox" :disabled="Boolean(submitting)" />
          <span>定时执行</span>
        </label>

        <div v-if="taskForm.enabled" class="schedule-section">
          <div class="schedule-heading">
            <div>
              <span class="field-label">执行计划</span>
              <span class="field-hint">勾选后按计划执行；不勾选时仍可在任务列表手动立即执行。</span>
            </div>
          </div>
          <div class="segment-grid" role="group" aria-label="执行计划类型">
            <button
              v-for="option in [
                ['interval', '按间隔'],
                ['daily', '每天'],
                ['weekly', '每周'],
              ]"
              :key="option[0]"
              class="segment"
              :class="{ active: taskForm.scheduleType === option[0] }"
              type="button"
              :aria-pressed="taskForm.scheduleType === option[0]"
              :disabled="Boolean(submitting)"
              @click="taskForm.scheduleType = option[0]"
            >
              {{ option[1] }}
            </button>
          </div>

          <div v-if="taskForm.scheduleType === 'interval'" class="field schedule-control">
            <label for="task-every-hours">间隔小时数</label>
            <input
              id="task-every-hours"
              v-model.number="taskForm.everyHours"
              class="input"
              type="number"
              min="1"
              max="8784"
              inputmode="numeric"
            />
            <span class="field-hint">例如 24 表示每 24 小时执行一次，168 表示每 7 天。</span>
          </div>
          <div v-else class="field schedule-control">
            <label for="task-schedule-time">执行时间</label>
            <input
              id="task-schedule-time"
              v-model="taskForm.scheduleTime"
              class="input"
              type="time"
            />
          </div>

          <div v-if="taskForm.scheduleType === 'weekly'" class="weekday-grid">
            <label v-for="day in weekdayOptions" :key="day.value" class="weekday-option">
              <input
                type="checkbox"
                :checked="taskForm.weekdays.includes(day.value)"
                :disabled="Boolean(submitting)"
                @change="toggleWeekday(day.value)"
              />
              <span>{{ day.label }}</span>
            </label>
          </div>
        </div>

        <div class="form-grid">
          <div class="field full">
            <label for="task-snapshot-limit">本任务快照上限</label>
            <input
              id="task-snapshot-limit"
              v-model.number="taskForm.snapshotLimit"
              class="input"
              type="number"
              min="0"
              max="10000"
              inputmode="numeric"
            />
            <span class="field-hint">填 0 表示不限制；超过上限后只清理本任务最旧的快照。</span>
          </div>
        </div>

        <div v-if="taskFormError" class="notice danger" role="alert">
          <TriangleAlert :size="16" />
          <span>{{ taskFormError }}</span>
        </div>
      </form>

      <template #footer>
        <button class="btn" type="button" :disabled="Boolean(submitting)" @click="closeTaskDialog">
          取消
        </button>
        <button class="btn primary" type="submit" form="task-form" :disabled="Boolean(submitting)">
          <Pencil v-if="editingTaskID" :size="16" />
          <CirclePlus v-else :size="16" />
          {{ submitting === 'task-update' ? '正在保存...' : submitting === 'task-create' ? '正在创建...' : editingTaskID ? '保存任务' : '创建任务' }}
        </button>
      </template>
    </ModalShell>

    <ModalShell
      v-if="restoreDialogOpen"
      title="还原快照"
      :description="restoreForm.snapshotLabel"
      wide
      @close="closeRestoreDialog"
    >
      <form id="restore-form" class="section-stack" @submit.prevent="submitRestore">
        <div class="field">
          <label for="restore-target">还原目标目录</label>
          <div class="path-input-row">
            <input
              id="restore-target"
              v-model="restoreForm.target"
              class="input mono"
              placeholder="/vol1/1000/restore"
              :disabled="Boolean(submitting)"
            />
            <button
              class="btn"
              type="button"
              :disabled="Boolean(submitting)"
              @click="pathPickerTarget = 'restore'"
            >
              <FolderInput :size="16" />
              选择目录
            </button>
          </div>
          <span class="field-hint">默认按快照原始路径还原，不会在目标下重复创建同名目录；选择其他目录时会按快照原有层级写入，请确保目标位置有足够空间。</span>
        </div>
        <div class="form-grid">
          <div class="field">
            <label for="restore-includes">只还原路径</label>
            <textarea
              id="restore-includes"
              v-model="restoreForm.include"
              class="textarea mono"
              placeholder="/vol1/1000/Documents"
              :disabled="Boolean(submitting)"
            ></textarea>
            <span class="field-hint">可选，每行一个路径。不要与排除规则同时填写。</span>
          </div>
          <div class="field">
            <label for="restore-excludes">排除路径或模式</label>
            <textarea
              id="restore-excludes"
              v-model="restoreForm.exclude"
              class="textarea mono"
              placeholder="*.tmp"
              :disabled="Boolean(submitting)"
            ></textarea>
            <span class="field-hint">可选，每行一个 restic 排除模式。</span>
          </div>
        </div>
        <div class="field">
          <label for="restore-overwrite">文件冲突处理</label>
          <select
            id="restore-overwrite"
            v-model="restoreForm.overwrite"
            class="select"
            :disabled="Boolean(submitting)"
          >
            <option value="if-changed">内容有变更才覆盖（推荐）</option>
            <option value="always">一律覆盖</option>
            <option value="if-newer">仅在目标文件更旧时覆盖</option>
            <option value="never">不覆盖，跳过现有文件</option>
          </select>
          <span class="field-hint">
            目标目录已有同名文件时，按此策略决定覆盖或跳过。“仅在目标文件更旧时覆盖”不会单独统计被保留的文件数。
          </span>
        </div>
        <label class="check-row">
          <input v-model="restoreForm.verify" type="checkbox" :disabled="Boolean(submitting)" />
          <span>还原后校验文件内容（更可靠，但会明显增加耗时）</span>
        </label>
        <div v-if="restoreFormError" class="notice danger" role="alert">
          <TriangleAlert :size="16" />
          <span>{{ restoreFormError }}</span>
        </div>
      </form>

      <template #footer>
        <button class="btn" type="button" :disabled="Boolean(submitting)" @click="closeRestoreDialog">
          取消
        </button>
        <button class="btn primary" type="submit" form="restore-form" :disabled="Boolean(submitting)">
          <HardDriveDownload :size="16" />
          {{ submitting === 'restore' ? '正在提交...' : '开始还原' }}
        </button>
      </template>
    </ModalShell>

    <SnapshotBrowserDrawer
      v-if="browserSnapshot"
      :key="browserSnapshot.id || browserSnapshot.short_id"
      :repository-id="repository.id"
      :snapshot="browserSnapshot"
      @close="closeSnapshotBrowser"
      @restore-path="restoreSnapshotPath"
    />

    <ModalShell
      v-if="deleteDialog"
      :title="deleteDialog.kind === 'task' ? '删除备份任务' : '删除快照'"
      @close="closeDeleteDialog"
    >
      <div class="delete-copy">
        <div class="delete-icon"><Trash2 :size="20" /></div>
        <div>
          <strong>确认删除“{{ deleteDialog.name }}”？</strong>
          <p v-if="deleteDialog.kind === 'task'">
            只删除任务配置和计划。此任务以前生成的快照不会被删除。
          </p>
          <p v-else>
            快照将从仓库中移除。
          </p>
        </div>
      </div>
      <template #footer>
        <button class="btn" type="button" :disabled="Boolean(submitting)" @click="closeDeleteDialog">
          取消
        </button>
        <button class="btn danger" type="button" :disabled="Boolean(submitting)" @click="confirmDelete">
          <Trash2 :size="16" />
          {{ submitting ? '正在删除...' : '确认删除' }}
        </button>
      </template>
    </ModalShell>

    <AuthorizedPathPicker
      v-if="pathPickerTarget === 'task'"
      title="选择备份源文件或文件夹"
      :initial-path="splitLines(taskForm.paths)[0] || '/'"
      selection="all"
      multiple
      :runtime-mode="runtimeMode"
      @close="pathPickerTarget = ''"
      @select="selectTaskPaths"
    />
    <AuthorizedPathPicker
      v-else-if="pathPickerTarget === 'restore'"
      title="选择还原目标目录"
      :initial-path="restoreForm.target || '/'"
      selection="directories"
      confirm-text="使用当前目录"
      :runtime-mode="runtimeMode"
      @close="pathPickerTarget = ''"
      @select="selectRestoreTarget"
    />
  </div>
</template>

<style scoped>
.back-link {
  border: 1px solid var(--accent);
  border-radius: 6px;
  background: var(--accent);
  color: #fff;
  padding: 0 12px;
  min-height: 32px;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
  margin-bottom: 14px;
}

.back-link:hover {
  border-color: var(--accent-strong);
  background: var(--accent-strong);
  color: #fff;
}

.active-job-panel {
  padding: 14px 16px;
  margin-bottom: 16px;
}

.active-job-copy {
  display: flex;
  align-items: flex-start;
  gap: 11px;
}

.active-job-copy > div:last-child {
  flex: 1;
  min-width: 0;
}

.data-notice,
.connection-notice {
  margin-bottom: 14px;
}

.connection-warning {
  align-items: center;
}

.connection-copy {
  display: grid;
  flex: 1;
  gap: 2px;
  min-width: 0;
}

.connection-copy strong {
  color: var(--ink);
}

.connection-copy span {
  overflow-wrap: anywhere;
}

.connection-warning .btn {
  flex: none;
}

.repo-health-panel {
  display: grid;
  gap: 12px;
  margin-bottom: 14px;
  padding: 14px 16px;
  border: 1px solid var(--line);
  border-left: 3px solid var(--accent);
  border-radius: 8px;
  background: var(--surface);
}

.repo-health-panel.overdue {
  border-color: #e3c9a7;
  border-left-color: #b97823;
  background: var(--warning-soft);
}

.repo-health-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 14px;
}

.repo-health-title {
  min-width: 0;
  display: flex;
  align-items: center;
  gap: 10px;
}

.repo-health-icon {
  width: 32px;
  height: 32px;
  flex: none;
  display: grid;
  place-items: center;
  border-radius: 7px;
  color: var(--accent-strong);
  background: var(--accent-soft);
}

.repo-health-panel.overdue .repo-health-icon {
  color: #8b5a1b;
  background: #f5e7d2;
}

.repo-health-title h3 {
  margin: 0;
  font-size: 13px;
}

.repo-health-title p {
  margin: 2px 0 0;
  color: var(--muted);
  font-size: 10px;
}

.repo-health-state {
  flex: none;
  padding: 4px 8px;
  border: 1px solid var(--line-strong);
  border-radius: 999px;
  color: var(--muted);
  background: var(--surface-2);
  font-size: 10px;
  font-weight: 650;
}

.repo-health-state.healthy {
  border-color: #b8d2c0;
  color: #28613b;
  background: #edf7f0;
}

.repo-health-state.unreachable {
  border-color: #e0beb5;
  color: #78372a;
  background: var(--danger-soft);
}

.repo-health-state.busy {
  border-color: var(--accent);
  color: var(--accent-strong);
  background: var(--accent-soft);
}

.repo-health-loading {
  min-height: 54px;
  display: flex;
  align-items: center;
  gap: 8px;
  color: var(--muted);
  font-size: 11px;
}

.repo-health-content {
  display: grid;
  gap: 10px;
}

.repo-health-metrics {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 8px;
}

.repo-health-metric {
  min-width: 0;
  display: grid;
  gap: 3px;
  padding: 10px 11px;
  border: 1px solid var(--line);
  border-radius: 6px;
  background: var(--surface-2);
}

.repo-health-metric span {
  color: var(--muted);
  font-size: 10px;
  font-weight: 650;
}

.repo-health-metric strong {
  overflow-wrap: anywhere;
  font-size: 12px;
  line-height: 1.45;
}

.repo-health-metric small {
  color: var(--faint);
  font-size: 10px;
  line-height: 1.45;
}

.repo-health-alert,
.repo-health-error {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  padding: 9px 11px;
  border-radius: 6px;
  font-size: 11px;
  line-height: 1.55;
}

.repo-health-alert {
  border: 1px solid #e3c9a7;
  color: #735027;
  background: #fffaf2;
}

.repo-health-error {
  border: 1px solid #e0beb5;
  color: #78372a;
  background: var(--danger-soft);
  overflow-wrap: anywhere;
}

.repo-health-alert svg,
.repo-health-error svg {
  flex: none;
  margin-top: 1px;
}

.summary-cell small {
  display: block;
  color: var(--faint);
  font-size: 10px;
  margin-top: 4px;
}

.summary-loading {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  color: var(--muted);
  font-size: 13px;
  font-weight: 500;
}

.panel-head-actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 10px;
  flex: none;
}

.inline-refresh-status {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  color: var(--muted);
  font-size: 11px;
  white-space: nowrap;
}

.list-loading {
  min-height: 180px;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 10px;
  color: var(--muted);
  font-size: 12px;
}

.loading-spinner {
  flex: none;
  color: var(--accent);
  animation: detail-spin 0.8s linear infinite;
}

@keyframes detail-spin {
  to {
    transform: rotate(360deg);
  }
}

.snapshot-table {
  min-width: 720px;
  table-layout: fixed;
}

.snapshot-table th:nth-child(1) {
  width: 12%;
}

.snapshot-table th:nth-child(2) {
  width: 18%;
}

.snapshot-table th:nth-child(3) {
  width: 15%;
}

.snapshot-table th:nth-child(4) {
  width: 20%;
}

.snapshot-table th:nth-child(5) {
  width: 35%;
}

.snapshot-table .row-actions,
.task-table .row-actions {
  flex-wrap: nowrap;
  gap: 4px;
}

.snapshot-table .row-actions .btn,
.task-table .row-actions .btn {
  min-width: 0;
  padding-inline: 7px;
  gap: 5px;
}

.task-table {
  min-width: 860px;
  table-layout: fixed;
}

.task-table th:nth-child(1) {
  width: 24%;
}

.task-table th:nth-child(2) {
  width: 18%;
}

.task-table th:nth-child(3) {
  width: 10%;
}

.task-table th:nth-child(4) {
  width: 18%;
}

.task-table th:nth-child(5) {
  width: 30%;
}

.snapshot-table th,
.task-table th {
  white-space: normal;
}

.task-copy {
  display: grid;
  gap: 4px;
  min-width: 0;
}

.task-copy strong {
  font-size: 13px;
}

.task-path {
  display: block;
  max-width: 100%;
  color: var(--muted);
  font-size: 10px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.task-filter {
  display: block;
  max-width: 100%;
  color: var(--accent-strong);
  font-size: 10px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.schedule-cell,
.task-status {
  display: grid;
  gap: 7px;
  min-width: 0;
}

.schedule-cell > span:first-child {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  white-space: nowrap;
}

.task-switch {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  width: fit-content;
  color: var(--muted);
  font-size: 11px;
  cursor: pointer;
}

.task-switch input {
  position: absolute;
  width: 1px;
  height: 1px;
  opacity: 0;
}

.switch-track {
  width: 28px;
  height: 16px;
  border-radius: 999px;
  background: var(--surface-3);
  position: relative;
  transition: background 160ms ease;
}

.switch-track::after {
  content: "";
  position: absolute;
  width: 12px;
  height: 12px;
  top: 2px;
  left: 2px;
  border-radius: 50%;
  background: #fff;
  box-shadow: 0 1px 3px rgba(22, 31, 25, 0.2);
  transition: transform 160ms ease;
}

.task-switch input:checked + .switch-track {
  background: var(--accent);
}

.task-switch input:checked + .switch-track::after {
  transform: translateX(12px);
}

.task-switch input:focus-visible + .switch-track {
  outline: 2px solid var(--accent);
  outline-offset: 2px;
}

.task-time {
  color: var(--muted);
  font-size: 11px;
  white-space: nowrap;
}

.task-error {
  display: block;
  max-width: 100%;
  color: var(--danger);
  font-size: 10px;
  line-height: 1.4;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.task-error.warning {
  color: var(--warning);
}

.maintenance-wrap {
  display: grid;
  gap: 14px;
}

.maintenance-grid {
  display: grid;
  grid-template-columns: minmax(0, 0.8fr) minmax(0, 1.25fr) minmax(0, 0.8fr);
  gap: 14px;
  align-items: start;
}

.retention-mode-field {
  max-width: 620px;
}

.retention-quantity-row {
  display: flex;
  align-items: flex-end;
  gap: 12px;
  flex-wrap: wrap;
}

.retention-quantity {
  flex: 0 0 150px;
}

.retention-quantity .input {
  width: 100%;
}

.retention-example {
  flex: 1 1 260px;
  min-width: 0;
  margin: 0;
  padding: 9px 11px;
  border-left: 3px solid var(--accent);
  background: var(--surface-2);
  color: var(--muted);
  font-size: 11px;
  line-height: 1.55;
}

.cleanup-all-warning {
  color: var(--danger);
  font-weight: 700;
}

.schedule-section {
  border-top: 1px solid var(--line);
  border-bottom: 1px solid var(--line);
  padding: 15px 0;
  display: grid;
  gap: 12px;
}

.schedule-heading > div {
  display: grid;
  gap: 4px;
}

.segment-grid {
  display: inline-grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  width: min(420px, 100%);
  border: 1px solid var(--line);
  border-radius: 6px;
  overflow: hidden;
  background: var(--surface-2);
}

.segment {
  min-height: 36px;
  border: 0;
  border-right: 1px solid var(--line);
  background: transparent;
  color: var(--muted);
  cursor: pointer;
  font-size: 12px;
  font-weight: 650;
}

.segment:last-child {
  border-right: 0;
}

.segment:hover:not(:disabled) {
  color: var(--ink);
  background: var(--surface);
}

.segment.active {
  background: var(--accent-soft);
  color: var(--accent-strong);
}

.schedule-control {
  width: min(420px, 100%);
}

.weekday-grid {
  display: flex;
  flex-wrap: wrap;
  gap: 7px;
}

.weekday-option {
  position: relative;
  cursor: pointer;
}

.weekday-option input {
  position: absolute;
  opacity: 0;
  width: 1px;
  height: 1px;
}

.weekday-option span {
  min-width: 52px;
  min-height: 32px;
  border: 1px solid var(--line-strong);
  border-radius: 6px;
  background: var(--surface);
  color: var(--muted);
  display: inline-grid;
  place-items: center;
  padding: 4px 9px;
  font-size: 11px;
}

.weekday-option input:checked + span {
  border-color: var(--accent);
  background: var(--accent-soft);
  color: var(--accent-strong);
  font-weight: 650;
}

.weekday-option input:focus-visible + span {
  outline: 2px solid var(--accent);
  outline-offset: 2px;
}

.task-enabled-field {
  align-content: start;
}

.task-enabled-field .check-row {
  min-height: 38px;
  align-items: center;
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

@media (max-width: 1180px) {
  .snapshot-list-wrap,
  .task-list-wrap {
    overflow: visible;
  }

  .snapshot-table,
  .task-table {
    display: block;
    min-width: 0;
    table-layout: auto;
  }

  .snapshot-table thead,
  .task-table thead {
    display: none;
  }

  .snapshot-table tbody,
  .task-table tbody {
    display: grid;
    gap: 12px;
    padding: 12px;
  }

  .snapshot-table tr,
  .task-table tr {
    display: grid;
    overflow: hidden;
    border: 1px solid var(--line);
    border-radius: 7px;
    background: var(--surface);
  }

  .snapshot-table td,
  .task-table td {
    display: grid;
    grid-template-columns: 76px minmax(0, 1fr);
    align-items: start;
    gap: 10px;
    min-width: 0;
    padding: 11px 12px;
  }

  .snapshot-table td::before,
  .task-table td::before {
    content: attr(data-label);
    color: var(--muted);
    font-size: 10px;
    font-weight: 650;
    line-height: 1.55;
  }

  .snapshot-table td:last-child,
  .task-table td:last-child {
    display: block;
    border-bottom: 0;
  }

  .snapshot-table td:last-child::before,
  .task-table td:last-child::before {
    display: block;
    margin-bottom: 8px;
  }

  .snapshot-table .row-actions,
  .task-table .row-actions {
    justify-content: flex-start;
    flex-wrap: wrap;
  }

  .snapshot-table .row-actions .btn {
    flex: 1 1 100px;
  }

  .task-table .row-actions .btn {
    flex: 1 1 120px;
  }

  .panel-head-actions {
    align-items: flex-end;
    flex-direction: column-reverse;
    gap: 5px;
  }

  .maintenance-grid {
    grid-template-columns: 1fr 1fr;
  }

  .retention-panel {
    grid-column: 1 / -1;
    grid-row: 1;
  }
}

@media (max-width: 800px) {
  .repo-health-metrics {
    grid-template-columns: 1fr;
  }

  .task-copy,
  .schedule-cell,
  .task-status {
    min-width: 0;
  }

  .task-path,
  .task-error {
    max-width: 100%;
    white-space: normal;
    overflow-wrap: anywhere;
  }

  .task-time {
    white-space: normal;
  }

  .maintenance-grid {
    grid-template-columns: 1fr;
  }

  .retention-panel {
    grid-column: auto;
    grid-row: auto;
  }
}

@media (max-width: 600px) {
  .repo-health-head {
    align-items: flex-start;
  }

  .repo-health-title {
    align-items: flex-start;
    flex-wrap: wrap;
  }

  .repo-health-state {
    margin-left: 42px;
  }

  .connection-warning {
    align-items: flex-start;
    flex-wrap: wrap;
  }

  .connection-warning .btn {
    margin-left: 24px;
  }

  .retention-quantity-row {
    align-items: stretch;
  }

  .retention-quantity {
    flex-basis: 100%;
  }

  .retention-example {
    flex-basis: 100%;
  }

  .repo-meta-strip {
    align-items: flex-start;
    flex-direction: column;
  }

  .segment-grid {
    width: 100%;
  }
}
</style>
