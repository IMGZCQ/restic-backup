<script setup>
import { computed, ref } from 'vue'
import {
  CirclePlus,
  Cloud,
  Database,
  FolderOpen,
  KeyRound,
  LockKeyhole,
  Network,
  Pencil,
  Plus,
  Server,
  Trash2,
  TriangleAlert,
} from 'lucide-vue-next'
import { api, errorMessage } from '../api'
import { formatSFTPEndpoint, parseSFTPLocation } from '../repository-location'
import AuthorizedPathPicker from './AuthorizedPathPicker.vue'
import ModalShell from './ModalShell.vue'

const props = defineProps({
  repository: { type: Object, default: null },
  runtimeMode: { type: String, default: 'root' },
})

const emit = defineEmits(['close', 'created', 'updated'])

const modes = [
  { id: 'local', label: '本机目录', hint: '当前设备上的绝对路径', icon: FolderOpen },
  { id: 'sftp', label: 'SSH / SFTP', hint: '另一台 Linux 或 NAS', icon: Network },
  { id: 'remote', label: '对象远端', hint: 'S3、B2、REST 等服务', icon: Cloud },
]

const editing = computed(() => Boolean(props.repository?.id))
const storedSSHPassword = computed(
  () => Boolean(props.repository?.sftp?.hasPassword),
)

function isAbsoluteLocalPath(value) {
  const path = String(value || '').trim()
  return path.startsWith('/') || /^[A-Za-z]:[\\/]/.test(path)
}

function initialForm() {
  const repository = props.repository
  const location = String(repository?.location || '')
  const sftpLocation = /^sftp:/i.test(location)
  const parsedSFTP = sftpLocation ? parseSFTPLocation(location) : null
  let mode = 'local'
  if (sftpLocation) mode = 'sftp'
  else if (location && !isAbsoluteLocalPath(location)) mode = 'remote'

  return {
    name: repository?.name || '',
    mode,
    localPath: mode === 'local' && location ? location : '/vol1/1000/backups/restic',
    remoteLocation: mode === 'remote' ? location : '',
    password: '',
    usePassword: repository ? !Boolean(repository.passwordless) : false,
    env: (repository?.envKeys || []).map((key) => ({ key, value: '', existing: true })),
    ssh: {
      username: parsedSFTP?.username || '',
      host: parsedSFTP?.host || '',
      path: parsedSFTP?.path || '/backup/restic',
      authMode: repository?.sftp?.authMode || 'agent',
      port: repository?.sftp?.port || 22,
      identityFile: repository?.sftp?.identityFile || '',
      acceptNewHostKey: repository?.sftp
        ? Boolean(repository.sftp.acceptNewHostKey)
        : true,
      password: '',
    },
  }
}

const form = ref(initialForm())
const submitting = ref(false)
const message = ref('')
const pathPickerTarget = ref('')
const existingCandidate = ref(null)

const suggestedKeys = [
  'AWS_ACCESS_KEY_ID',
  'AWS_SECRET_ACCESS_KEY',
  'AWS_DEFAULT_REGION',
  'AWS_ENDPOINT',
  'B2_ACCOUNT_ID',
  'B2_ACCOUNT_KEY',
  'AZURE_ACCOUNT_NAME',
  'AZURE_ACCOUNT_KEY',
  'RESTIC_REST_USERNAME',
  'RESTIC_REST_PASSWORD',
  'RCLONE_CONFIG',
  'SWIFT_USERNAME',
  'SWIFT_PASSWORD',
  'OS_AUTH_URL',
  'OS_USERNAME',
  'OS_PASSWORD',
]

const repositoryLocation = computed(() => {
  if (form.value.mode === 'local') {
    return form.value.localPath.trim()
  }
  if (form.value.mode === 'remote') {
    return form.value.remoteLocation.trim()
  }

  const username = form.value.ssh.username.trim()
  const host = form.value.ssh.host.trim()
  const path = form.value.ssh.path.trim()
  if (!username || !host || !path) {
    return ''
  }
  return `sftp:${username}@${host}:${path}`
})

const sshEndpoint = computed(() => formatSFTPEndpoint(
  form.value.ssh.username,
  form.value.ssh.host,
  form.value.ssh.port,
))

function addEnv() {
  form.value.env.push({ key: '', value: '', existing: false })
}

function removeEnv(index) {
  if (form.value.env[index]?.existing) return
  form.value.env.splice(index, 1)
}

function updatePasswordMode() {
  if (!form.value.usePassword) {
    form.value.password = ''
  }
}

function selectMode(mode) {
  if (editing.value) return
  form.value.mode = mode
  message.value = ''
}

function selectRepositoryPath(paths) {
  const selectedPath = paths[0]
  if (!selectedPath) return
  if (pathPickerTarget.value === 'local') {
    form.value.localPath = selectedPath
  } else if (pathPickerTarget.value === 'key') {
    form.value.ssh.identityFile = selectedPath
  }
  pathPickerTarget.value = ''
}

function validationMessage() {
  if (!form.value.name.trim()) {
    return '请填写仓库名称。'
  }
  if (!editing.value && form.value.usePassword && !form.value.password) {
    return '请填写仓库加密密码，或取消勾选以创建无密码仓库。'
  }

  if (form.value.mode === 'local') {
    const path = form.value.localPath.trim()
    if (!isAbsoluteLocalPath(path)) {
      return '本机仓库必须填写以 / 开头的绝对路径。'
    }
    if (path.startsWith('/vol1/@appcenter/')) {
      return '应用安装目录不能用作仓库，请选择普通数据目录。'
    }
  }

  if (form.value.mode === 'sftp') {
    const { username, host, path, authMode, port, identityFile, password } = form.value.ssh
    if (!username.trim() || !host.trim() || !path.trim()) {
      return '请填写 SSH 用户名、主机和远端绝对路径。'
    }
    if (/[\x00-\x1f]/.test(`${username}${host}${path}`)) {
      return 'SSH 连接信息包含无效字符。'
    }
    if (!path.trim().startsWith('/')) {
      return 'SFTP 仓库路径必须以 / 开头的远端绝对路径。'
    }
    const portNumber = Number(port)
    if (!Number.isInteger(portNumber) || portNumber < 1 || portNumber > 65535) {
      return 'SSH 端口必须是 1 到 65535 之间的整数。'
    }
    if (authMode === 'key') {
      const key = identityFile.trim()
      if (!key.startsWith('/')) {
        return '私钥必须填写应用可读取的绝对路径。'
      }
    }
    if (authMode === 'password' && !password && !storedSSHPassword.value) {
      return '使用密码认证时必须填写 SSH 登录密码。'
    }
  }

  if (form.value.mode === 'remote') {
    const location = form.value.remoteLocation.trim()
    if (!/^(s3|rest|sftp|b2|azure|gs|rclone|swift):/i.test(location)) {
      return '请填写 restic 支持的远端地址，例如 s3:https://endpoint/bucket/path。'
    }
  }

  return ''
}

function requestBody() {
  const env = {}
  if (form.value.mode === 'remote') {
    for (const row of form.value.env) {
      const key = row.key.trim()
      const value = row.value
      if (!key || !value) continue
      env[key] = value
    }
  }

  const sftp = form.value.mode === 'sftp'
    ? {
        port: Number(form.value.ssh.port),
        authMode: form.value.ssh.authMode,
        identityFile: form.value.ssh.authMode === 'key'
          ? form.value.ssh.identityFile.trim()
          : '',
        acceptNewHostKey: form.value.ssh.acceptNewHostKey,
      }
    : null

  const body = {
    name: form.value.name.trim(),
    location: repositoryLocation.value,
    env,
    sftp,
    sshPassword: form.value.mode === 'sftp' && form.value.ssh.authMode === 'password'
      ? form.value.ssh.password
      : '',
  }
  if (!editing.value) {
    body.password = form.value.usePassword ? form.value.password : ''
    body.passwordless = !form.value.usePassword
  }
  return body
}

async function submit() {
  message.value = validationMessage()
  if (message.value) {
    return
  }

  submitting.value = true
  try {
    const body = requestBody()
    if (editing.value) {
      const response = await api.updateRepository(props.repository.id, body)
      form.value.ssh.password = ''
      emit('updated', response)
    } else {
      const response = await api.createRepository(body)
      form.value.password = ''
      form.value.ssh.password = ''
      if (response.existingRepository) {
        existingCandidate.value = response
        return
      }
      emit('created', response)
    }
  } catch (error) {
    message.value = errorMessage(error)
  } finally {
    submitting.value = false
  }
}

async function discardExistingCandidate() {
  if (!existingCandidate.value || submitting.value) return false
  submitting.value = true
  message.value = ''
  try {
    await api.deleteRepository(existingCandidate.value.repository.id)
    existingCandidate.value = null
    return true
  } catch (error) {
    message.value = errorMessage(error)
    return false
  } finally {
    submitting.value = false
  }
}

async function returnToEdit() {
  if (await discardExistingCandidate()) {
    message.value = '请修改仓库信息后，再次创建或连接。'
  }
}

function confirmExistingRepository() {
  if (!existingCandidate.value || submitting.value) return
  const response = existingCandidate.value
  existingCandidate.value = null
  emit('created', response)
}

async function closeForm() {
  if (submitting.value) return
  if (existingCandidate.value && !(await discardExistingCandidate())) return
  emit('close')
}
</script>

<template>
  <ModalShell
    :title="editing ? '编辑备份仓库' : '新建或连接仓库'"
    :description="editing
      ? '修改仓库名称和连接凭据；仓库地址创建后不可修改，如需更换位置请添加新仓库。'
      : '填写仓库位置后会自动检查：空位置将创建新仓库；已有仓库会验证密码并连接。'"
    wide
    @close="closeForm"
  >
    <form id="repository-form" class="section-stack" @submit.prevent="submit">
      <div class="mode-grid" role="group" aria-label="仓库保存位置">
        <button
          v-for="mode in modes"
          :key="mode.id"
          class="mode-option"
          :class="{ active: form.mode === mode.id }"
          type="button"
          :aria-pressed="form.mode === mode.id"
          :disabled="editing"
          @click="selectMode(mode.id)"
        >
          <component :is="mode.icon" :size="18" />
          <span>
            <strong>{{ mode.label }}</strong>
            <small>{{ mode.hint }}</small>
          </span>
        </button>
      </div>

      <div class="form-grid">
        <div class="field">
          <label for="repo-name">仓库名称</label>
          <input
            id="repo-name"
            v-model="form.name"
            class="input"
            maxlength="80"
            placeholder="例如：家庭照片"
            autofocus
          />
        </div>

        <div v-if="!editing" class="field">
          <label class="check-row password-mode">
            <input
              id="repo-use-password"
              v-model="form.usePassword"
              type="checkbox"
              @change="updatePasswordMode"
            />
            <span>使用仓库加密密码</span>
          </label>
          <input
            id="repo-password"
            v-model="form.password"
            class="input"
            type="password"
            aria-label="仓库加密密码"
            autocomplete="new-password"
            :disabled="!form.usePassword"
            :placeholder="form.usePassword ? '请使用强密码' : '未启用加密密码'"
          />
        </div>
        <div v-else class="field">
          <span class="field-label">仓库加密密码</span>
          <div class="read-only-value">
            <LockKeyhole :size="15" />
            <span>{{ form.usePassword ? '已设置，编辑时不会更改' : '当前为无密码仓库' }}</span>
          </div>
          <span class="field-hint">更换仓库加密密码需要执行 restic 密钥迁移，本版本不会自动修改。</span>
        </div>

        <template v-if="form.mode === 'local'">
          <div class="field full">
            <label for="repo-local-path">本机仓库目录</label>
            <div class="path-input-row">
              <input
                id="repo-local-path"
                v-model="form.localPath"
                class="input mono"
                placeholder="/vol1/1000/backups/restic"
                :readonly="editing"
              />
              <button
                v-if="!editing"
                class="btn"
                type="button"
                :disabled="submitting"
                @click="pathPickerTarget = 'local'"
              >
                <FolderOpen :size="16" />
                选择目录
              </button>
            </div>
            <span class="field-hint">
              {{ editing
                ? '仓库地址是仓库身份的一部分，创建后不能修改。'
                : '这是备份目的地；目录可尚不存在，restic 初始化时会创建仓库文件。' }}
            </span>
          </div>
        </template>

        <template v-else-if="form.mode === 'sftp'">
          <div class="field full sftp-heading">
            <span class="field-label">SSH / SFTP 目的地</span>
            <span class="field-hint">
              支持 ssh-agent、私钥文件或 SSH 登录密码。密钥认证通常更安全，适合长期运行。
            </span>
          </div>
          <div class="field">
            <label for="sftp-user">SSH 用户</label>
            <input
              id="sftp-user"
              v-model="form.ssh.username"
              class="input mono"
              placeholder="root"
              :readonly="editing"
            />
          </div>
          <div class="field">
            <label for="sftp-host">主机名或 IP</label>
            <input
              id="sftp-host"
              v-model="form.ssh.host"
              class="input mono"
              placeholder="192.168.1.20"
              :readonly="editing"
            />
          </div>
          <div class="field full">
            <label for="sftp-path">远端仓库绝对路径</label>
            <input
              id="sftp-path"
              v-model="form.ssh.path"
              class="input mono"
              placeholder="/volume1/backups/restic"
              :readonly="editing"
            />
          </div>
          <div class="field">
            <label for="sftp-auth">SSH 认证方式</label>
            <select id="sftp-auth" v-model="form.ssh.authMode" class="select">
              <option value="agent">系统 SSH 密钥 / ssh-agent</option>
              <option value="key">指定私钥文件</option>
              <option value="password">SSH 登录密码</option>
            </select>
          </div>
          <div class="field">
            <label for="sftp-port">SSH 端口</label>
            <input
              id="sftp-port"
              v-model.number="form.ssh.port"
              class="input mono"
              type="number"
              min="1"
              max="65535"
              inputmode="numeric"
            />
          </div>
          <div v-if="form.ssh.authMode === 'key'" class="field full">
            <label for="sftp-key">私钥文件绝对路径</label>
            <div class="path-input-row">
              <input
                id="sftp-key"
                v-model="form.ssh.identityFile"
                class="input mono"
                placeholder="/vol1/@apphome/restic-backup/.ssh/id_ed25519"
              />
              <button
                class="btn"
                type="button"
                :disabled="submitting"
                @click="pathPickerTarget = 'key'"
              >
                <KeyRound :size="16" />
                选择私钥
              </button>
            </div>
            <span class="field-hint">私钥必须可由当前应用运行用户读取；加密私钥应先加入 ssh-agent。</span>
          </div>
          <div v-if="form.ssh.authMode === 'password'" class="field full">
            <label for="sftp-password">SSH 登录密码</label>
            <input
              id="sftp-password"
              v-model="form.ssh.password"
              class="input"
              type="password"
              autocomplete="new-password"
              :placeholder="storedSSHPassword ? '留空则保留已保存的 SSH 密码' : '请输入目标服务器的 SSH 登录密码'"
            />
            <span class="field-hint">
              密码只保存于当前应用的私有数据目录，不会回传到界面或写入日志。
            </span>
          </div>
          <div class="field full">
            <label class="check-row">
              <input v-model="form.ssh.acceptNewHostKey" type="checkbox" />
              <span>首次连接时自动接受目标服务器主机密钥（StrictHostKeyChecking=accept-new）</span>
            </label>
          </div>
          <div v-if="sshEndpoint" class="location-preview field full">
            <span>SSH 连接端点</span>
            <code>{{ sshEndpoint }}</code>
            <span class="preview-label">SFTP 仓库路径</span>
            <code>{{ form.ssh.path.trim() }}</code>
            <span class="preview-label">restic 仓库地址</span>
            <code>{{ repositoryLocation }}</code>
            <span class="field-hint">端口通过 OpenSSH 参数传递，因此 restic 仓库地址本身不包含端口。</span>
          </div>
          <div class="notice field full">
            <KeyRound :size="16" />
            <span>
              这里的 SSH 登录密码用于连接 SFTP 服务器；上方的仓库加密密码用于 restic 加密数据，两者不是同一个密码。
            </span>
          </div>
        </template>

        <template v-else>
          <div class="field full">
            <label for="repo-remote-location">远端仓库地址</label>
            <input
              id="repo-remote-location"
              v-model="form.remoteLocation"
              class="input mono"
              placeholder="s3:https://endpoint/bucket/path"
              :readonly="editing"
            />
            <span class="field-hint">
              {{ editing
                ? '仓库地址创建后不可修改；下方后端凭据仍可更新。'
                : '地址格式由存储服务或 restic 后端决定；下方变量提供账号、密钥、端点或凭据文件路径。' }}
            </span>
          </div>
        </template>
      </div>

      <div v-if="form.mode === 'remote'" class="field env-section">
        <div class="env-title">
          <div>
            <span class="field-label">后端环境变量</span>
            <span class="field-hint">
              例如 AWS_ACCESS_KEY_ID 填访问密钥 ID，AWS_SECRET_ACCESS_KEY 填对应私钥。
              {{ editing ? '已有值不会显示；留空会保留原值。' : '' }}
            </span>
          </div>
          <button class="btn small" type="button" @click="addEnv">
            <Plus :size="14" />
            添加变量
          </button>
        </div>

        <div v-if="form.env.length" class="env-list">
          <div v-for="(row, index) in form.env" :key="`${row.key}-${index}`" class="env-row">
            <input
              v-model="row.key"
              class="input mono"
              list="backend-env-keys"
              placeholder="变量名"
              :readonly="row.existing"
            />
            <input
              v-model="row.value"
              class="input mono"
              type="password"
              :placeholder="row.existing ? '留空保留原值' : '对应的账号、密钥、端点或文件路径'"
              autocomplete="off"
            />
            <button
              v-if="!row.existing"
              class="icon-btn"
              type="button"
              aria-label="删除变量"
              @click="removeEnv(index)"
            >
              <Trash2 :size="16" />
            </button>
            <span v-else class="existing-env"><LockKeyhole :size="14" /></span>
          </div>
          <datalist id="backend-env-keys">
            <option v-for="key in suggestedKeys" :key="key" :value="key"></option>
          </datalist>
        </div>
        <div v-else class="notice">
          <Server :size="16" />
          <span>可选。需要静态凭据时再添加变量；SFTP 模式不需要这些后端变量。</span>
        </div>
      </div>

      <div v-if="editing" class="notice warning">
        <TriangleAlert :size="16" />
        <span>
          仓库地址是创建后的固定身份，本页不能修改。如需使用另一个路径，请返回仓库列表添加仓库。
        </span>
      </div>
      <div v-else class="notice warning">
        <KeyRound :size="16" />
        <span>仓库加密密码用于保护备份数据；请另行安全保管，遗失后通常无法恢复仓库内容。</span>
      </div>

      <div v-if="existingCandidate" class="notice existing-repository-notice" role="status">
        <Database :size="16" />
        <div>
          <strong>检测到已有 Restic 仓库</strong>
          <p>仓库密码验证通过，可以连接并读取其中已有的备份快照。</p>
          <div class="existing-repository-actions">
            <button class="btn" type="button" :disabled="submitting" @click="returnToEdit">
              返回修改
            </button>
            <button class="btn primary" type="button" :disabled="submitting" @click="confirmExistingRepository">
              连接已有仓库
            </button>
          </div>
        </div>
      </div>

      <div v-if="message" class="notice danger" role="alert">{{ message }}</div>
    </form>

    <AuthorizedPathPicker
      v-if="pathPickerTarget === 'local'"
      title="选择本机仓库目录"
      :initial-path="form.localPath || '/'"
      selection="directories"
      confirm-text="使用当前目录"
      :runtime-mode="runtimeMode"
      @close="pathPickerTarget = ''"
      @select="selectRepositoryPath"
    />
    <AuthorizedPathPicker
      v-else-if="pathPickerTarget === 'key'"
      title="选择 SSH 私钥文件"
      :initial-path="form.ssh.identityFile || '/'"
      selection="files"
      confirm-text="使用此私钥"
      :runtime-mode="runtimeMode"
      @close="pathPickerTarget = ''"
      @select="selectRepositoryPath"
    />

    <template #footer>
      <button class="btn" type="button" :disabled="submitting" @click="closeForm">取消</button>
      <button
        v-if="!existingCandidate"
        class="btn primary"
        type="submit"
        form="repository-form"
        :disabled="submitting"
      >
        <Pencil v-if="editing" :size="16" />
        <CirclePlus v-else :size="16" />
        {{ submitting ? '正在验证...' : editing ? '保存修改' : '创建或连接' }}
      </button>
    </template>
  </ModalShell>
</template>

<style scoped>
.mode-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 8px;
}

.mode-option {
  min-width: 0;
  min-height: 68px;
  border: 1px solid var(--line);
  border-radius: 7px;
  background: var(--surface-2);
  color: var(--muted);
  display: flex;
  align-items: flex-start;
  gap: 9px;
  padding: 11px;
  text-align: left;
  cursor: pointer;
}

.mode-option:hover {
  border-color: var(--line-strong);
  color: var(--ink);
}

.mode-option:disabled {
  cursor: default;
  opacity: 0.72;
}

.mode-option:disabled:hover {
  border-color: var(--line);
  color: var(--muted);
}

.mode-option.active:disabled:hover {
  border-color: var(--accent);
  color: var(--accent-strong);
}

.mode-option.active {
  border-color: var(--accent);
  background: var(--accent-soft);
  color: var(--accent-strong);
  box-shadow: inset 0 0 0 1px var(--accent);
}

.mode-option svg {
  flex: none;
  margin-top: 2px;
}

.mode-option span {
  min-width: 0;
  display: grid;
  gap: 4px;
}

.mode-option strong {
  color: inherit;
  font-size: 13px;
}

.mode-option small {
  color: var(--muted);
  font-size: 10px;
  line-height: 1.4;
}

.sftp-heading {
  padding-top: 4px;
}

.location-preview {
  border: 1px solid var(--line);
  border-radius: 6px;
  background: var(--surface-2);
  padding: 9px 11px;
}

.location-preview span {
  display: block;
  color: var(--muted);
  font-size: 10px;
}

.location-preview .preview-label {
  margin-top: 10px;
}

.location-preview code {
  display: block;
  margin-top: 4px;
  overflow-wrap: anywhere;
  font-size: 11px;
}

.read-only-value {
  min-height: 38px;
  display: flex;
  align-items: center;
  gap: 8px;
  border: 1px solid var(--line);
  border-radius: 6px;
  background: var(--surface-2);
  color: var(--muted);
  padding: 0 11px;
  font-size: 12px;
}

.password-mode {
  margin-bottom: 2px;
}

.existing-repository-notice {
  display: grid;
  grid-template-columns: 18px minmax(0, 1fr);
  align-items: start;
  border-color: color-mix(in srgb, var(--accent) 38%, var(--line));
  background: var(--accent-soft);
}

.existing-repository-notice > svg {
  margin-top: 2px;
}

.existing-repository-notice strong {
  color: var(--ink);
  font-size: 13px;
}

.existing-repository-notice p {
  margin: 4px 0 0;
  color: var(--muted);
  font-size: 12px;
}

.existing-repository-actions {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  margin-top: 12px;
}

.env-section {
  border-top: 1px solid var(--line);
  padding-top: 15px;
}

.env-title {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
}

.env-title > div {
  display: grid;
  gap: 4px;
}

.env-list {
  display: grid;
  gap: 8px;
  margin-top: 9px;
}

.env-row {
  display: grid;
  grid-template-columns: minmax(170px, 0.9fr) minmax(180px, 1.1fr) 36px;
  gap: 8px;
}

.existing-env {
  width: 36px;
  height: 36px;
  display: grid;
  place-items: center;
  color: var(--muted);
}

@media (max-width: 720px) {
  .mode-grid {
    grid-template-columns: 1fr;
  }

  .env-title {
    flex-direction: column;
  }
}

@media (max-width: 560px) {
  .env-row {
    grid-template-columns: 1fr 36px;
  }

  .env-row .input:nth-child(2) {
    grid-column: 1 / -1;
    grid-row: 2;
  }

  .env-row .icon-btn,
  .env-row .existing-env {
    grid-column: 2;
    grid-row: 1;
  }
}
</style>
