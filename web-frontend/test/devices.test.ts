import assert from 'node:assert/strict'
import { test } from 'node:test'
import { filterLegacyDevices, normalizeLegacyDevicesResponse } from '../src/devices'

test('normalizes Go station data into the legacy device vocabulary', () => {
  const devices = normalizeLegacyDevicesResponse({
    stations: [{
      id: 'booth-1', name: 'Lobby booth', type: 'booth', location: 'Mall lobby', status: 'online',
      last_seen: '2026-09-11T01:02:03Z', mqtt: { enabled: true, sync_status: 'synced' },
    }],
  })

  assert.deepEqual(devices, [{
    id: 'booth-1', name: 'Lobby booth', serial: 'booth-1', model: 'booth',
    locationId: '', locationName: 'Mall lobby', status: 'online', credentialStatus: 'active',
    lastSeen: '2026-09-11T01:02:03Z', lifecycleState: 'active',
  }])
})

test('applies the same search and credential filters as the legacy device list', () => {
  const devices = normalizeLegacyDevicesResponse({ devices: [
    { id: 'a', name: 'Lobby', serial: 'PB-001', model: 'Mini', locationId: 'loc-1', locationName: 'Lobby', credentialStatus: 'active' },
    { id: 'b', name: 'Mall', serial: 'PB-002', model: 'Pro', locationId: 'loc-2', locationName: 'Mall', credentialStatus: 'revoked' },
  ] })

  assert.deepEqual(filterLegacyDevices(devices, { q: 'PB-002', locationId: '', credentialStatus: 'revoked' }).map(device => device.id), ['b'])
  assert.deepEqual(filterLegacyDevices(devices, { q: '', locationId: 'loc-1', credentialStatus: '' }).map(device => device.id), ['a'])
})
