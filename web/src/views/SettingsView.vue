<script setup>
import { Save, ShieldCheck, Trash2 } from 'lucide-vue-next'
import { computed, onMounted, ref, watch } from 'vue'
import { api, errorMessage } from '../api'

const props = defineProps({
  system: { type: Object, default: () => ({}) },
})

const emit = defineEmits(['notify', 'refresh'])

const channelTypes = [
  {
    type: 'dingtalk',
    label: '钉钉',
    hasSecret: true,
    secretLabel: '加签密钥（SEC 开头）',
    hint: '在钉钉群「智能群助手 - 添加机器人 - 自定义」中复制 Webhook 地址；机器人开启加签时同时填写 SEC 开头的密钥，留空表示不签名。',
  },
  {
    type: 'wecom',
    label: '企业微信',
    hasSecret: false,
    hint: '在企业微信群「消息推送 - 自定义消息推送」中复制 Webhook 地址，地址已包含 key，无需再填密钥。',
  },
  {
    type: 'feishu',
    label: '飞书',
    hasSecret: true,
    secretLabel: '签名校验密钥',
    hint: '在飞书群「设置 - 群机器人 - 自定义机器人」中复制 Webhook 地址；开启签名校验时同时填写密钥，留空表示不签名。',
  },
  {
    type: 'custom',
    label: '自定义',
    hasSecret: false,
    hint: '按通用 JSON 载荷（event、title、message、severity、occurredAt 等）推送到自建的接收端。',
  },
]

function emptyChannelState() {
  return Object.fromEntries(
    channelTypes.map(({ type }) => [type, { configured: false, hasSecret: false, endpointHost: '' }]),
  )
}

const defaultHost = ref(props.system.defaultHost || '')
const overdueThresholdHours = ref(Number(props.system.overdueThresholdHours || 48))
const channels = ref(emptyChannelState())
const draft = ref({ url: '', secret: '' })
const activeChannel = ref(channelTypes[0].type)
const channelBusy = ref('')
const channelResults = ref({})
const notificationPreferences = ref(defaultNotificationPreferences())
const saving = ref(false)
const savingHealthSettings = ref(false)
const savingNotificationSettings = ref(false)
const message = ref('')
const healthMessage = ref('')

const webhookConfigured = computed(() =>
  channelTypes.some(({ type }) => channels.value[type]?.configured),
)
const activeChannelMeta = computed(
  () => channelTypes.find((channel) => channel.type === activeChannel.value) || channelTypes[0],
)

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
  const nextChannels = emptyChannelState()
  for (const channel of settings.channels || []) {
    if (nextChannels[channel.type]) Object.assign(nextChannels[channel.type], channel)
  }
  channels.value = nextChannels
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

function selectChannel(type) {
  activeChannel.value = type
  draft.value = { url: '', secret: '' }
}

async function saveChannel() {
  healthMessage.value = ''
  const type = activeChannel.value
  const url = draft.value.url.trim()
  if (!url) {
    healthMessage.value = '请填写 Webhook 地址。'
    return
  }
  channelBusy.value = `${type}:save`
  try {
    applySettings(await api.saveChannel(type, { url, secret: draft.value.secret.trim() }))
    draft.value = { url: '', secret: '' }
    channelResults.value = { ...channelResults.value, [type]: null }
    emit('notify', { type: 'success', message: `${activeChannelMeta.value.label} 通知配置已保存。` })
  } catch (error) {
    healthMessage.value = errorMessage(error)
    emit('notify', { type: 'error', message: healthMessage.value })
  } finally {
    channelBusy.value = ''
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

async function testChannel() {
  healthMessage.value = ''
  const type = activeChannel.value
  channelBusy.value = `${type}:test`
  try {
    const result = await api.testChannel(type, {
      url: draft.value.url.trim(),
      secret: draft.value.secret.trim(),
    })
    channelResults.value = { ...channelResults.value, [type]: result }
    if (result?.ok) {
      emit('notify', { type: 'success', message: '测试通知已发送，请检查群机器人是否收到消息。' })
    } else {
      emit('notify', { type: 'error', message: result?.message || '测试通知发送失败。' })
    }
  } catch (error) {
    healthMessage.value = errorMessage(error)
    emit('notify', { type: 'error', message: healthMessage.value })
  } finally {
    channelBusy.value = ''
  }
}

async function removeChannel() {
  const meta = activeChannelMeta.value
  if (!window.confirm(`确定移除「${meta.label}」通知配置吗？`)) return
  healthMessage.value = ''
  channelBusy.value = `${meta.type}:remove`
  try {
    applySettings(await api.deleteChannel(meta.type))
    draft.value = { url: '', secret: '' }
    channelResults.value = { ...channelResults.value, [meta.type]: null }
    emit('notify', { type: 'success', message: `${meta.label} 通知配置已移除。` })
  } catch (error) {
    healthMessage.value = errorMessage(error)
    emit('notify', { type: 'error', message: healthMessage.value })
  } finally {
    channelBusy.value = ''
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
          <div class="channel-tabs" role="tablist" aria-label="通知渠道">
            <button
              v-for="channel in channelTypes"
              :key="channel.type"
              class="channel-tab"
              :class="{
                active: activeChannel === channel.type,
                configured: channels[channel.type].configured,
              }"
              type="button"
              role="tab"
              :aria-selected="activeChannel === channel.type"
              @click="selectChannel(channel.type)"
            >
              {{ channel.label }}
              <span class="channel-dot" aria-hidden="true"></span>
            </button>
          </div>

          <div class="channel-panel" role="tabpanel">
            <p class="field-hint">{{ activeChannelMeta.hint }}</p>
            <div class="channel-field">
              <label :for="`channel-url-${activeChannel}`">Webhook 地址</label>
              <input
                :id="`channel-url-${activeChannel}`"
                v-model="draft.url"
                class="input mono"
                type="password"
                autocomplete="off"
                spellcheck="false"
                :placeholder="channels[activeChannel].configured
                  ? `已保存（${channels[activeChannel].endpointHost}），输入新地址可替换`
                  : '输入 Webhook 地址'"
                :disabled="Boolean(channelBusy)"
              />
            </div>
            <div v-if="activeChannelMeta.hasSecret" class="channel-field">
              <label :for="`channel-secret-${activeChannel}`">{{ activeChannelMeta.secretLabel }}</label>
              <input
                :id="`channel-secret-${activeChannel}`"
                v-model="draft.secret"
                class="input mono"
                type="password"
                autocomplete="off"
                spellcheck="false"
                :placeholder="channels[activeChannel].hasSecret ? '已保存密钥，留空则继续使用' : '签名密钥（可留空）'"
                :disabled="Boolean(channelBusy)"
              />
            </div>
            <div class="channel-actions">
              <button
                class="btn primary"
                type="button"
                :disabled="Boolean(channelBusy)"
                @click="saveChannel"
              >
                <Save :size="16" />
                {{
                  channelBusy.endsWith(':save')
                    ? '保存中...'
                    : channels[activeChannel].configured
                      ? '替换配置'
                      : '保存配置'
                }}
              </button>
              <button class="btn" type="button" :disabled="Boolean(channelBusy)" @click="testChannel">
                <ShieldCheck :size="16" />
                {{ channelBusy.endsWith(':test') ? '发送中...' : '发送测试' }}
              </button>
              <button
                class="btn danger"
                type="button"
                :disabled="Boolean(channelBusy) || !channels[activeChannel].configured"
                @click="removeChannel"
              >
                <Trash2 :size="16" />
                {{ channelBusy.endsWith(':remove') ? '移除中...' : '移除' }}
              </button>
            </div>
            <p
              v-if="channelResults[activeChannel]"
              class="channel-result"
              :class="channelResults[activeChannel].ok ? 'ok' : 'danger'"
            >
              {{
                channelResults[activeChannel].ok
                  ? '测试通知已发送，请检查群机器人是否收到消息。'
                  : channelResults[activeChannel].message
              }}
            </p>
            <p class="field-hint webhook-hint">已保存的地址与密钥不会回填到页面，避免向其他使用者暴露。</p>
          </div>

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

.channel-tabs {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.channel-tab {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 6px 12px;
  border: 1px solid var(--line-strong);
  border-radius: 999px;
  color: var(--muted);
  background: var(--surface-2);
  font-size: 12px;
  font-weight: 650;
  cursor: pointer;
}

.channel-tab.active {
  border-color: var(--accent);
  color: var(--accent-strong);
  background: var(--accent-soft);
}

.channel-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--line-strong);
}

.channel-tab.configured .channel-dot {
  background: var(--accent);
}

.channel-panel {
  display: grid;
  gap: 10px;
  padding: 14px 16px;
  border: 1px solid var(--line);
  border-radius: 8px;
}

.channel-field {
  display: grid;
  gap: 6px;
}

.channel-field label {
  color: var(--ink);
  font-size: 12px;
  font-weight: 650;
}

.channel-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.channel-actions .btn {
  min-width: 108px;
  justify-content: center;
}

.channel-result {
  margin: 0;
  padding: 8px 10px;
  border: 1px solid var(--line);
  border-radius: 6px;
  font-size: 12px;
  line-height: 1.65;
  word-break: break-word;
}

.channel-result.ok {
  border-color: var(--accent);
  color: var(--accent-strong);
  background: var(--accent-soft);
}

.channel-result.danger {
  border-color: var(--danger);
  color: var(--danger);
  background: var(--danger-soft);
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
  .health-threshold-controls {
    grid-template-columns: 1fr;
  }

  .health-save-button {
    width: 100%;
  }

  .channel-actions .btn {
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
