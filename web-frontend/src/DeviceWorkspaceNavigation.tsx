import type { AppRoute } from './routes'
import { pathAllowedForRole } from './legacyRoutes'
import { operatorPath } from './operators'

const sections = [
  { path: '/devices', label: '设备', routes: ['devices', 'device-maintenance', 'device-data', 'device-lifecycle', 'customer-print-settings'] },
  { path: '/device-management/packages', label: '发布包', routes: ['software-packages'] },
  { path: '/device-management/pricing', label: '定价发布', routes: ['configuration'] },
  { path: '/mqtt/activity', label: '消息记录', routes: ['mqtt-activity'] },
  { path: '/device-models', label: '设备型号', routes: ['device-models'] },
]

export function isDeviceWorkspaceRoute(route: AppRoute): boolean {
  return sections.some(section => section.routes.includes(route))
}

export function DeviceWorkspaceNavigation({ role, route, operatorId }: { role: string; route: AppRoute; operatorId: string }) {
  return <nav className="workspace-tabs device-workspace-nav" aria-label="设备管理">
    {sections.filter(section => pathAllowedForRole(section.path, role)).map(section => {
      const active = section.routes.includes(route)
      const href = section.path === '/devices' ? operatorPath(section.path, operatorId) : section.path
      return <a key={section.path} href={href} className={active ? 'active' : undefined}
        aria-current={active ? 'location' : undefined}>{section.label}</a>
    })}
  </nav>
}
