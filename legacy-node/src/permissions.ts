export const PERMISSIONS = [
  'device.read', 'device.create', 'device.update', 'device.delete', 'device.configure', 'device.credentials', 'device.diagnose', 'device.simulate', 'device.transfer',
  'location.read', 'location.create', 'location.update', 'location.delete',
  'order.read', 'order.manage', 'order.export',
  'analytics.read', 'mqtt.read',
  'photo.view', 'photo.download', 'photo.share', 'photo.delete',
  'refund.request', 'refund.approve',
  'settlement.read', 'settlement.review', 'settlement.export',
  'member.manage', 'audit.read',
  'ticket.read', 'ticket.create', 'ticket.assign', 'ticket.update',
  'supplies.read', 'supplies.manage',
  'service.read', 'service.manage',
  'configuration.publish',
] as const;

export type Permission = (typeof PERMISSIONS)[number];
export type Role = 'owner' | 'manager' | 'operations' | 'finance' | 'clerk' | 'viewer' | 'legacy_viewer' | 'refund_approver';

export interface PermissionGrant {
  role: Role;
  scope: {
    workspaceId: string;
    locationIds: string[] | null;
  };
}

export type Grant = PermissionGrant;

export interface PermissionResource {
  workspaceId: string;
  locationId?: string;
}

const templates = {
  owner: PERMISSIONS,
  manager: [
    'device.read', 'device.create', 'device.update', 'device.delete', 'device.configure', 'device.credentials', 'device.diagnose', 'device.simulate', 'device.transfer',
    'location.read', 'location.create', 'location.update', 'location.delete',
    'order.read', 'order.manage', 'order.export', 'analytics.read', 'mqtt.read',
    'photo.view', 'photo.download', 'photo.share', 'refund.request',
    'settlement.read', 'settlement.export', 'audit.read',
    'ticket.read', 'ticket.create', 'ticket.assign', 'ticket.update',
    'supplies.read', 'supplies.manage', 'service.read', 'service.manage', 'configuration.publish',
  ],
  operations: [
    'device.read', 'device.update', 'device.configure', 'device.credentials', 'device.diagnose', 'device.simulate',
    'location.read', 'mqtt.read',
    'ticket.read', 'ticket.create', 'ticket.assign', 'ticket.update',
    'supplies.read', 'supplies.manage', 'service.read', 'service.manage', 'configuration.publish',
  ],
  finance: [
    'location.read', 'order.read', 'order.export', 'analytics.read',
    'refund.request', 'settlement.read', 'settlement.review', 'settlement.export', 'audit.read',
  ],
  clerk: ['order.read', 'photo.view', 'photo.download', 'photo.share', 'refund.request'],
  viewer: ['device.read', 'location.read'],
  legacy_viewer: ['device.read', 'location.read', 'order.read', 'order.export', 'analytics.read', 'mqtt.read', 'photo.view', 'photo.download'],
  refund_approver: ['refund.approve'],
} as const satisfies Record<Role, readonly Permission[]>;

function grantsPermission(grant: PermissionGrant, permission: Permission, workspaceId: string): boolean {
  const template: readonly Permission[] | undefined = (templates as Partial<Record<string, readonly Permission[]>>)[grant.role];
  return grant.scope.workspaceId === workspaceId && template?.includes(permission) === true;
}

export function can(grants: readonly PermissionGrant[], permission: Permission, resource: PermissionResource): boolean {
  return grants.some(grant => {
    if (!grantsPermission(grant, permission, resource.workspaceId)) return false;
    if (resource.locationId === undefined) return grant.scope.locationIds === null;
    return grant.scope.locationIds === null || grant.scope.locationIds.includes(resource.locationId);
  });
}

export function allowedLocations(grants: readonly PermissionGrant[], permission: Permission, workspaceId: string): string[] | null {
  const locations = new Set<string>();
  for (const grant of grants) {
    if (!grantsPermission(grant, permission, workspaceId)) continue;
    if (grant.scope.locationIds === null) return null;
    for (const locationId of grant.scope.locationIds) locations.add(locationId);
  }
  return [...locations].sort();
}
