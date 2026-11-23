import { useEffect, useState } from 'react'
import type { ApiClient } from './api'
import type { DeviceModel } from './DeviceModelsPage'
import { SoftwareUploads } from './SoftwareUploads'

export function ReleasePackagesPage({ client, isPlatformAdmin }: { client: ApiClient; isPlatformAdmin: boolean }) {
  const [models, setModels] = useState<DeviceModel[]>([])
  const [error, setError] = useState('')

  useEffect(() => {
    let active = true
    const path = isPlatformAdmin ? '/api/v1/operator/device-models' : '/api/v1/operator/stations/models'
    client.get<{ items: DeviceModel[] }>(path).then(value => {
      if (active) setModels(value.items)
    }).catch(cause => {
      if (active) setError(cause instanceof Error ? cause.message : '设备型号加载失败')
    })
    return () => { active = false }
  }, [client, isPlatformAdmin])

  return <>
    {error && <p className="inline-error" role="alert">{error}</p>}
    <SoftwareUploads client={client} models={models} showOwner={isPlatformAdmin} />
  </>
}
