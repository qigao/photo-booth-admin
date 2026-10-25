import { useCallback, useEffect, useRef } from 'react'

/**
 * Starts a new request generation and returns a guard for state updates.
 * Starting another request or unmounting the component invalidates older guards.
 */
export function useLatestRequest() {
  const generation = useRef(0)

  useEffect(() => () => { generation.current += 1 }, [])

  return useCallback(() => {
    const current = ++generation.current
    return () => generation.current === current
  }, [])
}
