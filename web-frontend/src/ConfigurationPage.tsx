import type { ApiClient } from './api'
import { PricingPlansSection } from './PricingPlansSection'
import { useOperatorScope } from './OperatorScopeContext'

type ConfigurationPageProps = { client: ApiClient; canManage: boolean; isPlatformAdmin: boolean }

export function ConfigurationPage(props: ConfigurationPageProps) {
  const { operatorId } = useOperatorScope()
  return <PricingPlansSection key={operatorId} {...props} />
}
