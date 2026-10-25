import { BrowserLogoutForm } from './BrowserAuthForms'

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
  return <div id="admin-account-panel" className="sidebar-bottom">
    <div className="profile">
      <span className="studio-avatar" aria-hidden="true">{(displayUsername.slice(0, 2) || 'FS').toUpperCase()}</span>
      <div className="profile-copy">
        <div className="profile-username-row"><strong>{displayUsername || '未登录'}</strong><BrowserLogoutForm apiBaseUrl={apiBaseUrl} /></div>
        <small>{roleLabel}</small>
      </div>
    </div>
  </div>
}
