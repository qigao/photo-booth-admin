import { useState, type FormEvent } from 'react'
import { ActionButton } from './ActionButton'
import { ApiError } from './api'
import { BrowserLogoutForm } from './BrowserAuthForms'
import { createBrowserApiClient } from './session'
import { useModalDialog } from './useModalDialog'

type SidebarAccountPanelProps = {
  apiBaseUrl: string
  displayUsername: string
  roleLabel: string
}

export function SidebarAccountPanel({
  apiBaseUrl,
  displayUsername,
  roleLabel,
}: SidebarAccountPanelProps) {
  const [open, setOpen] = useState(false)
  const [currentPassword, setCurrentPassword] = useState('')
  const [newPassword, setNewPassword] = useState('')
  const [confirmation, setConfirmation] = useState('')
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [saved, setSaved] = useState(false)
  const passwordModal = useModalDialog(open, () => { if (!saving) setOpen(false) })

  const showPasswordDialog = (trigger: HTMLButtonElement) => {
    passwordModal.rememberTrigger(trigger)
    setCurrentPassword('')
    setNewPassword('')
    setConfirmation('')
    setError('')
    setSaved(false)
    setOpen(true)
  }

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (newPassword !== confirmation) {
      setError('两次输入的新密码不一致')
      return
    }
    setSaving(true)
    setError('')
    try {
      await createBrowserApiClient(apiBaseUrl).patch('/api/v1/auth/password', {
        old_password: currentPassword,
        new_password: newPassword,
      })
      setSaved(true)
      setCurrentPassword('')
      setNewPassword('')
      setConfirmation('')
    } catch (cause) {
      setError(cause instanceof ApiError && cause.status === 401 ? '当前密码不正确' : '密码修改失败，请稍后重试')
    } finally {
      setSaving(false)
    }
  }

  return <div id="admin-account-panel" className="sidebar-bottom">
    <div className="profile">
      <span className="studio-avatar" aria-hidden="true">{(displayUsername.slice(0, 2) || 'FS').toUpperCase()}</span>
      <div className="profile-copy">
        <div className="profile-username-row"><strong>{displayUsername || '未登录'}</strong><div className="profile-actions"><ActionButton className="text-button" type="button" onClick={event => showPasswordDialog(event.currentTarget)}>修改密码</ActionButton><BrowserLogoutForm apiBaseUrl={apiBaseUrl} /></div></div>
        <small>{roleLabel}</small>
      </div>
    </div>
    {open && <div className="dialog-backdrop" role="presentation"><dialog ref={passwordModal.dialogRef} className="inline-dialog" aria-modal="true" aria-labelledby="self-password-title" aria-busy={saving}><div className="dialog-heading"><h3 id="self-password-title">修改密码</h3><ActionButton className="text-button" type="button" onClick={() => setOpen(false)} disabled={saving} aria-label="关闭密码修改">×</ActionButton></div>{saved ? <><p role="status">密码已修改。</p><div className="dialog-actions"><ActionButton className="primary-button" type="button" onClick={() => setOpen(false)}>完成</ActionButton></div></> : <form className="settings-form compact-form" onSubmit={event => void submit(event)}><label>当前密码<input required type="password" autoComplete="current-password" value={currentPassword} aria-invalid={Boolean(error)} aria-describedby={error ? 'self-password-error' : undefined} onChange={event => setCurrentPassword(event.target.value)} /></label><label>新密码<input required minLength={8} type="password" autoComplete="new-password" value={newPassword} aria-invalid={Boolean(error)} aria-describedby={error ? 'self-password-error' : undefined} onChange={event => setNewPassword(event.target.value)} /></label><label>确认新密码<input required minLength={8} type="password" autoComplete="new-password" value={confirmation} aria-invalid={Boolean(error)} aria-describedby={error ? 'self-password-error' : undefined} onChange={event => setConfirmation(event.target.value)} /></label>{error && <p id="self-password-error" className="inline-error" role="alert">{error}</p>}<div className="dialog-actions"><ActionButton className="secondary-button" type="button" onClick={() => setOpen(false)} disabled={saving}>取消</ActionButton><ActionButton className="primary-button" type="submit" disabled={saving}>{saving ? '保存中…' : '修改密码'}</ActionButton></div></form>}</dialog></div>}
  </div>
}
