import assert from 'node:assert/strict'
import test from 'node:test'

import {
  friendlyErrorMessage,
  friendlyJobMessage,
  hasTechnicalDetails,
  technicalErrorMessage,
} from '../src/error-message.js'

test('translates a missing repository without exposing raw restic output', () => {
  const raw = [
    'restic exited with code 10: Fatal: repository does not exist:',
    'unable to open config file:',
    'stat /vol1/@appcenter/mdesk/bin/config: no such file or directory',
    'Is there a repository at the following location?',
    '/vol1/@appcenter/mdesk/bin',
  ].join('\n')

  const message = friendlyErrorMessage(raw)
  assert.match(message, /找不到这个备份仓库/)
  assert.match(message, /不会被应用升级或卸载清空/)
  assert.doesNotMatch(message, /Fatal|restic exited|\/vol1\/@appcenter/)
  assert.equal(hasTechnicalDetails(raw, message), true)
})

test('reads nested JSON error payloads', () => {
  const raw = JSON.stringify({
    message_type: 'error',
    error: { message: 'permission denied (publickey,password)' },
    during: 'archival',
  })

  assert.equal(technicalErrorMessage(raw), 'permission denied (publickey,password)')
  assert.match(friendlyErrorMessage(raw), /SSH 登录失败/)
})

test('distinguishes repository password, SFTP, and network failures', () => {
  assert.match(
    friendlyErrorMessage('Fatal: wrong password or no key found'),
    /仓库密码不正确/,
  )
  assert.match(
    friendlyErrorMessage('unable to start the sftp session: unexpected EOF'),
    /没有正常启动 SFTP/,
  )
  assert.match(
    friendlyErrorMessage('ssh: connect to host 10.0.0.2 port 22: Connection refused'),
    /拒绝了连接/,
  )
  assert.match(
    friendlyErrorMessage('dial tcp: i/o timeout'),
    /连接备份仓库超时/,
  )
})

test('turns unknown English failures into a friendly Chinese fallback', () => {
  const message = friendlyErrorMessage('Fatal: vendor specific unexpected failure 9910')
  assert.match(message, /^操作没有完成/)
  assert.match(message, /技术详情/)
  assert.doesNotMatch(message, /Fatal|vendor specific/)
})

test('explains directory creation failures', () => {
  assert.match(friendlyErrorMessage('directory already exists'), /同名目录已经存在/)
  assert.match(friendlyErrorMessage('directory name is invalid'), /目录名称不正确/)
  assert.match(
    friendlyErrorMessage('filesystem directory is not writable'),
    /没有权限在这个目录中新建文件夹/,
  )
})

test('explains when a scheduled backup is skipped because the repository is busy', () => {
  const message = friendlyErrorMessage(
    'Skipped because the repository already has an active job',
  )

  assert.equal(
    message,
    '同一仓库正有任务执行，本次定时备份已跳过。当前任务结束后，下次计划会继续执行。',
  )
})

test('keeps an existing friendly Chinese message', () => {
  const message = '当前没有可用的备份仓库，请先建立仓库。'
  assert.equal(friendlyErrorMessage(message), message)
})

test('uses the underlying job error for failed job summaries', () => {
  const job = {
    action: 'backup',
    status: 'failed',
    message: 'Job failed',
    error: 'restic exited with code 1: context canceled',
  }

  assert.equal(friendlyJobMessage(job), '操作已经取消。')
})

test('shows a successful initialization message instead of a failure fallback', () => {
  const job = {
    action: 'init',
    status: 'success',
    message: 'Repository initialized',
  }

  assert.equal(friendlyJobMessage(job), '备份仓库已经初始化完成。')
})

test('unknown successful job messages never fall back to an error message', () => {
  const job = {
    action: 'backup',
    status: 'success',
    message: 'Vendor-specific operation finished',
  }

  assert.equal(friendlyJobMessage(job), '备份已经完成。')
})

test('explains webhook channel failures', () => {
  assert.match(friendlyErrorMessage('webhook delivery failed'), /无法连接 Webhook 地址/)
  assert.match(friendlyErrorMessage('webhook delivery timed out'), /无法连接 Webhook 地址/)
  assert.match(friendlyErrorMessage('webhook returned HTTP 502'), /异常状态码/)
  assert.match(friendlyErrorMessage('webhook secret is invalid'), /签名密钥不正确/)
  assert.match(friendlyErrorMessage('webhook is not configured'), /还没有保存 Webhook 地址/)
  assert.match(
    friendlyErrorMessage('notification channel type is invalid'),
    /通知渠道类型无效/,
  )
})

test('keeps vendor signature hints readable', () => {
  const raw = '加签校验失败：请检查加签密钥（返回错误 310000：sign not match）'
  assert.equal(friendlyErrorMessage(raw), raw)
})
