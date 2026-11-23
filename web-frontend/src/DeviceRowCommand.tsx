import { useEffect, useState } from 'react'
import { ActionButton } from './ActionButton'
import { ApiError, type ApiClient } from './api'
import { operationStatus, StationMaintenance, type Operation } from './StationMaintenance'
import { useModalDialog } from './useModalDialog'

const inProgress = new Set(['pending', 'sent', 'accepted'])
const successful = new Set(['succeeded', 'applied'])
const failed = new Set(['rejected', 'failed'])

export function DeviceRowCommand({ client, deviceId, deviceName }: { client: ApiClient; deviceId: string; deviceName: string }) {
  const [open, setOpen] = useState(false)
  const [busy, setBusy] = useState(false)
  const [submitted, setSubmitted] = useState<{ operation: Operation; label: string } | null>(null)
  const [receipt, setReceipt] = useState<Operation | null>(null)
  const [receiptUnavailable, setReceiptUnavailable] = useState(false)
  const modal = useModalDialog(open, () => { if (!busy) setOpen(false) })

  useEffect(() => {
    if (!submitted || !inProgress.has(submitted.operation.status)) return
    const request = new AbortController()
    const operation = submitted.operation
    const path = `/api/v1/operator/stations/${encodeURIComponent(deviceId)}/commands/${encodeURIComponent(operation.operation_id)}`
    const expiry = operation.expires_at ? Date.parse(operation.expires_at) : Date.now() + 120_000
    let timer = 0

    const read = async () => {
      try {
        const response = await client.get<Operation>(path, AbortSignal.any([request.signal, AbortSignal.timeout(8000)]))
        if (request.signal.aborted) return
        const status = response.receipt_status ?? response.status
        setReceipt(status === 'pending' && Date.now() >= expiry ? { ...response, receipt_status: 'awaiting_verification' } : response)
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

  const status = receipt?.receipt_status ?? receipt?.status ?? ''
  const tone = receiptUnavailable ? 'unknown' : successful.has(status) ? 'online' : failed.has(status) ? 'attention' : inProgress.has(status) ? 'pending' : 'unknown'
  const glyph = { online: '✓', attention: '!', pending: '…', unknown: '?' }[tone]
  const label = receipt && submitted ? `${submitted.label}：${receiptUnavailable ? '暂时无法读取回执' : operationStatus(receipt)}` : ''

  return <>
    <ActionButton ref={modal.triggerRef} type="button" className="text-button" aria-label={`操作 ${deviceName}`} onClick={() => setOpen(true)}>操作</ActionButton>
    <span className="device-operation-status" role="status">
      {receipt && <><span className={`device-state-icon ${tone}`} aria-hidden="true" title={label}>{glyph}</span><span className="sr-only">{label}</span></>}
    </span>
    {open && <div className="dialog-backdrop" role="presentation">
      <dialog ref={modal.dialogRef} className="inline-dialog" aria-labelledby="row-command-title" aria-busy={busy}>
        <div className="dialog-heading">
          <h3 id="row-command-title">{deviceName} · 运维操作</h3>
          <ActionButton type="button" className="text-button" disabled={busy} onClick={() => setOpen(false)} aria-label="关闭运维操作">×</ActionButton>
        </div>
        <StationMaintenance client={client} deviceId={deviceId} deviceName={deviceName} canManage onBusyChange={setBusy}
          onSubmitted={(operation, commandLabel) => {
            setSubmitted({ operation, label: commandLabel })
            setReceipt(operation)
            setReceiptUnavailable(false)
            setOpen(false)
          }} />
      </dialog>
    </div>}
  </>
}
