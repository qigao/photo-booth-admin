import assert from 'node:assert/strict'
import { test } from 'node:test'
import { normalizeUsersResponse, userRole, type ManagedUser } from '../src/users'

test('normalizes Go user directory responses and drops incomplete accounts', () => {
  assert.deepEqual(normalizeUsersResponse({ users: [
    { id: 'user-1', email: 'admin@example.test', role: 'admin', operator_id: 'operator-1', contact_name: 'Admin', phone: '13800000000', created_at: '2026-09-11T08:00:00Z' },
    { id: '', email: 'broken@example.test', role: 'user' },
  ] }), [{
    id: 'user-1', email: 'admin@example.test', role: 'admin', operator_id: 'operator-1', contact_name: 'Admin', phone: '13800000000', created_at: '2026-09-11T08:00:00Z',
  }])
})

test('maps known and unknown account roles to readable labels', () => {
  const base: ManagedUser = { id: 'user-1', email: 'user@example.test', role: 'admin', operator_id: '', contact_name: '', phone: '', created_at: '' }
  assert.equal(userRole(base), '管理员')
  assert.equal(userRole({ ...base, role: 'printer_store' }), '打印店')
  assert.equal(userRole({ ...base, role: 'unknown' }), '未知角色')
})
