export function pageCount(total: number, pageSize: number): number {
  const safeTotal = Number.isFinite(total) ? Math.max(0, Math.trunc(total)) : 0
  const safePageSize = Number.isFinite(pageSize) ? Math.max(1, Math.min(100, Math.trunc(pageSize))) : 20
  return safeTotal === 0 ? 0 : Math.ceil(safeTotal / safePageSize)
}

export function paginationQuery(page: number, pageSize: number): string {
  const safePage = Number.isFinite(page) ? Math.max(1, Math.trunc(page)) : 1
  const safePageSize = Number.isFinite(pageSize) ? Math.max(1, Math.min(100, Math.trunc(pageSize))) : 20
  return new URLSearchParams({ page: String(safePage), page_size: String(safePageSize) }).toString()
}

export type PaginationMeta = { total: number; page: number; pageSize: number; pages: number }

export function paginationMeta(payload: unknown, fallbackTotal = 0): PaginationMeta {
  const record = typeof payload === 'object' && payload !== null ? payload as Record<string, unknown> : {}
  const total = typeof record.total === 'number' && Number.isFinite(record.total) ? Math.max(0, Math.trunc(record.total)) : Math.max(0, fallbackTotal)
  const page = typeof record.page === 'number' && Number.isFinite(record.page) ? Math.max(1, Math.trunc(record.page)) : 1
  const pageSize = typeof record.page_size === 'number' && Number.isFinite(record.page_size) ? Math.max(1, Math.min(100, Math.trunc(record.page_size))) : 20
  const pages = typeof record.pages === 'number' && Number.isFinite(record.pages) ? Math.max(0, Math.trunc(record.pages)) : pageCount(total, pageSize)
  return { total, page, pageSize, pages }
}

export function paginatedPath(path: string, page: number, pageSize: number): string {
  return `${path}${path.includes('?') ? '&' : '?'}${paginationQuery(page, pageSize)}`
}

export async function collectAllPages<T>(loadPage: (page: number, pageSize: number) => Promise<unknown>, normalizeItems: (payload: unknown) => T[]): Promise<T[]> {
  const pageSize = 100
  const first = await loadPage(1, pageSize)
  const items = normalizeItems(first)
  const meta = paginationMeta(first, items.length)
  for (let page = 2; page <= meta.pages; page += 1) items.push(...normalizeItems(await loadPage(page, pageSize)))
  return items
}
