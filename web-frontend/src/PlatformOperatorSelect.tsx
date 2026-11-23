import { useEffect, useState } from 'react'
import type { ApiClient } from './api'
import { normalizeOperatorsResponse, type Operator } from './operators'
import { collectAllPages, paginatedPath } from './pagination'

export function usePlatformOperators(client: ApiClient, enabled: boolean) {
  const [operators, setOperators] = useState<Operator[]>([])
  const [loading, setLoading] = useState(enabled)
  const [error, setError] = useState(false)

  useEffect(() => {
    if (!enabled) return
    const request = new AbortController()
    setLoading(true)
    setError(false)
    collectAllPages(
      (page, size) => client.get<unknown>(paginatedPath('/api/v1/operator/distributors', page, size), request.signal),
      normalizeOperatorsResponse,
    ).then(result => {
      if (!request.signal.aborted) setOperators(result)
    }).catch(() => {
      if (!request.signal.aborted) setError(true)
    }).finally(() => {
      if (!request.signal.aborted) setLoading(false)
    })
    return () => request.abort()
  }, [client, enabled])

  return { operators, loading, error }
}

export function PlatformOperatorSelect({ value, onChange, directory }: {
  value: string
  onChange: (operatorId: string) => void
  directory: ReturnType<typeof usePlatformOperators>
}) {
  const { operators, loading, error } = directory
  return <div className="platform-operator-filter">
    <label>运营商
      <select className="filter-select" value={value} onChange={event => onChange(event.target.value)}>
        <option value="">全部运营商</option>
        {value && !operators.some(operator => operator.id === value) && <option value={value}>{value}</option>}
        {operators.map(operator => <option key={operator.id} value={operator.id}>{operator.name}</option>)}
      </select>
    </label>
    {loading && <span role="status">正在加载运营商</span>}
    {error && <span role="alert">运营商列表暂不可用</span>}
  </div>
}
