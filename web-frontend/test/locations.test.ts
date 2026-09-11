import assert from 'node:assert/strict'
import { test } from 'node:test'
import { summarizeLocations } from '../src/locations'

test('summarizeLocations groups Go stations by their persisted location label', () => {
  assert.deepEqual(summarizeLocations([
    { id: 'a', name: 'Booth A', location: 'Lobby', status: 'online' },
    { id: 'b', name: 'Booth B', location: 'Lobby', status: 'offline' },
    { id: 'c', name: 'Booth C', location: '', status: 'fault' },
  ]), [
    { name: 'Lobby', total: 2, online: 1, offline: 1, attention: 0, deviceIds: ['a', 'b'] },
    { name: '未设置位置', total: 1, online: 0, offline: 0, attention: 1, deviceIds: ['c'] },
  ])
})
