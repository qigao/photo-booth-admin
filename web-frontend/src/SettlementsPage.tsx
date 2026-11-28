import { ActionButton } from './ActionButton'
import { useEffect, useMemo, useState, type MouseEvent, type RefObject } from 'react'
import { ApiError, type ApiClient } from './api'
import { createSettlementQuery, normalizeSettlement, settlementScopeFromSearch, type SettlementBill, type SettlementCase, type SettlementsResponse, type SettlementScope } from './settlements'
import { useOperatorScope } from './OperatorScopeContext'
import { useModalDialog } from './useModalDialog'
import { Pagination } from './PaginationControl'
import { paginationMeta } from './pagination'
import { WorkspaceTabPanel, WorkspaceTabs } from './WorkspaceTabs'

type SettlementsPageProps = { client: ApiClient; canRead: boolean; isPlatformAdmin: boolean }
type SettlementTask = 'bill' | 'rule' | 'case'
type SettlementView = 'bills' | 'cases'

const statusLabels: Record<string, string> = { draft: '草稿', reviewed: '已复核', payable: '待收款复核', paid: '已收款', simulated_paid: '模拟已收款', settled_zero: '零结算' }
const statusTone: Record<string, string> = { draft: 'unknown', reviewed: 'online', payable: 'attention', paid: 'online', simulated_paid: 'online', settled_zero: 'online' }
const sourceLabels: Record<string, string> = { channel: '支付渠道', simulation: '模拟支付' }
const emptyResponse: SettlementsResponse = { bills: [], total: 0, page: 1, page_size: 20, cases: [], cases_total: 0, cases_page: 1, cases_page_size: 20 }

function amountMinor(value: number, currency = 'CNY') {
  try { return new Intl.NumberFormat('zh-CN', { style: 'currency', currency }).format(value / 100) }
  catch { return `${currency} ${(value / 100).toFixed(2)}` }
}

function localDate(value: string) { return value ? new Date(value).toLocaleDateString('zh-CN') : '—' }
function actionError(cause: unknown) { return cause instanceof ApiError ? cause.message : '结算操作失败，请稍后重试' }

export function SettlementsPage({ client, canRead, isPlatformAdmin }: SettlementsPageProps) {
  const [scope] = useState<SettlementScope>(() => settlementScopeFromSearch(typeof window === 'undefined' ? '' : window.location.search))
  const { operatorId } = useOperatorScope()
  const [data, setData] = useState<SettlementsResponse>(emptyResponse)
  const [view, setView] = useState<SettlementView>('bills')
  const [selected, setSelected] = useState<SettlementBill | null>(null)
  const [task, setTask] = useState<SettlementTask | null>(null)
  const [status, setStatus] = useState('')
  const source = 'channel'
  const [currency, setCurrency] = useState(scope.currency ?? 'CNY')
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(20)
  const [casePage, setCasePage] = useState(1)
  const [casePageSize, setCasePageSize] = useState(20)
  const [entryPage, setEntryPage] = useState(1)
  const [entryPageSize, setEntryPageSize] = useState(20)
  const [entryTotal, setEntryTotal] = useState(0)
  const [locationId, setLocationId] = useState(scope.locationId ?? '')
  const [from, setFrom] = useState(() => new Date(Date.now() - 29 * 86400000).toISOString().slice(0, 10))
  const [to, setTo] = useState(() => new Date().toISOString().slice(0, 10))
  const [requestKey, setRequestKey] = useState(() => `bill-${crypto.randomUUID()}`)
  const [feeBps, setFeeBps] = useState('0')
  const [fixedFeeMinor, setFixedFeeMinor] = useState('0')
  const [platformBps, setPlatformBps] = useState('0')
  const [caseType, setCaseType] = useState('amount_difference')
  const [caseDescription, setCaseDescription] = useState('')
  const [busy, setBusy] = useState(false)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const taskModal = useModalDialog(Boolean(task), () => { if (!busy) setTask(null) })
  const detailModal = useModalDialog(Boolean(selected), () => { if (!busy) setSelected(null) })

  useEffect(() => {
    if (!canRead) { setLoading(false); return }
    let cancelled = false
    setLoading(true)
    setError('')
    const baseQuery = createSettlementQuery({ page, pageSize, operatorId: isPlatformAdmin ? operatorId : undefined, status, source, currency, locationId, startAt: scope.startAt, endAt: scope.endAt })
    const params = new URLSearchParams(baseQuery); params.set('cases_page', String(casePage)); params.set('cases_page_size', String(casePageSize)); const query = params.toString()
    client.get<unknown>(`/api/v1/operator/settlements?${query}`).then(response => {
      if (!cancelled) { setData(normalizeSettlement(response)); setSelected(null) }
    }).catch(cause => { if (!cancelled) setError(actionError(cause)) }).finally(() => { if (!cancelled) setLoading(false) })
    return () => { cancelled = true }
  }, [canRead, client, isPlatformAdmin, operatorId, page, pageSize, casePage, casePageSize, source, status, currency, locationId, scope.startAt, scope.endAt])

  const scopeQuery = isPlatformAdmin && operatorId ? `?tenant_id=${encodeURIComponent(operatorId)}` : ''
  const reload = async () => {
    const baseQuery = createSettlementQuery({ page, pageSize, operatorId: isPlatformAdmin ? operatorId : undefined, status, source, currency, locationId, startAt: scope.startAt, endAt: scope.endAt })
    const params = new URLSearchParams(baseQuery); params.set('cases_page', String(casePage)); params.set('cases_page_size', String(casePageSize)); const query = params.toString()
    const response = await client.get<unknown>(`/api/v1/operator/settlements?${query}`)
    setData(normalizeSettlement(response))
    setSelected(null)
  }
  const mutate = async (path: string, body: unknown = {}): Promise<boolean> => {
    setBusy(true)
    setError('')
    try {
      await client.post(path + (isPlatformAdmin && operatorId ? `?tenant_id=${encodeURIComponent(operatorId)}` : ''), body)
      await reload()
      return true
    } catch (cause) {
      setError(actionError(cause))
      return false
    } finally { setBusy(false) }
  }
  const createBill = async () => {
    if (await mutate('/api/v1/operator/settlements/bills', { location_id: locationId.trim(), currency, source, from, to, request_key: requestKey.trim() })) {
      setRequestKey(`bill-${crypto.randomUUID()}`)
      setTask(null)
    }
  }
  const syncEvidence = () => mutate('/api/v1/operator/settlements/sync', { location_id: locationId.trim() })
  const createRule = async () => {
    if (await mutate('/api/v1/operator/settlements/rules', { location_id: locationId.trim(), currency, effective_at: from, fee_bps: Number(feeBps), fixed_fee_minor: Number(fixedFeeMinor), platform_bps: Number(platformBps) })) setTask(null)
  }
  const createCase = async () => {
    if (await mutate('/api/v1/operator/settlements/cases', { location_id: locationId.trim(), currency, source, type: caseType, description: caseDescription.trim() })) {
      setCaseDescription('')
      setTask(null)
    }
  }
  const download = async (bill: SettlementBill) => {
    setBusy(true)
    try {
      const blob = await client.getBlob(`/api/v1/operator/settlements/bills/${bill.id}/export.csv${scopeQuery}`)
      const url = URL.createObjectURL(blob)
      const anchor = document.createElement('a')
      anchor.href = url
      anchor.download = `settlement-${bill.id}.csv`
      anchor.click()
      URL.revokeObjectURL(url)
    } catch (cause) { setError(actionError(cause)) }
    finally { setBusy(false) }
  }
  const openTask = (next: SettlementTask, event: MouseEvent<HTMLButtonElement>) => {
    taskModal.rememberTrigger(event.currentTarget)
    setTask(next)
  }
  const loadBillDetail = async (bill: SettlementBill, requestedPage = entryPage, requestedSize = entryPageSize) => {
    setBusy(true)
    try { const params = new URLSearchParams(); if (isPlatformAdmin && operatorId) params.set('tenant_id', operatorId); params.set('entries_page', String(requestedPage)); params.set('entries_page_size', String(requestedSize)); const response = await client.get<unknown>(`/api/v1/operator/settlements/bills/${encodeURIComponent(bill.id)}?${params}`); const next = normalizeSettlement({ bills: [response], total: 1, page: 1, page_size: 1, cases: [] }).bills[0]; if (next) { setSelected(next); const root = typeof response === 'object' && response !== null ? response as Record<string, unknown> : {}; setEntryTotal(paginationMeta(root.entries_pagination, next.entries.length).total) } } catch (cause) { setError(actionError(cause)) } finally { setBusy(false) }
  }
  const openBill = (bill: SettlementBill, event: MouseEvent<HTMLButtonElement>) => {
    detailModal.rememberTrigger(event.currentTarget)
    setEntryPage(1)
    void loadBillDetail(bill, 1, entryPageSize)
  }
  const summary = useMemo(() => data.bills.reduce((result, bill) => {
    result.due += bill.totals.due_minor
    result.gross += bill.totals.gross_minor
    return result
  }, { due: 0, gross: 0 }), [data.bills])

  if (!canRead) return <section className="page-panel"><div className="section-heading"><div><h2>结算</h2></div></div><p className="empty-state">当前角色没有结算查看权限。</p></section>

  return <>
    <section className="page-panel" aria-busy={loading || busy}>
      <header className="page-heading"><div><h2>结算</h2><p className="page-description">查看账单、差异调查和收款复核；创建与规则调整在独立任务窗口中完成。</p></div><div className="page-intro-actions"><ActionButton type="button" className="secondary-button" onClick={event => openTask('rule', event)} disabled={isPlatformAdmin && !operatorId}>结算规则</ActionButton><ActionButton type="button" className="secondary-button" onClick={event => openTask('case', event)} disabled={isPlatformAdmin && !operatorId}>新建差异案件</ActionButton><ActionButton type="button" className="primary-button" onClick={event => openTask('bill', event)} disabled={isPlatformAdmin && !operatorId}>创建账单</ActionButton></div></header>
      {error && <p className="inline-error" role="alert">{error}</p>}
        <div className="device-filters settlement-filters"><label>位置 ID<input className="filter-select" value={locationId} onChange={event => { setLocationId(event.target.value); setPage(1); setCasePage(1) }} placeholder="全部位置" /></label><label>状态<select className="filter-select" value={status} onChange={event => { setStatus(event.target.value); setPage(1); setCasePage(1) }}><option value="">全部状态</option>{Object.entries(statusLabels).filter(([value]) => value !== 'simulated_paid').map(([value, label]) => <option value={value} key={value}>{label}</option>)}</select></label><label>币种<select className="filter-select" value={currency} onChange={event => { setCurrency(event.target.value); setPage(1); setCasePage(1) }}><option value="CNY">CNY</option><option value="USD">USD</option><option value="EUR">EUR</option></select></label></div>
        <WorkspaceTabs id="settlements" label="结算工作区" active={view} onChange={setView} tabs={[{ id: 'bills', label: '结算账单', count: data.total }, { id: 'cases', label: '差异案件', count: data.cases_total }]} />
        <WorkspaceTabPanel id="settlements" tab="bills" label="结算账单" active={view === 'bills'}>
        <div className="analytics-grid" aria-label="结算概览"><article className="analytics-card"><h3>本页账单总额</h3><strong className="metric-value">{amountMinor(summary.gross, currency)}</strong><p>支付证据总额</p></article><article className="analytics-card"><h3>待收款余额</h3><strong className="metric-value">{amountMinor(summary.due, currency)}</strong><p>按账单状态计算</p></article><article className="analytics-card"><h3>差异案件</h3><strong className="metric-value">{data.cases.filter(item => item.status !== 'resolved').length}</strong><p>需处理的 reconciliation case</p></article></div>
        {loading ? <div className="operator-table-skeleton skeleton" aria-label="正在加载结算账单" /> : <div className="table-scroll"><table className="legacy-table settlement-table"><caption className="sr-only">结算账单</caption><thead><tr><th scope="col">账单</th><th scope="col">周期</th><th scope="col">来源</th><th scope="col">金额</th><th scope="col">状态</th><th scope="col">操作</th></tr></thead><tbody>{data.bills.length === 0 ? <tr><td colSpan={6}><p className="empty-state">当前筛选没有账单。可从页面顶部创建账单。</p></td></tr> : data.bills.map(bill => <tr key={bill.id}><th scope="row"><strong>{bill.id.slice(0, 12)}</strong><small>{bill.location_id} · {bill.request_key}</small></th><td>{localDate(bill.from)} — {localDate(bill.to)}</td><td>{sourceLabels[bill.source] ?? bill.source}<small>{bill.currency}</small></td><td><strong>{amountMinor(bill.totals.due_minor, bill.currency)}</strong><small>净额 {amountMinor(bill.totals.net_minor, bill.currency)}</small></td><td><span className={`status-badge ${statusTone[bill.status] ?? 'unknown'}`}>{statusLabels[bill.status] ?? bill.status}</span></td><td><div className="button-row"><ActionButton type="button" className="secondary-button" onClick={event => openBill(bill, event)}>查看</ActionButton>{bill.status === 'draft' && <><ActionButton type="button" className="secondary-button" disabled={busy} onClick={() => void mutate(`/api/v1/operator/settlements/bills/${bill.id}/refresh`)}>刷新</ActionButton><ActionButton type="button" className="secondary-button" disabled={busy} onClick={() => void mutate(`/api/v1/operator/settlements/bills/${bill.id}/review`)}>复核</ActionButton></>}{bill.status === 'reviewed' && <ActionButton type="button" className="primary-button" disabled={busy} onClick={() => void mutate(`/api/v1/operator/settlements/bills/${bill.id}/payable`)}>冻结并待收款</ActionButton>}{bill.status === 'payable' && !bill.payment && <ActionButton type="button" className="primary-button" onClick={event => openBill(bill, event)}>记录收款</ActionButton>}{bill.payment && !bill.payment.verified_by && !bill.payment.rejected_by && <ActionButton type="button" className="primary-button" onClick={event => openBill(bill, event)}>复核收款</ActionButton>}<ActionButton type="button" className="secondary-button" disabled={busy} onClick={() => void download(bill)}>导出</ActionButton></div></td></tr>)}</tbody></table></div>}
        <Pagination label="结算账单分页" page={page} pageSize={pageSize} total={data.total} loading={loading} onPageChange={setPage} onPageSizeChange={value => { setPage(1); setPageSize(value) }} />
        </WorkspaceTabPanel>
        <WorkspaceTabPanel id="settlements" tab="cases" label="差异案件" active={view === 'cases'}>
        <section className="settlement-cases"><div className="section-heading"><div><h3>差异调查案件</h3><p className="page-description">案件创建使用页面顶部入口，列表只保留调查状态与后续动作。</p></div><span>{data.cases_total} 件</span></div>{data.cases.length === 0 ? <p className="empty-state">暂无差异案件。</p> : data.cases.map(item => <CaseRow key={item.id} item={item} busy={busy} mutate={mutate} />)}<Pagination label="差异案件分页" page={casePage} pageSize={casePageSize} total={data.cases_total} loading={loading} onPageChange={setCasePage} onPageSizeChange={value => { setCasePage(1); setCasePageSize(value) }} /></section>
        </WorkspaceTabPanel>
    </section>

    {task === 'bill' && <div className="dialog-backdrop" role="presentation"><dialog ref={taskModal.dialogRef} className="inline-dialog" aria-modal="true" aria-labelledby="settlement-create-title" aria-busy={busy}><div className="dialog-heading"><h2 id="settlement-create-title">创建结算账单</h2><ActionButton type="button" className="text-button" onClick={() => setTask(null)} disabled={busy} aria-label="关闭创建账单窗口">×</ActionButton></div><p>先同步指定位置的已确认支付证据，再创建不可变流程中的草稿账单。</p>{error && <p className="inline-error" role="alert">{error}</p>}<form className="operation-form" onSubmit={event => { event.preventDefault(); void createBill() }}><label>位置 ID<input value={locationId} onChange={event => setLocationId(event.target.value)} placeholder="例如 station-01" required autoFocus /></label><label>账期开始<input type="date" value={from} onChange={event => setFrom(event.target.value)} required /></label><label>账期结束<input type="date" value={to} onChange={event => setTo(event.target.value)} required /></label><label>请求幂等键<input value={requestKey} onChange={event => setRequestKey(event.target.value)} required /></label><div className="dialog-actions"><ActionButton type="button" className="secondary-button" onClick={() => void syncEvidence()} disabled={busy}>{busy ? '处理中…' : '同步证据'}</ActionButton><ActionButton type="button" className="secondary-button" onClick={() => setTask(null)} disabled={busy}>取消</ActionButton><ActionButton type="submit" className="primary-button" disabled={busy}>{busy ? '创建中…' : '创建草稿账单'}</ActionButton></div></form></dialog></div>}
    {task === 'rule' && <div className="dialog-backdrop" role="presentation"><dialog ref={taskModal.dialogRef} className="inline-dialog" aria-modal="true" aria-labelledby="settlement-rule-title" aria-busy={busy}><div className="dialog-heading"><h2 id="settlement-rule-title">结算规则</h2><ActionButton type="button" className="text-button" onClick={() => setTask(null)} disabled={busy} aria-label="关闭结算规则窗口">×</ActionButton></div><p>新版本只影响之后创建的账单，不会改写已有账本快照。</p>{error && <p className="inline-error" role="alert">{error}</p>}<form className="operation-form" onSubmit={event => { event.preventDefault(); void createRule() }}><label>位置 ID<input value={locationId} onChange={event => setLocationId(event.target.value)} required autoFocus /></label><label>生效日期<input type="date" value={from} onChange={event => setFrom(event.target.value)} required /></label><label>手续费（基点）<input type="number" inputMode="numeric" value={feeBps} onChange={event => setFeeBps(event.target.value)} required /></label><label>固定费（分）<input type="number" inputMode="numeric" value={fixedFeeMinor} onChange={event => setFixedFeeMinor(event.target.value)} required /></label><label>平台分成（基点）<input type="number" inputMode="numeric" value={platformBps} onChange={event => setPlatformBps(event.target.value)} required /></label><div className="dialog-actions"><ActionButton type="button" className="secondary-button" onClick={() => setTask(null)} disabled={busy}>取消</ActionButton><ActionButton type="submit" className="primary-button" disabled={busy}>{busy ? '保存中…' : '新增规则版本'}</ActionButton></div></form></dialog></div>}
    {task === 'case' && <div className="dialog-backdrop" role="presentation"><dialog ref={taskModal.dialogRef} className="inline-dialog" aria-modal="true" aria-labelledby="settlement-case-title" aria-busy={busy}><div className="dialog-heading"><h2 id="settlement-case-title">新建差异案件</h2><ActionButton type="button" className="text-button" onClick={() => setTask(null)} disabled={busy} aria-label="关闭差异案件窗口">×</ActionButton></div><p>记录需要调查的证据或金额差异，不会直接改动账单金额。</p>{error && <p className="inline-error" role="alert">{error}</p>}<form className="operation-form" onSubmit={event => { event.preventDefault(); void createCase() }}><label>位置 ID<input value={locationId} onChange={event => setLocationId(event.target.value)} required autoFocus /></label><label>案件类型<select value={caseType} onChange={event => setCaseType(event.target.value)}><option value="amount_difference">金额差异</option><option value="missing_evidence">缺少凭证</option><option value="changed_evidence">凭证已变更</option></select></label><label>说明<textarea rows={4} value={caseDescription} onChange={event => setCaseDescription(event.target.value)} maxLength={1000} required /></label><div className="dialog-actions"><ActionButton type="button" className="secondary-button" onClick={() => setTask(null)} disabled={busy}>取消</ActionButton><ActionButton type="submit" className="primary-button" disabled={busy}>{busy ? '创建中…' : '创建案件'}</ActionButton></div></form></dialog></div>}
    {selected && <SettlementDetail dialogRef={detailModal.dialogRef} bill={selected} busy={busy} error={error} mutate={mutate} entryPage={entryPage} entryPageSize={entryPageSize} entryTotal={entryTotal} onEntryPage={(nextPage, nextSize) => { setEntryPage(nextPage); setEntryPageSize(nextSize); void loadBillDetail(selected, nextPage, nextSize) }} close={() => { if (!busy) setSelected(null) }} />}
  </>
}

function CaseRow({ item, busy, mutate }: { item: SettlementCase; busy: boolean; mutate: (path: string, body?: unknown) => Promise<boolean> }) {
  return <article className="settlement-case"><div><strong>{item.type}</strong><p>{item.description}</p><small>{item.location_id} · {item.order_id || '无订单'}</small></div><span className={`status-badge ${item.status === 'resolved' ? 'online' : item.status === 'submitted' ? 'attention' : 'unknown'}`}>{item.status}</span>{item.status !== 'resolved' && <ActionButton type="button" className="secondary-button" disabled={busy} onClick={() => void mutate(`/api/v1/operator/settlements/cases/${item.id}/${item.status === 'open' ? 'submit' : 'resolve'}`)}>标记{item.status === 'open' ? '已提交' : '已解决'}</ActionButton>}</article>
}

function SettlementDetail({ dialogRef, bill, busy, error, mutate, entryPage, entryPageSize, entryTotal, onEntryPage, close }: { dialogRef: RefObject<HTMLDialogElement>; bill: SettlementBill; busy: boolean; error: string; mutate: (path: string, body?: unknown) => Promise<boolean>; entryPage: number; entryPageSize: number; entryTotal: number; onEntryPage: (page: number, pageSize: number) => void; close: () => void }) {
  const [reference, setReference] = useState(bill.payment?.reference ?? '')
  const [receiptKey, setReceiptKey] = useState(bill.payment?.request_key ?? `receipt-${crypto.randomUUID()}`)
  const [amount, setAmount] = useState(String(Math.abs(bill.totals.due_minor)))
  const [receivedAt, setReceivedAt] = useState(() => new Date().toISOString().slice(0, 16))
  const [reason, setReason] = useState('')
  const submitPayment = async () => { if (await mutate(`/api/v1/operator/settlements/bills/${bill.id}/payment`, { request_key: receiptKey, reference, amount_minor: Number(amount), currency: bill.currency, received_at: new Date(receivedAt).toISOString(), reason })) close() }
  const decide = async (action: 'verify' | 'reject') => { if (await mutate(`/api/v1/operator/settlements/bills/${bill.id}/${action}`, { receipt_request_key: bill.payment?.request_key, reason })) close() }

  return <div className="dialog-backdrop" role="presentation"><dialog ref={dialogRef} className="inline-dialog dialog-wide" aria-modal="true" aria-labelledby="settlement-detail-title" aria-busy={busy}><div className="dialog-heading"><div><p className="eyebrow">SETTLEMENT BILL</p><h2 id="settlement-detail-title">{bill.id}</h2></div><ActionButton type="button" className="text-button" onClick={close} disabled={busy} aria-label="关闭账单详情">×</ActionButton></div>{error && <p className="inline-error" role="alert">{error}</p>}<p>{bill.location_id} · {localDate(bill.from)} — {localDate(bill.to)} · {statusLabels[bill.status]}</p><div className="analytics-grid"><article className="analytics-card"><h3>毛收入</h3><strong>{amountMinor(bill.totals.gross_minor, bill.currency)}</strong></article><article className="analytics-card"><h3>退款</h3><strong>{amountMinor(bill.totals.refund_minor, bill.currency)}</strong></article><article className="analytics-card"><h3>应收/应付</h3><strong>{amountMinor(bill.totals.due_minor, bill.currency)}</strong></article></div><div className="table-scroll"><table className="legacy-table"><thead><tr><th>证据</th><th>类型</th><th>金额</th><th>发生时间</th></tr></thead><tbody>{bill.entries.map(entry => <tr key={entry.id}><th>{entry.evidence_id}</th><td>{entry.kind}</td><td>{amountMinor(entry.amount_minor, entry.currency)}</td><td>{new Date(entry.occurred_at).toLocaleString('zh-CN')}</td></tr>)}</tbody></table></div><Pagination label="账单证据分页" page={entryPage} pageSize={entryPageSize} total={entryTotal} loading={busy} onPageChange={value => onEntryPage(value, entryPageSize)} onPageSizeChange={value => onEntryPage(1, value)} />{bill.status === 'payable' && <div className="settlement-payment-form"><h3>{bill.payment ? '收款复核' : '记录收款凭证'}</h3>{bill.payment ? <><p>凭证 {bill.payment.reference} · {amountMinor(bill.payment.amount_minor, bill.currency)} · 记录人 {bill.payment.actor_id}</p><label>复核说明<textarea value={reason} onChange={event => setReason(event.target.value)} /></label><div className="button-row"><ActionButton type="button" className="secondary-button" disabled={busy} onClick={() => void decide('reject')}>驳回凭证</ActionButton><ActionButton type="button" className="primary-button" disabled={busy} onClick={() => void decide('verify')}>确认收款</ActionButton></div></> : <><label>请求幂等键<input value={receiptKey} onChange={event => setReceiptKey(event.target.value)} /></label><label>收款参考号<input value={reference} onChange={event => setReference(event.target.value)} /></label><label>金额（分）<input inputMode="numeric" value={amount} onChange={event => setAmount(event.target.value)} /></label><label>收款日期<input type="datetime-local" value={receivedAt} onChange={event => setReceivedAt(event.target.value)} /></label><label>说明<textarea value={reason} onChange={event => setReason(event.target.value)} /></label><ActionButton type="button" className="primary-button" disabled={busy || !reference.trim()} onClick={() => void submitPayment()}>提交收款凭证</ActionButton></>}</div>}</dialog></div>
}
