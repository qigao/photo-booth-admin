import assert from 'node:assert/strict'
import test from 'node:test'
import { operatorTerminology } from '../src/terminology'

test('uses operator vocabulary for organization-facing labels', () => {
  assert.equal(operatorTerminology.eyebrow, 'OPERATOR')
  assert.equal(operatorTerminology.settingsTitle, '运营商设置')
  assert.equal(operatorTerminology.identifierLabel, '运营商标识（可选）')
  assert.equal(operatorTerminology.currentLabel, '当前运营商')
})
