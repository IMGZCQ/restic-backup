<script setup>
import { Save, ShieldCheck, Trash2 } from 'lucide-vue-next'
import { onMounted, ref, watch } from 'vue'
import { api, errorMessage } from '../api'

const props = defineProps({
  system: { type: Object, default: () => ({}) },
})

const emit = defineEmits(['notify', 'refresh'])

const defaultHost = ref(props.system.defaultHost || '')
const overdueThresholdHours = ref(Number(props.system.overdueThresholdHours || 48))
const webhookConfigured = ref(Boolean(props.system.webhookConfigured))
const webhookURL = ref('')
const notificationPreferences = ref(defaultNotificationPreferences())
const saving = ref(false)
const savingHealthSettings = ref(false)
const savingNotificationSettings = ref(false)
const webhookBusy = ref('')
const message = ref('')
const healthMessage = ref('')

function defaultNotificationPreferences() {
  return {
    failures: true,
    taskStarted: false,
    taskSucceeded: true,
    taskSkipped: true,
    repositoryUnreachable: true,
    overdue: true,
    storageExhausted: true,
  }
}

function applySettings(settings) {
  if (!settings) return
  if (!saving.value) defaultHost.value = settings.defaultHost || defaultHost.value
  overdueThresholdHours.value = Number(settings.overdueThresholdHours || overdueThresholdHours.value || 48)
  webhookConfigured.value = Boolean(settings.webhookConfigured)
  notificationPreferences.value = {
    ...defaultNotificationPreferences(),
    ...(settings.notificationPreferences || {}),
  }
}

async function loadSettings() {
  try {
    applySettings(await api.settings())
  } catch (error) {
    healthMessage.value = errorMessage(error)
  }
}

watch(
  () => props.system.defaultHost,
  (value) => {
    if (!saving.value) defaultHost.value = value || ''
  },
)

async function save() {
  message.value = ''
  if (!defaultHost.value.trim()) {
    message.value = '本机设备名不能为空。'
    return
  }
  saving.value = true
  try {
    await api.updateSettings({ defaultHost: defaultHost.value.trim() })
    emit('notify', { type: 'success', message: '本机设备名已保存。' })
    await loadSettings()
    emit('refresh')
  } catch (error) {
    message.value = errorMessage(error)
    emit('notify', { type: 'error', message: message.value })
  } finally {
    saving.value = false
  }
}

async function saveHealthSettings() {
  healthMessage.value = ''
  const threshold = Number(overdueThresholdHours.value)
  if (!Number.isInteger(threshold) || threshold < 1 || threshold > 8784) {
    healthMessage.value = '逾期提醒阈值必须是 1 到 8784 小时。'
    return
  }
  savingHealthSettings.value = true
  try {
    await api.updateSettings({ overdueThresholdHours: threshold })
    await loadSettings()
    emit('notify', { type: 'success', message: '备份健康提醒设置已保存。' })
    emit('refresh')
  } catch (error) {
    healthMessage.value = errorMessage(error)
    emit('notify', { type: 'error', message: healthMessage.value })
  } finally {
    savingHealthSettings.value = false
  }
}

async function saveWebhook() {
  healthMessage.value = ''
  const url = webhookURL.value.trim()
  if (!url) {
    healthMessage.value = '请填写 Webhook 地址。'
    return
  }
  webhookBusy.value = 'save'
  try {
    applySettings(await api.updateWebhook(url))
    webhookURL.value = ''
    emit('notify', { type: 'success', message: 'Webhook 通知地址已保存。' })
  } catch (error) {
    healthMessage.value = errorMessage(error)
    emit('notify', { type: 'error', message: healthMessage.value })
  } finally {
    webhookBusy.value = ''
  }
}

async function saveNotificationSettings() {
  healthMessage.value = ''
  savingNotificationSettings.value = true
  try {
    applySettings(
      await api.updateSettings({
        notificationPreferences: { ...notificationPreferences.value },
      }),
    )
    emit('notify', { type: 'success', message: 'Webhook 通知项目已保存。' })
  } catch (error) {
    healthMessage.value = errorMessage(error)
    emit('notify', { type: 'error', message: healthMessage.value })
  } finally {
    savingNotificationSettings.value = false
  }
}

async function testWebhook() {
  healthMessage.value = ''
  webhookBusy.value = 'test'
  try {
    await api.testWebhook()
    emit('notify', { type: 'success', message: 'Webhook 测试通知已发送。' })
  } catch (error) {
    healthMessage.value = errorMessage(error)
    emit('notify', { type: 'error', message: healthMessage.value })
  } finally {
    webhookBusy.value = ''
  }
}

async function removeWebhook() {
  if (!window.confirm('确定移除已保存的 Webhook 通知地址吗？')) return
  healthMessage.value = ''
  webhookBusy.value = 'remove'
  try {
    applySettings(await api.deleteWebhook())
    webhookURL.value = ''
    emit('notify', { type: 'success', message: 'Webhook 通知地址已移除。' })
  } catch (error) {
    healthMessage.value = errorMessage(error)
    emit('notify', { type: 'error', message: healthMessage.value })
  } finally {
    webhookBusy.value = ''
  }
}

onMounted(loadSettings)
</script>

<template>
  <div class="page">
    <header class="page-head">
      <div class="page-title">
        <h2>设置</h2>
        <p>设置本机设备名、备份健康提醒与通知。</p>
      </div>
    </header>

    <section class="panel device-panel">
      <div class="panel-body">
        <form class="device-form" @submit.prevent="save">
          <label for="default-host">本机设备名</label>
          <input id="default-host" v-model="defaultHost" class="input" maxlength="128" />
          <button class="btn primary" type="submit" :disabled="saving">
            <Save :size="16" />
            {{ saving ? '正在保存…' : '保存' }}
          </button>
        </form>
        <div v-if="message" class="notice danger device-message">{{ message }}</div>
      </div>
    </section>

    <section class="panel health-panel">
      <header class="panel-head">
        <div>
          <h3>备份健康提醒与通知</h3>
          <p>设置长期未成功备份的提醒门限，并选择需要发送的 Webhook 通知。</p>
        </div>
      </header>
      <div class="panel-body health-body">
        <div class="field health-threshold-row">
          <label for="overdue-threshold-hours">逾期提醒阈值（小时）</label>
          <div class="health-threshold-controls">
            <input
              id="overdue-threshold-hours"
              v-model.number="overdueThresholdHours"
              class="input"
              type="number"
              min="1"
              max="8784"
              inputmode="numeric"
            />
            <button
              class="btn primary health-save-button"
              type="button"
              :disabled="savingHealthSettings"
              @click="saveHealthSettings"
            >
              <Save :size="16" />
              {{ savingHealthSettings ? '正在保存...' : '保存提醒设置' }}
            </button>
          </div>
          <span class="field-hint">超过此时间仍未成功备份时，仓库会标记为逾期。范围为 1 至 8784 小时。</span>
        </div>

        <div class="webhook-section">
          <div class="webhook-heading">
            <div>
              <h4>Webhook 通知</h4>
              <p>可接收定时任务开始或成功、备份失败、任务跳过、仓库不可访问、空间不足及长期未成功备份通知。</p>
            </div>
            <span class="webhook-state" :class="{ configured: webhookConfigured }">
              {{ webhookConfigured ? '已配置' : '未配置' }}
            </span>
          </div>
          <div class="webhook-form">
            <input
              v-model="webhookURL"
              class="input mono"
              type="password"
              autocomplete="off"
              spellcheck="false"
              :placeholder="webhookConfigured ? '输入新地址可替换现有 Webhook' : '输入 Webhook URL'"
              :disabled="Boolean(webhookBusy)"
              aria-label="Webhook URL"
            />
            <button
              class="btn primary"
              type="button"
              :disabled="Boolean(webhookBusy)"
              @click="saveWebhook"
            >
              <Save :size="16" />
              {{ webhookBusy === 'save' ? '保存中...' : webhookConfigured ? '替换地址' : '保存地址' }}
            </button>
            <button
              class="btn"
              type="button"
              :disabled="Boolean(webhookBusy) || !webhookConfigured"
              @click="testWebhook"
            >
              <ShieldCheck :size="16" />
              {{ webhookBusy === 'test' ? '发送中...' : '发送测试' }}
            </button>
            <button
              class="btn danger"
              type="button"
              :disabled="Boolean(webhookBusy) || !webhookConfigured"
              @click="removeWebhook"
            >
              <Trash2 :size="16" />
              {{ webhookBusy === 'remove' ? '移除中...' : '移除' }}
            </button>
          </div>
          <p class="field-hint webhook-hint">已保存的 Webhook 地址不会回填到页面，避免向其他使用者暴露完整地址。</p>

          <fieldset class="notification-preferences">
            <legend>通知项目</legend>
            <label>
              <input v-model="notificationPreferences.failures" type="checkbox" />
              <span>失败或部分成功</span>
            </label>
            <label>
              <input v-model="notificationPreferences.taskStarted" type="checkbox" />
              <span>定时任务开始</span>
            </label>
            <label>
              <input v-model="notificationPreferences.taskSucceeded" type="checkbox" />
              <span>定时任务成功</span>
            </label>
            <label>
              <input v-model="notificationPreferences.taskSkipped" type="checkbox" />
              <span>任务跳过或无法启动</span>
            </label>
            <label>
              <input v-model="notificationPreferences.repositoryUnreachable" type="checkbox" />
              <span>仓库无法访问</span>
            </label>
            <label>
              <input v-model="notificationPreferences.overdue" type="checkbox" />
              <span>长期未成功备份</span>
            </label>
            <label>
              <input v-model="notificationPreferences.storageExhausted" type="checkbox" />
              <span>存储空间不足</span>
            </label>
          </fieldset>
          <div class="notification-actions">
            <p class="field-hint">
              定时任务通知只在后台计划自动触发时发送，手动运行不会发送。失败通知仍按连续失败节点发送，避免重复刷屏。
            </p>
            <button
              class="btn primary"
              type="button"
              :disabled="savingNotificationSettings"
              @click="saveNotificationSettings"
            >
              <Save :size="16" />
              {{ savingNotificationSettings ? '正在保存...' : '保存通知设置' }}
            </button>
          </div>
        </div>

        <div v-if="healthMessage" class="notice danger" role="alert">{{ healthMessage }}</div>
      </div>
    </section>

  </div>
</template>

<style scoped>
.device-panel {
  margin-bottom: 14px;
}

.health-panel {
  margin-bottom: 14px;
}

.device-form {
  display: grid;
  grid-template-columns: max-content minmax(120px, 1fr) auto;
  gap: 10px;
  align-items: center;
}

.device-form > label {
  color: var(--ink);
  font-size: 12px;
  font-weight: 650;
  white-space: nowrap;
}

.device-form .input {
  width: 100%;
  min-width: 0;
}

.device-form .btn {
  min-width: 88px;
  justify-content: center;
}

.device-message {
  margin-top: 10px;
}

.health-body {
  display: grid;
  gap: 18px;
}

.health-threshold-controls {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  gap: 12px;
  align-items: center;
}

.health-save-button {
  min-width: 132px;
  justify-content: center;
}

.webhook-section {
  display: grid;
  gap: 12px;
  padding-top: 16px;
  border-top: 1px solid var(--line);
}

.webhook-heading {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 16px;
}

.webhook-heading h4 {
  margin: 0 0 4px;
  font-size: 13px;
}

.webhook-heading p {
  margin: 0;
  color: var(--muted);
  font-size: 12px;
  line-height: 1.65;
}

.webhook-state {
  flex: none;
  padding: 4px 8px;
  border: 1px solid var(--line-strong);
  border-radius: 999px;
  color: var(--muted);
  background: var(--surface-2);
  font-size: 11px;
  font-weight: 650;
}

.webhook-state.configured {
  border-color: var(--accent);
  color: var(--accent-strong);
  background: var(--accent-soft);
}

.webhook-form {
  display: grid;
  grid-template-columns: minmax(180px, 1fr) auto auto auto;
  gap: 8px;
}

.webhook-form .btn {
  min-width: 92px;
  justify-content: center;
}

.webhook-hint {
  margin: 0;
}

.notification-preferences {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px 16px;
  margin: 0;
  padding: 14px 16px;
  border: 1px solid var(--line);
  border-radius: 8px;
}

.notification-preferences legend {
  padding: 0 6px;
  color: var(--ink);
  font-size: 12px;
  font-weight: 650;
}

.notification-preferences label {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  color: var(--ink);
  font-size: 12px;
}

.notification-preferences input {
  width: 15px;
  height: 15px;
  margin: 0;
  accent-color: var(--accent);
}

.notification-actions {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
}

.notification-actions .field-hint {
  margin: 0;
  line-height: 1.55;
}

.notification-actions .btn {
  flex: none;
  min-width: 132px;
  justify-content: center;
}

@media (max-width: 900px) {
  .health-threshold-controls,
  .webhook-form {
    grid-template-columns: 1fr;
  }

  .health-save-button,
  .webhook-form .btn {
    width: 100%;
  }

  .webhook-heading {
    flex-direction: column;
    gap: 8px;
  }

  .notification-preferences {
    grid-template-columns: 1fr;
  }

  .notification-actions {
    align-items: stretch;
    flex-direction: column;
  }

  .notification-actions .btn {
    width: 100%;
  }
}
</style>
