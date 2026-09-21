import { ActionButton } from './ActionButton'
import type { KeyboardEvent, ReactNode } from 'react'

export type WorkspaceTab<T extends string> = {
  id: T
  label: string
  count?: number
}

type WorkspaceTabsProps<T extends string> = {
  id: string
  label: string
  tabs: WorkspaceTab<T>[]
  active: T
  onChange: (tab: T) => void
}

function tabId(workspaceId: string, tab: string): string {
  return `${workspaceId}-tab-${tab}`
}

function panelId(workspaceId: string, tab: string): string {
  return `${workspaceId}-panel-${tab}`
}

export function WorkspaceTabs<T extends string>({ id, label, tabs, active, onChange }: WorkspaceTabsProps<T>) {
  const move = (event: KeyboardEvent<HTMLButtonElement>, index: number) => {
    let nextIndex = index
    if (event.key === 'ArrowRight' || event.key === 'ArrowDown') nextIndex = (index + 1) % tabs.length
    else if (event.key === 'ArrowLeft' || event.key === 'ArrowUp') nextIndex = (index - 1 + tabs.length) % tabs.length
    else if (event.key === 'Home') nextIndex = 0
    else if (event.key === 'End') nextIndex = tabs.length - 1
    else return

    event.preventDefault()
    const next = tabs[nextIndex]
    onChange(next.id)
    event.currentTarget.parentElement?.querySelector<HTMLElement>(`#${tabId(id, next.id)}`)?.focus()
  }

  return <div className="workspace-tabs" role="tablist" aria-label={label} aria-orientation="horizontal">
    {tabs.map((tab, index) => <ActionButton
      id={tabId(id, tab.id)}
      type="button"
      role="tab"
      aria-selected={active === tab.id}
      aria-controls={panelId(id, tab.id)}
      tabIndex={active === tab.id ? 0 : -1}
      className={active === tab.id ? 'active' : ''}
      onClick={() => onChange(tab.id)}
      onKeyDown={event => move(event, index)}
      key={tab.id}
    >
      <span>{tab.label}</span>
      {tab.count !== undefined && <span className="workspace-tab-count" aria-hidden="true">{tab.count}</span>}
    </ActionButton>)}
  </div>
}

type WorkspaceTabPanelProps = {
  id: string
  tab: string
  label: string
  active: boolean
  children: ReactNode
}

export function WorkspaceTabPanel({ id, tab, label, active, children }: WorkspaceTabPanelProps) {
  if (!active) return null
  return <section id={panelId(id, tab)} className="workspace-tab-panel" role="tabpanel" aria-labelledby={tabId(id, tab)} aria-label={label}>
    {children}
  </section>
}
