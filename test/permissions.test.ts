import assert from 'node:assert/strict';
import { test } from 'node:test';
import { allowedLocations, can, type PermissionGrant } from '../src/permissions.js';

const grant = (role: PermissionGrant['role'], workspaceId = 'dealer-a', locationIds: string[] | null = null): PermissionGrant => ({
  role,
  scope: { workspaceId, locationIds },
});

test('a single grant must supply both permission and resource scope', () => {
  const grants = [grant('finance', 'dealer-a', ['shop-1']), grant('operations', 'dealer-a', ['shop-2'])];

  assert.equal(can(grants, 'settlement.read', { workspaceId: 'dealer-a', locationId: 'shop-1' }), true);
  assert.equal(can(grants, 'settlement.read', { workspaceId: 'dealer-a', locationId: 'shop-2' }), false);
  assert.equal(can(grants, 'device.diagnose', { workspaceId: 'dealer-a', locationId: 'shop-2' }), true);
  assert.equal(can(grants, 'device.diagnose', { workspaceId: 'dealer-a', locationId: 'shop-1' }), false);
  assert.equal(can(grants, 'settlement.read', { workspaceId: 'dealer-b', locationId: 'shop-1' }), false);
});

test('workspace resources require a workspace-wide matching grant', () => {
  assert.equal(can([grant('owner', 'dealer-a', ['shop-1'])], 'member.manage', { workspaceId: 'dealer-a' }), false);
  assert.equal(can([grant('owner')], 'member.manage', { workspaceId: 'dealer-a' }), true);
});

test('allowedLocations unions only matching grants and full scope wins', () => {
  const scoped = [grant('finance', 'dealer-a', ['shop-2', 'shop-1']), grant('finance', 'dealer-a', ['shop-2']), grant('operations', 'dealer-a', ['shop-3']), grant('finance', 'dealer-b', null)];
  assert.deepEqual(allowedLocations(scoped, 'settlement.read', 'dealer-a'), ['shop-1', 'shop-2']);
  assert.deepEqual(allowedLocations(scoped, 'device.diagnose', 'dealer-a'), ['shop-3']);
  assert.deepEqual(allowedLocations(scoped, 'member.manage', 'dealer-a'), []);
  assert.equal(allowedLocations([...scoped, grant('finance')], 'settlement.read', 'dealer-a'), null);
});

const permissions = [
    'device.read', 'device.create', 'device.update', 'device.delete', 'device.configure', 'device.credentials', 'device.diagnose', 'device.simulate', 'device.transfer',
    'location.read', 'location.create', 'location.update', 'location.delete', 'order.read', 'order.manage', 'order.export', 'analytics.read', 'mqtt.read',
    'photo.view', 'photo.download', 'photo.share', 'photo.delete', 'refund.request', 'refund.approve', 'settlement.read', 'settlement.review', 'settlement.export',
    'member.manage', 'audit.read', 'ticket.read', 'ticket.create', 'ticket.assign', 'ticket.update', 'supplies.read', 'supplies.manage',
    'service.read', 'service.manage', 'configuration.publish',
  ] as const;

test('the complete fixed role matrix grants exactly its handwritten permissions', () => {
  const expected: Record<PermissionGrant['role'], readonly (typeof permissions)[number][]> = {
    owner: permissions,
    manager: [
      'device.read', 'device.create', 'device.update', 'device.delete', 'device.configure', 'device.credentials', 'device.diagnose', 'device.simulate', 'device.transfer',
      'location.read', 'location.create', 'location.update', 'location.delete', 'order.read', 'order.manage', 'order.export', 'analytics.read', 'mqtt.read',
      'photo.view', 'photo.download', 'photo.share', 'refund.request', 'settlement.read', 'settlement.export', 'audit.read',
      'ticket.read', 'ticket.create', 'ticket.assign', 'ticket.update', 'supplies.read', 'supplies.manage', 'service.read', 'service.manage', 'configuration.publish',
    ],
    operations: [
      'device.read', 'device.update', 'device.configure', 'device.credentials', 'device.diagnose', 'device.simulate', 'location.read', 'mqtt.read',
      'ticket.read', 'ticket.create', 'ticket.assign', 'ticket.update', 'supplies.read', 'supplies.manage', 'service.read', 'service.manage', 'configuration.publish',
    ],
    finance: ['location.read', 'order.read', 'order.export', 'analytics.read', 'refund.request', 'settlement.read', 'settlement.review', 'settlement.export', 'audit.read'],
    clerk: ['order.read', 'photo.view', 'photo.download', 'photo.share', 'refund.request'],
    viewer: ['device.read', 'location.read'],
    legacy_viewer: ['device.read', 'location.read', 'order.read', 'order.export', 'analytics.read', 'mqtt.read', 'photo.view', 'photo.download'],
    refund_approver: ['refund.approve'],
  };
  const resource = { workspaceId: 'dealer-a', locationId: 'shop-1' };
  for (const [role, granted] of Object.entries(expected) as [PermissionGrant['role'], readonly (typeof permissions)[number][]][]) {
    for (const permission of permissions) {
      assert.equal(can([grant(role)], permission, resource), granted.includes(permission), `${role}: ${permission}`);
    }
  }
});

test('legacy viewer explicitly preserves old reads while normal viewer stays minimal', () => {
  const viewer = [grant('legacy_viewer')];
  const resource = { workspaceId: 'dealer-a', locationId: 'shop-1' };
  for (const permission of ['device.read', 'location.read', 'order.read', 'order.export', 'mqtt.read', 'photo.view', 'photo.download', 'analytics.read'] as const) {
    assert.equal(can(viewer, permission, resource), true, permission);
  }
  for (const permission of ['audit.read', 'photo.share', 'photo.delete', 'device.update', 'refund.request'] as const) {
    assert.equal(can(viewer, permission, resource), false, permission);
  }
  assert.equal(can([grant('viewer')], 'order.read', resource), false);
  assert.equal(can([grant('viewer')], 'device.read', resource), true);
});

test('unknown persisted roles deny access instead of throwing', () => {
  const unknown = { role: 'removed_role', scope: { workspaceId: 'dealer-a', locationIds: null } } as unknown as PermissionGrant;
  assert.equal(can([unknown], 'device.read', { workspaceId: 'dealer-a', locationId: 'shop-1' }), false);
  assert.deepEqual(allowedLocations([unknown], 'device.read', 'dealer-a'), []);
});
