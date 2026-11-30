import { createApp } from 'vue'
import App from './App.vue'
import { handleAppAuthCallback } from './app-auth'
import './style.css'

if (!handleAppAuthCallback()) {
  createApp(App).mount('#app')
}
