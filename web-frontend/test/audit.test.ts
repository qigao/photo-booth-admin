import assert from 'node:assert/strict'
import { test } from 'node:test'
import { normalizeAuditResponse } from '../src/audit'
import { createElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { AuditPage } from '../src/AuditPage'

test('audit workspace presents filters and pagination in Chinese', () => {
  const client = { get: async () => ({ logs: [], total: 0 }) }
  const markup = renderToStaticMarkup(createElement(AuditPage, { client: client as never, canRead: true }))
  assert.match(markup, />审计记录</)
  assert.match(markup, />重置</)
  assert.doesNotMatch(markup, /Audit history|Previous events|Next events|Reset|Loading audit history/)
})

test('normalizes Go audit logs into the legacy audit table fields', () => {
  const result = normalizeAuditResponse({
    logs: [{ id: 'audit-1', user_id: 'operator-1', user_email: 'operator@example.test', action: 'station_command', resource: 'booth-1', status: 'success', created_at: '2026-09-11T01:02:03Z' }],
    total: 1, page: 1, page_size: 20,
  })
  assert.deepEqual(result, {
    logs: [{ id: 'audit-1', actorId: 'operator-1', actorLabel: 'operator@example.test', action: 'station_command', target: 'booth-1', outcome: 'success', createdAt: '2026-09-11T01:02:03Z' }],
    total: 1, page: 1, pageSize: 20,
  })
})
