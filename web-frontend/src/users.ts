export type ManagedUser = {
  id: string
  email: string
  role: string
  operator_id: string
  contact_name: string
  phone: string
  created_at: string
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null
}

export function normalizeUsersResponse(payload: unknown): ManagedUser[] {
  if (!isRecord(payload) || !Array.isArray(payload.users)) return []
  return payload.users.flatMap(value => {
    if (!isRecord(value) || typeof value.id !== 'string' || !value.id.trim() || typeof value.email !== 'string' || !value.email.trim() || typeof value.role !== 'string' || !value.role.trim()) return []
    return [{
      id: value.id.trim(),
      email: value.email.trim(),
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
    admin: '管理员', accountant: '财务', printer_store: '打印店', user: '用户',
    network_node: '网络节点', super_admin: '超级管理员',
  } as Record<string, string>)[user.role] ?? '未知角色'
}
