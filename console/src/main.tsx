import React from 'react'
import ReactDOM from 'react-dom/client'
import { HashRouter } from 'react-router-dom'
import App from './App'
import { applyTheme, readThemePreference } from './theme'
import { verifyAdminSession } from './sessionBootstrap.ts'
import './styles.css'
import './appearancePresets.css'
import './navigationRefinement.css'
import './accessibility.css'

declare global {
  interface Window {
    __PIVOTFLOW_AUTH_REDIRECTING__?: boolean
  }
}

const TOKEN_KEY = 'pivotflow_token'
const EXPIRY_KEY = 'pivotflow_token_expiry'

// A blocked preference store must not prevent a recoverable login screen.
try { applyTheme(readThemePreference()) } catch { /* retain the boot theme */ }

function loginURL(error?: string): string {
  const redirect = `${window.location.pathname}${window.location.search}${window.location.hash}`
  const params = new URLSearchParams({ redirect })
  if (error) params.set('error', error)
  return `/web/auth/?${params}`
}

function clearSession(): void {
  try {
    localStorage.removeItem(TOKEN_KEY)
    localStorage.removeItem(EXPIRY_KEY)
    localStorage.removeItem('pivotflow_web_role')
  } catch { /* a blocked store cannot be cleared */ }
}

function redirectToLogin(error?: string): void {
  clearSession()
  window.__PIVOTFLOW_AUTH_REDIRECTING__ = true
  window.location.replace(loginURL(error))
}

function renderConsole(): void {
  ReactDOM.createRoot(document.getElementById('root')!).render(
    <React.StrictMode><HashRouter><App /></HashRouter></React.StrictMode>,
  )
}

let booting = false

function showBootstrapRetry(message: string): void {
  const root = document.getElementById('root')!
  const screen = document.createElement('div')
  screen.className = 'console-boot'
  const content = document.createElement('div')
  content.style.flexDirection = 'column'
  const status = document.createElement('span')
  status.setAttribute('role', 'alert')
  status.textContent = message
  const retry = document.createElement('button')
  retry.type = 'button'
  retry.className = 'primary-button'
  retry.textContent = '重试连接'
  retry.addEventListener('click', () => {
    retry.disabled = true
    status.textContent = '正在验证登录状态…'
    void bootstrap()
  })
  content.append(status, retry)
  screen.append(content)
  root.replaceChildren(screen)
  retry.focus()
}

async function bootstrap(): Promise<void> {
  if (booting) return
  booting = true
  try {
    // Rechecking can overlap a new login in a different window. Neither an old
    // rejection nor an old successful role may decide the new identity's state.
    for (let attempt = 0; attempt < 4; attempt++) {
      const token = localStorage.getItem(TOKEN_KEY)
      const expiry = Number(localStorage.getItem(EXPIRY_KEY) || 0)
      if (!token || !Number.isFinite(expiry) || expiry < 0 || (expiry > 0 && Date.now() >= expiry)) {
        redirectToLogin()
        return
      }
      const result = await verifyAdminSession(token)
      if (localStorage.getItem(TOKEN_KEY) !== token) continue
      if (result.kind === 'invalid') redirectToLogin(result.message)
      else if (result.kind === 'retry') showBootstrapRetry(result.message)
      else {
        localStorage.setItem('pivotflow_web_role', 'admin')
        renderConsole()
      }
      return
    }
    showBootstrapRetry('登录会话持续变化，请重试核对当前登录状态。')
  } catch (_) {
    showBootstrapRetry('无法读取浏览器登录状态，请允许本站存储后重试。')
  } finally { booting = false }
}

if (!window.__PIVOTFLOW_AUTH_REDIRECTING__) void bootstrap()
