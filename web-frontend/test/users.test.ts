import assert from 'node:assert/strict'
import { test } from 'node:test'
import { createPasswordResetPayload, createUserPayload, normalizeUsersResponse, userRole, type ManagedUser, type UserForm } from '../src/users'

test('normalizes Go user directory responses and drops incomplete accounts', () => {
  assert.deepEqual(normalizeUsersResponse({ users: [
    { id: 'user-1', username: 'admin', email: 'admin@example.test', role: 'admin', operator_id: 'operator-1', contact_name: 'Admin', phone: '13800000000', created_at: '2026-09-11T08:00:00Z' },
    { id: '', email: 'broken@example.test', role: 'user' },
  ] }), [{
    id: 'user-1', username: 'admin', role: 'admin', operator_id: 'operator-1', contact_name: 'Admin', phone: '13800000000', created_at: '2026-09-11T08:00:00Z',
  }])
})

test('normalizes legacy email-shaped accounts as usernames for compatibility', () => {
  assert.deepEqual(normalizeUsersResponse({ users: [
    { id: 'legacy-user', email: 'legacy-admin@my-photo.xyz', role: 'admin' },
  ] }), [{
    id: 'legacy-user', username: 'legacy-admin', role: 'admin', operator_id: '', contact_name: '', phone: '', created_at: '',
  }])
})

test('maps known and unknown account roles to readable labels', () => {
  const base: ManagedUser = { id: 'user-1', username: 'user', role: 'admin', operator_id: '', contact_name: '', phone: '', created_at: '' }
  assert.equal(userRole(base), '管理员')
  assert.equal(userRole({ ...base, role: 'printer_store' }), '打印机')
  assert.equal(userRole({ ...base, role: 'operations' }), '运维')
  assert.equal(userRole({ ...base, role: 'unknown' }), '未知角色')
})

test('createUserPayload sends a username instead of an email field', () => {
  const form: UserForm = {
    username: '  operator-admin ', password: 'secret123', role: 'admin', contactName: 'Owner', phone: '13800000000', targetOperatorId: 'operator-1',
  }
  assert.deepEqual(createUserPayload(form), {
    username: 'operator-admin', password: 'secret123', role: 'admin', contact_name: 'Owner', phone: '13800000000', target_operator_id: 'operator-1',
  })
})

test('password reset payload contains only the replacement password', () => {
  assert.deepEqual(createPasswordResetPayload('new-secret-123'), { password: 'new-secret-123' })
})
