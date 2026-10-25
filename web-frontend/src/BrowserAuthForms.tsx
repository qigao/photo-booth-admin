import { ActionButton } from './ActionButton'
import { useState, type FormEvent } from 'react'
import { ApiError, createLoginPayload, resolveApiUrl } from './api'
import { createBrowserApiClient } from './session'

type BrowserLoginFormProps = {
  apiBaseUrl: string
  operatorLabel: string
  returnTo?: string
}

export function usesCrossOriginBrowserAuth(apiBaseUrl: string, currentHref: string): boolean {
  const current = new URL(currentHref)
  return new URL(resolveApiUrl(apiBaseUrl, '/api/v1/auth/login'), current).origin !== current.origin
}

export function BrowserLoginForm({ apiBaseUrl, operatorLabel, returnTo }: BrowserLoginFormProps) {
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState('')
  const submit = async (event: FormEvent<HTMLFormElement>) => {
    if (!usesCrossOriginBrowserAuth(apiBaseUrl, window.location.href)) return
    event.preventDefault()
    const values = new FormData(event.currentTarget)
    setSubmitting(true)
    setError('')
    try {
      await createBrowserApiClient(apiBaseUrl).post('/api/v1/auth/login', createLoginPayload({
        username: String(values.get('username') ?? ''),
        password: String(values.get('password') ?? ''),
        operatorSlug: String(values.get('operator_slug') ?? ''),
      }))
      window.location.assign(returnTo || '/')
    } catch (cause) {
      setError(cause instanceof ApiError && cause.status === 401 ? '用户名、密码或运营商标识不正确' : '登录服务暂不可用，请稍后重试')
    } finally {
      setSubmitting(false)
    }
  }

  return <form className="login-form" action={resolveApiUrl(apiBaseUrl, '/api/v1/auth/login')} method="post" onSubmit={event => void submit(event)} aria-busy={submitting}>
    {returnTo && <input type="hidden" name="return_to" value={returnTo} />}
    <label htmlFor="login-username">用户名</label>
    <input id="login-username" name="username" autoComplete="username" required />
    <label htmlFor="login-password">密码</label>
    <input id="login-password" name="password" type="password" autoComplete="current-password" required />
    <label htmlFor="login-operator">{operatorLabel}</label>
    <input id="login-operator" name="operator_slug" autoComplete="organization" aria-describedby="login-operator-help" />
    <small id="login-operator-help" className="field-help">普通运营商账号必填；平台管理员可留空。</small>
    {error && <p className="login-error" role="alert">{error}</p>}
    <ActionButton type="submit" className="primary-button" disabled={submitting}>{submitting ? '登录中…' : '登录'}</ActionButton>
  </form>
}

export function BrowserLogoutForm({ apiBaseUrl }: { apiBaseUrl: string }) {
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState('')
  const submit = async (event: FormEvent<HTMLFormElement>) => {
    if (!usesCrossOriginBrowserAuth(apiBaseUrl, window.location.href)) return
    event.preventDefault()
    setSubmitting(true)
    setError('')
    try {
      await createBrowserApiClient(apiBaseUrl).post('/api/v1/auth/logout', {})
      window.location.assign('/login')
    } catch {
      setError('退出失败，请重试')
      setSubmitting(false)
    }
  }

  return <form action={resolveApiUrl(apiBaseUrl, '/api/v1/auth/logout')} method="post" onSubmit={event => void submit(event)} aria-busy={submitting}>
    <ActionButton type="submit" className="text-button" disabled={submitting}>{submitting ? '退出中…' : '退出登录'}</ActionButton>
    {error && <span className="sr-only" role="alert">{error}</span>}
  </form>
}
