import type { LegacyCapabilityGroup } from './legacyCapabilities'
import { legacyCapabilities } from './legacyCapabilities'

export type LegacyNavigationItem = {
  key: string
  path: string
  label: string
  group: LegacyCapabilityGroup
  capability: string
}

const item = (key: string, path: string, capability = key): LegacyNavigationItem => {
  const capabilityInfo = legacyCapabilities.find(value => value.key === capability)
  if (!capabilityInfo) throw new Error(`Unknown legacy capability: ${capability}`)
  return { key, path, label: capabilityInfo.label, group: capabilityInfo.group, capability }
}

// Keep this order aligned with legacy-node/views/partials/sidebar.ejs. The
// React app can change its renderer without changing the admin's mental model.
export const legacyNavigation: readonly LegacyNavigationItem[] = [
  { key: 'dashboard', path: '/', label: '概览', group: '平台', capability: 'dealer-home' },
  item('analytics', '/analytics'),
  item('settlements', '/settlements'),
  item('orders', '/bookings'),
  item('configuration', '/configuration'),
  item('service', '/service'),
  item('supplies', '/supplies'),
  item('operations', '/operations'),
  item('devices', '/devices'),
  item('locations', '/locations'),
  item('photo-delivery', '/photo-delivery'),
  item('photos', '/photos'),
  item('members', '/members'),
  item('platform', '/platform'),
  item('audit', '/audit'),
]

export function legacyNavigationGroups(): Array<{ group: LegacyCapabilityGroup; items: LegacyNavigationItem[] }> {
  const groups: Array<{ group: LegacyCapabilityGroup; items: LegacyNavigationItem[] }> = []
  for (const navigationItem of legacyNavigation) {
    const current = groups.find(value => value.group === navigationItem.group)
    if (current) current.items.push(navigationItem)
    else groups.push({ group: navigationItem.group, items: [navigationItem] })
  }
  return groups
}
