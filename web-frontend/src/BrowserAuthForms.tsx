import { resolveApiUrl } from './api'

type BrowserLoginFormProps = {
  apiBaseUrl: string
  operatorLabel: string
}

export function BrowserLoginForm({ apiBaseUrl, operatorLabel }: BrowserLoginFormProps) {
  return <form className="login-form" action={resolveApiUrl(apiBaseUrl, '/api/v1/auth/login')} method="post">
    <label htmlFor="login-username">用户名</label>
    <input id="login-username" name="username" autoComplete="username" required />
    <label htmlFor="login-password">密码</label>
    <input id="login-password" name="password" type="password" autoComplete="current-password" required />
    <label htmlFor="login-operator">{operatorLabel}</label>
    <input id="login-operator" name="operator_slug" autoComplete="organization" />
    <button type="submit" className="primary-button">登录</button>
  </form>
}

export function BrowserLogoutForm({ apiBaseUrl }: { apiBaseUrl: string }) {
  return <form action={resolveApiUrl(apiBaseUrl, '/api/v1/auth/logout')} method="post">
    <button type="submit" className="text-button">退出登录</button>
  </form>
}
