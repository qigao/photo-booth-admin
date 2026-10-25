export type ManagedUser = {
  id: string
  username: string
  role: string
  operator_id: string
  contact_name: string
  phone: string
  created_at: string
}

export type UserForm = {
  username: string
  password: string
  role: string
  contactName: string
  phone: string
  targetOperatorId: string
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null
}

export function normalizeUsersResponse(payload: unknown): ManagedUser[] {
  if (!isRecord(payload) || !Array.isArray(payload.users)) return []
  return payload.users.flatMap(value => {
    if (!isRecord(value) || typeof value.id !== 'string' || !value.id.trim() || typeof value.role !== 'string' || !value.role.trim()) return []
    const username = typeof value.username === 'string' && value.username.trim()
      ? value.username.trim()
      : typeof value.email === 'string' ? usernameFromStoredIdentifier(value.email) : ''
    if (!username) return []
    return [{
      id: value.id.trim(),
      username,
      role: value.role.trim(),
      operator_id: typeof value.operator_id === 'string' ? value.operator_id.trim() : (typeof value.tenant_id === 'string' ? value.tenant_id.trim() : ''),
      contact_name: typeof value.contact_name === 'string' ? value.contact_name.trim() : '',
      phone: typeof value.phone === 'string' ? value.phone.trim() : '',
      created_at: typeof value.created_at === 'string' ? value.created_at : '',
    }]
  })
}

export function userRole(user: Pick<ManagedUser, 'role'>): string {
  return ({
    admin: '管理员', accountant: '财务', printer_store: '打印机', operations: '运维', user: '用户',
    network_node: '网络节点', super_admin: '平台管理员',
  } as Record<string, string>)[user.role] ?? '未知角色'
}

export function usernameFromStoredIdentifier(identifier: string): string {
  const value = identifier.trim()
  const at = value.indexOf('@')
  return (at > 0 ? value.slice(0, at) : value).trim()
}

export function createUserPayload(form: UserForm): Record<string, string> {
  const payload: Record<string, string> = {
    username: form.username.trim(), password: form.password, role: form.role.trim(),
    contact_name: form.contactName.trim(), phone: form.phone.trim(),
  }
  if (form.targetOperatorId.trim()) payload.target_operator_id = form.targetOperatorId.trim()
  return payload
}

export function createPasswordResetPayload(password: string): { password: string } {
  return { password }
}
