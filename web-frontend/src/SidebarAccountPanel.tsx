import { BrowserLogoutForm } from './BrowserAuthForms'
import type { Operator } from './operators'

type SidebarAccountPanelProps = {
  apiBaseUrl: string
  displayUsername: string
  roleLabel: string
  isPlatformAdmin: boolean
  operators: Operator[]
  selectedOperatorId: string
  operatorLoading: boolean
  onOperatorChange: (operatorId: string) => void
}

export function SidebarAccountPanel({
  apiBaseUrl,
  displayUsername,
  roleLabel,
  isPlatformAdmin,
  operators,
  selectedOperatorId,
  operatorLoading,
  onOperatorChange,
}: SidebarAccountPanelProps) {
  return <div id="admin-account-panel" className="sidebar-bottom">
    {isPlatformAdmin && <label className="sidebar-scope-switcher">
      <span className="sidebar-scope-heading">
        <span className="workspace-icon" aria-hidden="true">F</span>
        <span><small>当前运营商</small><strong>{operators.find(operator => operator.id === selectedOperatorId)?.name ?? '全部运营商'}</strong></span>
      </span>
      <select aria-label="切换当前运营商" value={selectedOperatorId} onChange={event => onOperatorChange(event.target.value)} disabled={operatorLoading}>
        <option value="">全部运营商</option>
        {operators.map(operator => <option value={operator.id} key={operator.id}>{operator.name}</option>)}
      </select>
    </label>}
    <div className="profile">
      <span className="studio-avatar" aria-hidden="true">{(displayUsername.slice(0, 2) || 'FS').toUpperCase()}</span>
      <div className="profile-copy">
        <div className="profile-username-row"><strong>{displayUsername || '未登录'}</strong><BrowserLogoutForm apiBaseUrl={apiBaseUrl} /></div>
        <small>{roleLabel}</small>
      </div>
    </div>
  </div>
}
