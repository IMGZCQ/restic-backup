<script setup>
import {
  Camera,
  Database,
  ExternalLink,
  FolderInput,
  Github,
  HeartHandshake,
  Info,
  UsersRound,
} from 'lucide-vue-next'
import supportQR from '../assets/support-qr.webp'

defineProps({
  system: { type: Object, default: () => ({}) },
})
</script>

<template>
  <div class="page">
    <header class="page-head">
      <div class="page-title">
        <h2>关于</h2>
        <p>上手指引、应用介绍与维护支持。</p>
      </div>
    </header>

    <section class="panel onboarding-panel" aria-labelledby="onboarding-title">
      <header class="panel-head">
        <div>
          <h3 id="onboarding-title">上手三部曲</h3>
          <p>按顺序完成仓库、快照与还原</p>
        </div>
      </header>
      <ol class="onboarding-steps">
        <li>
          <span class="onboarding-number">1</span>
          <div>
            <strong>创建备份仓库</strong>
            <p>为备份还原创建一个快照仓库</p>
          </div>
          <Database :size="20" />
        </li>
        <li>
          <span class="onboarding-number">2</span>
          <div>
            <strong>创建备份任务</strong>
            <p>在仓库内创建一个备份任务</p>
          </div>
          <Camera :size="20" />
        </li>
        <li>
          <span class="onboarding-number">3</span>
          <div>
            <strong>选择快照还原</strong>
            <p>在仓库内选择快照执行还原</p>
          </div>
          <FolderInput :size="20" />
        </li>
      </ol>
    </section>

    <section class="panel about-panel">
      <header class="panel-head">
        <div>
          <h3>关于</h3>
          <p>应用简介和维护支持</p>
        </div>
      </header>
      <div class="panel-body about-body">
        <div class="about-intro">
          <span class="about-icon"><Info :size="19" /></span>
          <div>
            <h4>
              Restic Backup
              <span class="app-version">v{{ system.version || '未知' }}</span>
            </h4>
            <p>
              基于 Restic 核心打造的可视化备份应用。支持本地到本地及 SSH/SFTP 远端仓库，
              以备份仓库和快照的形式完成备份、还原与仓库维护。
            </p>
            <a
              class="about-repo"
              href="https://github.com/IMGZCQ/restic-backup"
              target="_blank"
              rel="noopener noreferrer"
            >
              <Github :size="14" />
              <span>https://github.com/IMGZCQ/restic-backup</span>
              <ExternalLink :size="12" />
            </a>
          </div>
        </div>

        <div class="identity-info">
          <span class="about-icon"><UsersRound :size="19" /></span>
          <div>
            <h4>作者与交流</h4>
            <div class="identity-grid">
              <div class="identity-item">
                <span>作者</span>
                <strong>米恋泥</strong>
              </div>
              <div class="identity-item">
                <span>企鹅群</span>
                <strong>1039270739</strong>
              </div>
            </div>
          </div>
        </div>

        <div class="support-info">
          <span class="about-icon"><HeartHandshake :size="19" /></span>
          <div>
            <h4>投喂与支持</h4>
            <p>
              如果您觉得这个工具对您有帮助，欢迎赞赏支持开发者，您的支持是我持续开发和维护的动力。
            </p>
            <details class="pay-fold">
              <summary>
                <span>投喂入口</span>
                <span class="pay-hint">点击展开</span>
              </summary>
              <div class="pay-fold-body">
                <img :src="supportQR" alt="微信支付与支付宝投喂二维码" loading="lazy" />
              </div>
            </details>
          </div>
        </div>
      </div>
    </section>
  </div>
</template>

<style scoped>
.onboarding-panel,
.about-panel {
  margin-bottom: 14px;
}

.onboarding-steps {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 0;
  margin: 0;
  padding: 0;
  list-style: none;
}

.onboarding-steps li {
  min-width: 0;
  padding: 18px;
  display: grid;
  grid-template-columns: 32px minmax(0, 1fr) 24px;
  gap: 11px;
  align-items: center;
}

.onboarding-steps li + li {
  border-left: 1px solid var(--line);
}

.onboarding-number {
  width: 32px;
  height: 32px;
  border-radius: 999px;
  display: grid;
  place-items: center;
  background: var(--accent-soft);
  color: var(--accent-strong);
  font-size: 13px;
  font-weight: 750;
}

.onboarding-steps li > svg {
  color: var(--muted);
}

.onboarding-steps strong {
  display: block;
  font-size: 13px;
}

.onboarding-steps p {
  margin: 4px 0 0;
  color: var(--muted);
  font-size: 12px;
  line-height: 1.55;
}

.about-body {
  display: grid;
  gap: 18px;
}

.about-intro,
.identity-info,
.support-info {
  display: grid;
  grid-template-columns: 38px minmax(0, 1fr);
  gap: 12px;
  align-items: start;
}

.about-icon {
  width: 38px;
  height: 38px;
  display: grid;
  place-items: center;
  border-radius: 7px;
  color: var(--accent-strong);
  background: var(--accent-soft);
}

.about-intro h4,
.identity-info h4,
.support-info h4 {
  margin: 1px 0 5px;
  font-size: 14px;
}

.about-intro h4 {
  display: flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: 7px;
}

.app-version {
  color: var(--muted);
  font-size: 12px;
  font-weight: 600;
}

.about-intro p,
.support-info p {
  margin: 0;
  color: var(--muted);
  font-size: 12px;
  line-height: 1.7;
}

.about-repo {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  margin-top: 9px;
  color: var(--accent);
  font-size: 12px;
  font-weight: 650;
  text-decoration: none;
  overflow-wrap: anywhere;
}

.about-repo:hover {
  text-decoration: underline;
}

.about-repo svg {
  flex: none;
}

.support-info {
  padding-top: 2px;
}

.identity-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px;
  margin-top: 10px;
}

.identity-item {
  min-width: 0;
  display: flex;
  align-items: baseline;
  gap: 10px;
  padding: 10px 13px;
  border-left: 3px solid var(--accent);
  background: var(--surface-2);
}

.identity-item span {
  color: var(--muted);
  font-size: 11px;
  font-weight: 600;
  white-space: nowrap;
}

.identity-item strong {
  overflow-wrap: anywhere;
  color: var(--ink);
  font-size: 16px;
  line-height: 1.25;
  white-space: nowrap;
}

.pay-fold {
  margin-top: 12px;
  border: 1px solid var(--line);
  border-radius: 8px;
  overflow: hidden;
}

.pay-fold summary {
  min-height: 38px;
  padding: 8px 12px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  list-style: none;
  cursor: pointer;
  color: var(--accent-strong);
  background: var(--surface-2);
  font-size: 12px;
  font-weight: 650;
}

.pay-fold summary::-webkit-details-marker {
  display: none;
}

.pay-hint {
  color: var(--muted);
  font-size: 11px;
  font-weight: 400;
}

.pay-fold-body {
  padding: 14px;
  border-top: 1px solid var(--line);
  display: flex;
  justify-content: center;
}

.pay-fold-body img {
  width: min(100%, 360px);
  display: block;
  border: 1px solid var(--line);
  border-radius: 8px;
}

@media (max-width: 900px) {
  .onboarding-steps {
    grid-template-columns: 1fr;
  }

  .onboarding-steps li + li {
    border-left: 0;
    border-top: 1px solid var(--line);
  }

  .identity-grid {
    grid-template-columns: 1fr;
  }
}
</style>
