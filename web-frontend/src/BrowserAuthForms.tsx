import { resolveApiUrl } from './api'

type BrowserLoginFormProps = {
  apiBaseUrl: string
  operatorLabel: string
  returnTo?: string
}

export function BrowserLoginForm({ apiBaseUrl, operatorLabel, returnTo }: BrowserLoginFormProps) {
  return <form className="login-form" action={resolveApiUrl(apiBaseUrl, '/api/v1/auth/login')} method="post">
    {returnTo && <input type="hidden" name="return_to" value={returnTo} />}
    <label htmlFor="login-username">用户名</label>
    <input id="login-username" name="username" autoComplete="username" required />
    <label htmlFor="login-password">密码</label>
    <input id="login-password" name="password" type="password" autoComplete="current-password" required />
    <label htmlFor="login-operator">{operatorLabel}</label>
    <input id="login-operator" name="operator_slug" autoComplete="organization" aria-describedby="login-operator-help" />
    <small id="login-operator-help" className="field-help">普通运营商账号必填；平台管理员可留空。</small>
    <button type="submit" className="primary-button">登录</button>
  </form>
}

export function BrowserLogoutForm({ apiBaseUrl }: { apiBaseUrl: string }) {
  return <form action={resolveApiUrl(apiBaseUrl, '/api/v1/auth/logout')} method="post">
    <button type="submit" className="text-button">退出登录</button>
  </form>
}
