import { ActionButton } from './ActionButton'
import { useMemo, useState, type ReactNode } from 'react'
import { isRealtimeException, type RealtimeMessage } from './realtime'
import { useModalDialog } from './useModalDialog'

type StatusDockProps = {
  connected: boolean
  messages: RealtimeMessage[]
  children?: ReactNode
}

type MessageView = 'messages' | 'exceptions'

function date(value: number): string {
  return new Date(value).toLocaleString()
}

export function StatusDock({ connected, messages, children }: StatusDockProps) {
  const [view, setView] = useState<MessageView | null>(null)
  const exceptions = useMemo(() => messages.filter(isRealtimeException), [messages])
  const messageModal = useModalDialog(Boolean(view), () => setView(null))
  const shown = view === 'exceptions' ? exceptions : messages
  const title = view === 'exceptions' ? '实时异常' : '实时消息'

  const open = (next: MessageView, trigger: HTMLButtonElement) => {
    messageModal.rememberTrigger(trigger)
    setView(next)
  }

  return <aside className="status-dock" role="region" aria-label="全局状态栏">
    <span className={`status-dock-connection${connected ? ' online' : ''}`} role="status" aria-label={`实时连接状态：${connected ? '已连接' : '连接中'}`}>
      <span className="status-dot" aria-hidden="true" />
      <span className="status-dock-label">{connected ? '实时已连接' : '实时连接中'}</span>
    </span>
    <div className="status-dock-actions">
      <ActionButton type="button" className="status-dock-button" aria-haspopup="dialog" aria-expanded={view === 'messages'} aria-label={`实时消息，${messages.length} 条`} onClick={event => open('messages', event.currentTarget)}>
        <span className="status-dock-button-icon" aria-hidden="true"><svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round"><path d="M5 5h14v11H9l-4 3V5Z" /></svg></span><span>消息</span><span className="status-dock-count" aria-hidden="true">{messages.length}</span>
      </ActionButton>
      <ActionButton type="button" className={`status-dock-button${exceptions.length > 0 ? ' has-exceptions' : ''}`} aria-haspopup="dialog" aria-expanded={view === 'exceptions'} aria-label={`异常，${exceptions.length} 条`} onClick={event => open('exceptions', event.currentTarget)}>
        <span className="status-dock-button-icon" aria-hidden="true"><svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round"><path d="M12 3 2.8 20h18.4L12 3Z" /><path d="M12 9v5M12 17.5v.01" /></svg></span><span>异常</span><span className="status-dock-count" aria-hidden="true">{exceptions.length}</span>
      </ActionButton>
      {children}
    </div>
    <span className="sr-only" role="status" aria-live="polite">{exceptions.length > 0 ? `发现 ${exceptions.length} 条实时异常` : ''}</span>
    {view && <div className="dialog-backdrop" role="presentation" onMouseDown={event => { if (event.target === event.currentTarget) setView(null) }}>
      <dialog ref={messageModal.dialogRef} className="inline-dialog status-message-dialog" aria-modal="true" aria-labelledby="status-message-title" aria-describedby="status-message-description">
        <div className="dialog-heading"><div><p className="eyebrow">LIVE ACTIVITY</p><h2 id="status-message-title">{title}</h2></div><ActionButton type="button" className="text-button" onClick={() => setView(null)} aria-label={`关闭${title}`}>×</ActionButton></div>
        <p id="status-message-description">{view === 'exceptions' ? '仅显示命令失败、设备故障、离线和错误事件。' : '显示当前会话最近收到的设备事件与命令确认。'}</p>
        {shown.length === 0 ? <p className="empty-state">{view === 'exceptions' ? '当前会话没有发现实时异常。' : '等待设备事件或命令确认。'}</p> : <ul className="message-list">{shown.slice().reverse().map(message => <li className={isRealtimeException(message) ? 'is-exception' : ''} key={message.id}><span className="message-dot" aria-hidden="true" /><div><strong>{message.message}</strong><time dateTime={new Date(message.at).toISOString()}>{date(message.at)}</time></div><small>{message.type}</small></li>)}</ul>}
      </dialog>
    </div>}
  </aside>
}
