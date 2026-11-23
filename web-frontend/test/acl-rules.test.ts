import assert from 'node:assert/strict'
import test from 'node:test'
import { formatACLRules, parseACLRules } from '../src/aclRules'

const printer = 'user {{.Username}} allow {\n  write topic {{.Domain}}/service/{{.ClientID}}/trident/event\n}'
const station = printer.replace('\n}', '\n  write topic {{.Domain}}/service/{{.ClientID}}/camera/event\n}')
const inherited = { station, printer }

test('edits a rule in one device type and preserves the other type', () => {
  const rules = parseACLRules('', inherited)
  assert.ok(rules)
  assert.equal(rules.station.length, 2)
  assert.equal(rules.printer.length, 1)
  rules.printer[0].effect = 'deny'
  const formatted = formatACLRules(rules)
  assert.ok(formatted.startsWith('{{if eq .DeviceType "printer"}}'))
  assert.deepEqual(parseACLRules(formatted, inherited), rules)
  assert.deepEqual(parseACLRules('', { printer: formatted, station: formatted }), rules)
  assert.equal(rules.station[0].effect, 'allow')
})

test('passes advanced ACL syntax through without exposing a lossy editor', () => {
  assert.equal(parseACLRules('{{if .Group}}' + station + '{{end}}', inherited), null)
  assert.equal(parseACLRules('user {{.Username}} allow {\n  write topic {{.Domain}}/{{printf "complex"}}\n}', inherited), null)
  const shared = parseACLRules(printer, inherited)
  assert.ok(shared)
  assert.equal(formatACLRules(shared), printer)
})
