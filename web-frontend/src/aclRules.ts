export type ACLDeviceType = 'station' | 'printer'
export type ACLRule = { effect: 'allow' | 'deny'; access: 'read' | 'write' | 'readwrite'; topic: string }
export type ACLRules = Record<ACLDeviceType, ACLRule[]>

const header = 'user {{.Username}} allow {'
const printerBranch = '{{if eq .DeviceType "printer"}}'
const otherBranch = '{{else}}'
const branchEnd = '{{end}}'

function parseBlock(template: string): ACLRule[] | null {
  const lines = template.split('\n')
  if (lines.shift() !== header || lines.pop() !== '}' || lines.length === 0) return null
  const rules: ACLRule[] = []
  for (const line of lines) {
    const match = line.match(/^ {2}(?:(deny) )?(readwrite|read|write) topic (\S+)$/)
    if (!match) return null
    const [, effect, access, topic] = match
    const literal = topic.replace(/{{\.(Username|ClientID|Domain|Region|Group|DeviceType)}}/g, '')
    if (literal.includes('{{') || literal.includes('}}')) return null
    rules.push({ effect: effect === 'deny' ? 'deny' : 'allow', access: access as ACLRule['access'], topic })
  }
  return rules
}

export function parseACLRules(template: string, inherited: Record<ACLDeviceType, string>): ACLRules | null {
  const shared = template || (inherited.station === inherited.printer ? inherited.station : '')
  if (shared.startsWith(printerBranch) && shared.endsWith(branchEnd)) {
    const branches = shared.slice(printerBranch.length, -branchEnd.length).split(otherBranch)
    if (branches.length !== 2) return null
    const printer = parseBlock(branches[0])
    const station = parseBlock(branches[1])
    return printer && station ? { printer, station } : null
  }
  const station = parseBlock(template || inherited.station)
  const printer = parseBlock(template || inherited.printer)
  return printer && station ? { printer, station } : null
}

export function formatACLRules(rules: ACLRules): string {
  function block(entries: ACLRule[]) {
    return [header, ...entries.map(rule => `  ${rule.effect === 'deny' ? 'deny ' : ''}${rule.access} topic ${rule.topic}`), '}'].join('\n')
  }
  const station = block(rules.station)
  const printer = block(rules.printer)
  return printer === station ? station : printerBranch + printer + otherBranch + station + branchEnd
}
