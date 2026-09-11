import assert from 'node:assert/strict'
import { test } from 'node:test'
import { createStationCommand, normalizeStationsResponse, stationCommands, stationStatus, type Station } from '../src/stations'

test('normalizes the Go station response and drops incomplete records', () => {
  assert.deepEqual(normalizeStationsResponse({
    stations: [
      { id: 'station-1', name: 'Lobby', status: 'online' },
      { id: '', name: 'Invalid' },
      { id: 'station-2', name: '' },
    ],
  }), [{ id: 'station-1', name: 'Lobby', status: 'online' }])
  assert.deepEqual(normalizeStationsResponse({ stations: 'invalid' }), [])
})

test('maps station runtime states to labels without overstating active configuration', () => {
  const base: Station = { id: 'station-1', name: 'Lobby' }
  assert.deepEqual(stationStatus({ ...base, status: 'online' }), { label: '在线', tone: 'online' })
  assert.deepEqual(stationStatus({ ...base, status: 'offline' }), { label: '离线', tone: 'offline' })
  assert.deepEqual(stationStatus({ ...base, status: 'fault' }), { label: '故障', tone: 'fault' })
  assert.deepEqual(stationStatus(base), { label: '未连接', tone: 'unknown' })
})

test('exposes only Go-supported station commands with an explicit payload envelope', () => {
  assert.deepEqual(stationCommands.map(command => command.type), ['status_app', 'restart_app'])
  assert.deepEqual(createStationCommand('restart_app'), { type: 'restart_app', payload: {} })
  assert.equal(createStationCommand('reboot_app'), null)
})
