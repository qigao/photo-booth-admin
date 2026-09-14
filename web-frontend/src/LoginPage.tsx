import { BrowserLoginForm } from './BrowserAuthForms'

type LoginPageProps = {
  apiBaseUrl: string
  operatorLabel: string
  returnTo: string
  error: string
  checking: boolean
}

export function LoginPage({ apiBaseUrl, operatorLabel, returnTo, error, checking }: LoginPageProps) {
  return <>
    <a className="skip-link" href="#login-content">跳到登录表单</a>
    <main id="login-content" className="login-page">
      <section className="login-intro" aria-labelledby="login-title">
        <div className="login-brand"><span className="brand-icon" aria-hidden="true">◉</span>frame<span className="brand-dot">.</span></div>
        <div>
          <p className="eyebrow">FRAME ADMIN</p>
          <h1 id="login-title">登录管理后台</h1>
          <p className="login-lede">安全访问设备、订单与运营工作区。</p>
        </div>
        <p className="login-footnote">Good times, captured.</p>
      </section>
      <section className="login-panel" aria-label="账号登录">
        <div className="login-panel-heading">
          <p className="eyebrow">WELCOME BACK</p>
          <h2>使用后台账号继续</h2>
          <p>请输入用户名和密码。普通运营商账号必须填写运营商标识；平台管理员可留空。</p>
        </div>
        {error && <p className="login-error" role="alert">{error}</p>}
        {checking
          ? <p className="login-checking" role="status">正在检查登录状态…</p>
          : <BrowserLoginForm apiBaseUrl={apiBaseUrl} operatorLabel={operatorLabel} returnTo={returnTo} />}
      </section>
    </main>
  </>
}
