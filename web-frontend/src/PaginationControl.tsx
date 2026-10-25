import { ActionButton } from './ActionButton'
import { pageCount } from './pagination'

type PaginationProps = {
  label: string
  page: number
  pageSize: number
  total: number
  loading: boolean
  onPageChange: (page: number) => void
  onPageSizeChange: (pageSize: number) => void
}

export function Pagination({ label, page, pageSize, total, loading, onPageChange, onPageSizeChange }: PaginationProps) {
  const pages = pageCount(total, pageSize)
  const visiblePage = pages === 0 ? 0 : Math.min(Math.max(1, page), pages)
  return <nav className="workspace-pagination" aria-label={label}>
    <ActionButton type="button" className="secondary-button" disabled={loading || visiblePage <= 1} onClick={() => onPageChange(visiblePage - 1)}>上一页</ActionButton>
    <span>第 {visiblePage} / {pages} 页，共 {Math.max(0, total)} 条</span>
    <label className="pagination-size">每页<select aria-label={`${label}每页条数`} value={pageSize} disabled={loading} onChange={event => onPageSizeChange(Number(event.target.value))}><option value={10}>10</option><option value={20}>20</option><option value={50}>50</option></select></label>
    <ActionButton type="button" className="secondary-button" disabled={loading || pages === 0 || visiblePage >= pages} onClick={() => onPageChange(visiblePage + 1)}>下一页</ActionButton>
  </nav>
}
