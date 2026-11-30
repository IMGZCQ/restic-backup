<script setup>
import { Ban, ShieldAlert } from 'lucide-vue-next'
import { computed } from 'vue'
import JobProgress from './JobProgress.vue'
import { getCheckFailureGuidance } from '../check-guidance'
import {
  friendlyErrorMessage,
  friendlyJobMessage,
  hasTechnicalDetails,
  technicalErrorMessage,
} from '../error-message'
import { formatBytes, formatDate, formatNumber, statusLabel } from '../format'

const props = defineProps({
  job: { type: Object, required: true },
  cancelling: { type: Boolean, default: false },
})

defineEmits(['cancel'])

const restoreResult = computed(() => {
  const result = props.job?.result
  if (props.job?.action !== 'restore' || !result || typeof result !== 'object') return null
  return result
})

const checkFailureGuidance = computed(() => getCheckFailureGuidance(props.job))
const displayMessage = computed(() => friendlyJobMessage(props.job))
const friendlyWarning = computed(() => friendlyErrorMessage(props.job?.warning))
const friendlyError = computed(() => friendlyErrorMessage(props.job?.error))
const technicalOutput = computed(() => {
  const details = []
  if (props.job?.warning && hasTechnicalDetails(props.job.warning, friendlyWarning.value)) {
    details.push(technicalErrorMessage(props.job.warning))
  }
  if (props.job?.error && hasTechnicalDetails(props.job.error, friendlyError.value)) {
    details.push(technicalErrorMessage(props.job.error))
  }
  return details.filter(Boolean).join('\n\n')
})

function conflictPolicyLabel(value) {
  return {
    'if-changed': '内容有变更才覆盖',
    always: '一律覆盖',
    'if-newer': '仅在目标文件更旧时覆盖',
    never: '不覆盖，跳过现有文件',
  }[value] || value || '未指定'
}

function verificationLabel(value) {
  return {
    'not-requested': '未要求',
    passed: '已通过',
    failed: '失败',
  }[value] || '未要求'
}
</script>

<template>
  <div class="section-stack">
    <dl class="detail-kv">
      <div><dt>任务 ID</dt><dd class="mono">{{ job.id }}</dd></div>
      <div><dt>状态</dt><dd>{{ statusLabel(job.status) }}</dd></div>
      <div><dt>创建时间</dt><dd>{{ formatDate(job.createdAt) }}</dd></div>
      <div><dt>开始时间</dt><dd>{{ formatDate(job.startedAt) }}</dd></div>
      <div><dt>结束时间</dt><dd>{{ formatDate(job.finishedAt) }}</dd></div>
    </dl>

    <div class="job-message">{{ displayMessage }}</div>
    <JobProgress :progress="job.progress" :status="job.status" />

    <div v-if="job.warning" class="notice warning">{{ friendlyWarning }}</div>
    <section
      v-if="checkFailureGuidance"
      class="check-guidance"
      :class="checkFailureGuidance.tone"
      role="alert"
    >
      <div class="check-guidance-head">
        <span class="check-guidance-icon"><ShieldAlert :size="20" /></span>
        <div>
          <span class="check-guidance-eyebrow">{{ checkFailureGuidance.eyebrow }}</span>
          <strong>{{ checkFailureGuidance.title }}</strong>
          <p>{{ checkFailureGuidance.summary }}</p>
        </div>
      </div>
      <ol>
        <li v-for="step in checkFailureGuidance.steps" :key="step">{{ step }}</li>
      </ol>
      <p class="check-guidance-foot">{{ checkFailureGuidance.footer }}</p>
    </section>
    <div v-else-if="job.error" class="notice danger">{{ friendlyError }}</div>

    <details v-if="technicalOutput" class="technical-details">
      <summary>查看给技术人员看的原始错误</summary>
      <pre>{{ technicalOutput }}</pre>
    </details>

    <section v-if="restoreResult" class="restore-result">
      <div class="log-title">还原结果</div>
      <dl class="detail-kv restore-result-kv">
        <div>
          <dt>Restic 已处理条目</dt>
          <dd>{{ formatNumber(restoreResult.restored) }} 项</dd>
        </div>
        <div v-if="Number(restoreResult.selectedPaths) > 0">
          <dt>指定路径</dt>
          <dd>{{ formatNumber(restoreResult.selectedPaths) }} 项</dd>
        </div>
        <div>
          <dt>失败条目</dt>
          <dd>{{ formatNumber(restoreResult.failed) }} 项</dd>
        </div>
        <div>
          <dt>跳过条目</dt>
          <dd>
            {{ restoreResult.skippedReported ? `${formatNumber(restoreResult.skipped)} 项` : '未提供' }}
          </dd>
        </div>
        <div>
          <dt>已还原大小</dt>
          <dd>{{ formatBytes(restoreResult.bytesRestored) }}</dd>
        </div>
        <div>
          <dt>目标目录</dt>
          <dd class="mono">{{ restoreResult.effectiveTarget || restoreResult.target || '未提供' }}</dd>
        </div>
        <div>
          <dt>冲突策略</dt>
          <dd>{{ conflictPolicyLabel(restoreResult.conflictPolicy) }}</dd>
        </div>
        <div>
          <dt>校验结果</dt>
          <dd>{{ verificationLabel(restoreResult.verification) }}</dd>
        </div>
      </dl>
      <div v-if="restoreResult.verification === 'failed'" class="notice danger">
        文件校验失败，请检查任务日志和目标目录状态。
      </div>
      <div v-else-if="!restoreResult.skippedReported" class="notice">
        <template v-if="restoreResult.conflictPolicy === 'if-newer'">
          目标文件比备份文件新或时间相同时会保留。restic
          当前不会单独返回这类跳过数量，因此这里显示为“未提供”。
        </template>
        <template v-else>
          当前 restic 输出没有提供跳过条目数量，因此显示为“未提供”，不代表跳过数量为零。
        </template>
      </div>
      <div v-if="Number(restoreResult.selectedPaths) > 0" class="notice">
        “Restic 已处理条目”可能包含父目录节点，不等同于本次指定的路径数量。
      </div>
    </section>

    <div>
      <div class="log-title">任务日志</div>
      <pre v-if="job.logs?.length" class="log-box">{{ job.logs.join('\n') }}</pre>
      <div v-else class="log-box muted">
        {{
          job.status === 'failed'
            ? '任务在生成命令日志前已经失败，失败原因请查看上方提示。'
            : '本次任务没有产生额外的命令日志。'
        }}
      </div>
    </div>

    <button
      v-if="['queued', 'running'].includes(job.status)"
      class="btn danger"
      type="button"
      :disabled="cancelling"
      @click="$emit('cancel')"
    >
      <Ban :size="16" />
      {{ cancelling ? '正在取消…' : '取消任务' }}
    </button>
  </div>
</template>

<style scoped>
.restore-result {
  display: grid;
  gap: 10px;
  padding: 12px;
  border: 1px solid var(--line);
  border-radius: 7px;
  background: var(--surface-2);
}

.restore-result-kv {
  gap: 8px;
}

.restore-result-kv dd {
  min-width: 0;
  overflow-wrap: anywhere;
}

.check-guidance {
  display: grid;
  gap: 12px;
  padding: 14px;
  border: 1px solid #e0beb5;
  border-radius: 7px;
  background: var(--danger-soft);
  color: #78372a;
}

.check-guidance.warning {
  border-color: #e3c9a7;
  background: var(--warning-soft);
  color: #735027;
}

.check-guidance-head {
  display: flex;
  align-items: flex-start;
  gap: 10px;
}

.check-guidance-icon {
  display: inline-grid;
  flex: none;
  width: 30px;
  height: 30px;
  place-items: center;
  border-radius: 50%;
  background: rgba(120, 55, 42, 0.1);
}

.check-guidance.warning .check-guidance-icon {
  background: rgba(115, 80, 39, 0.1);
}

.check-guidance-head strong,
.check-guidance-head p {
  display: block;
}

.check-guidance-head strong {
  margin-top: 2px;
  font-size: 14px;
  line-height: 1.45;
}

.check-guidance-head p {
  margin: 5px 0 0;
  font-size: 12px;
  line-height: 1.65;
}

.check-guidance-eyebrow {
  display: block;
  font-size: 11px;
  font-weight: 700;
  letter-spacing: 0;
  opacity: 0.8;
}

.check-guidance ol {
  display: grid;
  gap: 6px;
  margin: 0;
  padding-left: 24px;
  font-size: 12px;
  line-height: 1.65;
}

.check-guidance-foot {
  margin: 0;
  padding-top: 10px;
  border-top: 1px solid currentColor;
  font-size: 12px;
  font-weight: 650;
  line-height: 1.6;
  opacity: 0.9;
}

.technical-details {
  border-top: 1px solid var(--line);
  padding-top: 10px;
}

.technical-details summary {
  width: fit-content;
  color: var(--muted);
  cursor: pointer;
  font-size: 12px;
  line-height: 1.5;
}

.technical-details pre {
  margin: 8px 0 0;
  padding: 10px;
  overflow: auto;
  border-radius: 6px;
  background: var(--surface-2);
  color: var(--muted);
  font-size: 11px;
  line-height: 1.55;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
</style>
