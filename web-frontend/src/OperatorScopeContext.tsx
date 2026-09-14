import { createContext, useContext, type ReactNode } from 'react'

type OperatorScope = {
  operatorId: string
}

const OperatorScopeContext = createContext<OperatorScope>({ operatorId: '' })

export function OperatorScopeProvider({ operatorId, children }: OperatorScope & { children: ReactNode }) {
  return <OperatorScopeContext.Provider value={{ operatorId }}>{children}</OperatorScopeContext.Provider>
}

export function useOperatorScope(): OperatorScope {
  return useContext(OperatorScopeContext)
}
