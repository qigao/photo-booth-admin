import assert from 'node:assert/strict'
import test from 'node:test'
import { ApiError } from '../src/api'
import { sessionBootstrapError } from '../src/session'

test('treats an unauthorized session bootstrap as a login state', () => {
  assert.equal(sessionBootstrapError(new ApiError('Authentication required', 401)), '请先登录后访问管理后台')
  assert.equal(sessionBootstrapError({ name: 'ApiError', message: 'Authentication required', status: '401' }), '请先登录后访问管理后台')
})

test('keeps backend failures distinct from unauthorized sessions across module boundaries', () => {
  assert.equal(sessionBootstrapError({ name: 'ApiError', message: 'Authentication required', status: 401 }), '请先登录后访问管理后台')
  assert.equal(sessionBootstrapError({ name: 'ApiError', message: 'Unavailable', status: 503 }), '后端暂不可用，请稍后重试')
  assert.equal(sessionBootstrapError(new Error('network failure')), '后端暂不可用，请稍后重试')
})
