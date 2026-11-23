import { useEffect, useState } from 'react'
import { ActionButton } from './ActionButton'
import type { ApiClient } from './api'

type Access = { enabled: boolean; can_manage: boolean }

export function DeviceMaintenanceAccess({ client, deviceId }: { client: ApiClient; deviceId: string }) {
  const path = `/api/v1/operator/stations/${encodeURIComponent(deviceId)}/maintenance-access`
  const [access, setAccess] = useState<Access | null>(null)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [reload, setReload] = useState(0)

  useEffect(() => {
    const request = new AbortController()
    setError('')
    client.get<Access>(path, request.signal).then(result => {
      if (!request.signal.aborted) setAccess(result)
    }).catch(cause => {
      if (!request.signal.aborted) setError(cause instanceof Error ? cause.message : '无法读取远程运维状态。')
    })
    return () => request.abort()
  }, [client, path, reload])

  async function update() {
    if (!access?.can_manage || saving) return
    setSaving(true)
    setError('')
    try {
      setAccess(await client.put<Access>(path, { enabled: !access.enabled }))
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : '无法保存远程运维状态。')
    } finally {
      setSaving(false)
    }
  }

  return <div>
    <dt>远程运维</dt>
    <dd className="device-maintenance-access">
      <span role="status">{access ? access.enabled ? '已启用' : '已停用' : error ? '读取失败' : '正在读取…'}</span>
      {access?.can_manage && <ActionButton className="secondary-button" type="button"
        aria-label={access.enabled ? '停用远程运维' : '启用远程运维'} aria-disabled={saving || undefined} onClick={() => void update()}>
        {access.enabled ? '停用' : '启用'}
      </ActionButton>}
      {!access && error && <ActionButton className="text-button" type="button" onClick={() => setReload(value => value + 1)}>重试</ActionButton>}
      {error && <p className="inline-error" role="alert">{error}</p>}
    </dd>
  </div>
}
