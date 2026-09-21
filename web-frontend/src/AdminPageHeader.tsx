import { ActionButton } from './ActionButton'
type AdminPageHeaderProps = {
  title: string
  description: string
  menuOpen: boolean
  onToggleMenu: () => void
  onRefresh: () => void
  refreshing: boolean
}

export function AdminPageHeader({ title, description, menuOpen, onToggleMenu, onRefresh, refreshing }: AdminPageHeaderProps) {
  return <header className="page-intro" aria-labelledby="admin-page-title">
    <div>
      <p className="eyebrow">FRAME ADMIN</p>
      <h1 id="admin-page-title">{title}</h1>
      <p>{description}</p>
    </div>
    <div className="page-intro-actions">
      <ActionButton
        type="button"
        className="secondary-button mobile-nav-toggle"
        aria-controls="admin-navigation admin-account-panel"
        aria-expanded={menuOpen}
        onClick={onToggleMenu}
      >{menuOpen ? '关闭导航' : '打开导航'}</ActionButton>
      <ActionButton type="button" className="secondary-button" onClick={onRefresh} disabled={refreshing}>{refreshing ? '刷新中…' : '刷新数据'}</ActionButton>
    </div>
  </header>
}
