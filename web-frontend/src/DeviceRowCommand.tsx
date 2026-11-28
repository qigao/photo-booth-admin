import { useEffect, useRef, useState } from 'react'
import { ActionButton } from './ActionButton'
import { ApiError, type ApiClient } from './api'
import { commandGroups, commandLabels, OperationDetails, operationStatus, StationCommandForm, type CommandGroupId, type CommandOptions, type Operation } from './StationMaintenance'
import { useModalDialog } from './useModalDialog'

const inProgress = new Set(['pending', 'sent', 'accepted'])
const successful = new Set(['succeeded', 'applied'])
const failed = new Set(['rejected', 'failed'])

export function DeviceRowCommand({ client, deviceId, deviceName, canManage, latest, options, releaseId, planId }: {
  client: ApiClient; deviceId: string; deviceName: string; canManage: boolean; latest?: Operation; options?: CommandOptions; releaseId: string; planId: string
}) {
  const [groupId, setGroupId] = useState<CommandGroupId | null>(null)
  const [busy, setBusy] = useState(false)
  const [submitted, setSubmitted] = useState<Operation | null>(null)
  const [receipt, setReceipt] = useState<Operation | null>(null)
  const [receiptUnavailable, setReceiptUnavailable] = useState(false)
  const [showReceipt, setShowReceipt] = useState(false)
  const receiptHeading = useRef<HTMLHeadingElement>(null)
  const modal = useModalDialog(groupId !== null, () => { if (!busy) setGroupId(null) })
  useEffect(() => {
    if (showReceipt) receiptHeading.current?.focus()
  }, [showReceipt])

  useEffect(() => {
    if (!submitted || !inProgress.has(submitted.status)) return
    const request = new AbortController()
    const operation = submitted
    const path = `/api/v1/operator/stations/${encodeURIComponent(deviceId)}/commands/${encodeURIComponent(operation.operation_id)}`
    let expiry = operation.expires_at ? Date.parse(operation.expires_at) : Date.now() + 120_000
    let timer = 0

    const read = async () => {
      try {
        const response = await client.get<Operation>(path, AbortSignal.any([request.signal, AbortSignal.timeout(8000)]))
        if (request.signal.aborted) return
        const status = response.receipt_status ?? response.status
        if (response.expires_at) expiry = Date.parse(response.expires_at)
        setReceipt({ ...operation, ...response, ...(inProgress.has(status) && Date.now() >= expiry ? { receipt_status: 'awaiting_verification' } : {}) })
        setReceiptUnavailable(false)
        if (!inProgress.has(status)) return
      } catch (error) {
        if (request.signal.aborted) return
        setReceiptUnavailable(true)
        if (error instanceof ApiError && [401, 403, 404].includes(error.status)) return
      }
      if (Date.now() < expiry) timer = window.setTimeout(read, 3000)
      else setReceipt({ ...operation, receipt_status: 'awaiting_verification' })
    }
    timer = window.setTimeout(read, 1000)
    return () => { request.abort(); window.clearTimeout(timer) }
  }, [client, deviceId, submitted])

  const displayed = !receipt || (latest && (latest.operation_id === receipt.operation_id
    ? !inProgress.has(latest.status)
    : Date.parse(latest.created_at) > Date.parse(receipt.created_at))) ? latest : receipt
  const unavailable = displayed === receipt && receiptUnavailable
  const status = displayed?.receipt_status ?? displayed?.status ?? ''
  const tone = unavailable ? 'unknown' : successful.has(status) ? 'online' : failed.has(status) ? 'attention' : inProgress.has(status) ? 'pending' : 'unknown'
  const glyph = status === 'accepted' && !unavailable ? '↪' : { online: '✓', attention: '!', pending: '…', unknown: '?' }[tone]
  const label = displayed ? `${commandLabels[displayed.command_type] ?? displayed.command_type}：${unavailable ? '暂时无法读取回执' : operationStatus(displayed)}` : ''
  const buttons: readonly { id: CommandGroupId; label: string }[] = releaseId ? [{ id: 'updates', label: '更新' }]
    : planId ? [{ id: 'pricing', label: '下发' }] : commandGroups

  return <>
    {canManage && buttons.map(button => {
      const title = button.id === 'updates' ? '更新' : button.label
      return <ActionButton key={button.id} type="button" className="text-button" aria-label={`${title} ${deviceName}`}
        onClick={event => { modal.rememberTrigger(event.currentTarget); setShowReceipt(false); setGroupId(button.id) }}>{title}</ActionButton>
    })}
    <span className="device-operation-status" role="status">
      {displayed && <><span className={`device-state-icon ${tone}`} aria-hidden="true" title={label}>{glyph}</span><span className="sr-only">{label}</span></>}
    </span>
    {groupId && <div className="dialog-backdrop" role="presentation">
      <dialog ref={modal.dialogRef} className="inline-dialog" aria-labelledby="row-command-title" aria-busy={busy}>
        <div className="dialog-heading">
          <h3 id="row-command-title">{deviceName} · {buttons.find(button => button.id === groupId)?.label}</h3>
          <ActionButton type="button" className="text-button" disabled={busy} onClick={() => setGroupId(null)} aria-label="关闭运维操作">×</ActionButton>
        </div>
        {showReceipt && receipt ? <>
          <h4 ref={receiptHeading} tabIndex={-1}>{commandLabels[receipt.command_type] ?? receipt.command_type}</h4>
          <p role="status">{receiptUnavailable ? '暂时无法读取回执' : operationStatus(receipt)}</p>
          <OperationDetails operation={receipt} />
          <div className="dialog-actions">
            <ActionButton type="button" className="secondary-button" onClick={() => setShowReceipt(false)}>继续操作</ActionButton>
            <ActionButton type="button" className="primary-button" onClick={() => setGroupId(null)}>关闭</ActionButton>
          </div>
        </> : <StationCommandForm client={client} deviceId={deviceId} deviceName={deviceName} groupId={groupId} options={options} releaseId={releaseId} planId={planId}
          onBusyChange={setBusy} onSubmitted={response => {
            const operation = { ...response, created_at: response.created_at || new Date().toISOString() }
            setSubmitted(operation)
            setReceipt(operation)
            setReceiptUnavailable(false)
            setShowReceipt(true)
          }} />}
      </dialog>
    </div>}
  </>
}
