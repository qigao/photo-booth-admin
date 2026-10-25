import { ActionButton } from './ActionButton'
type AdminPageHeaderProps = {
  title: string
  context?: string
  titleHidden?: boolean
  menuOpen: boolean
  onToggleMenu: () => void
}

export function AdminPageHeader({ title, context, titleHidden = false, menuOpen, onToggleMenu }: AdminPageHeaderProps) {
  return <header className={`page-intro${titleHidden ? ' route-page-intro' : ''}`} aria-labelledby="admin-page-title">
    <div className={titleHidden ? 'sr-only' : 'page-intro-title'}>
      <h1 id="admin-page-title">{title}</h1>
      {!titleHidden && context && <span className="page-context">{context}</span>}
    </div>
    <div className="page-intro-actions">
      <ActionButton
        type="button"
        className="secondary-button mobile-nav-toggle"
        aria-controls="admin-navigation admin-account-panel"
        aria-expanded={menuOpen}
        onClick={onToggleMenu}
      >{menuOpen ? '关闭导航' : '打开导航'}</ActionButton>
    </div>
  </header>
}
