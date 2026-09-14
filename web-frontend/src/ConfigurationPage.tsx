import { useEffect, useMemo, useState } from 'react'
import { ApiError, type ApiClient } from './api'
import { normalizeOperatorsResponse, type Operator } from './operators'
import { PaymentConfigsPage } from './PaymentConfigsPage'
import { configurationText, createConfigurationDraftPayload, createConfigurationPublishPayload, normalizeConfigurationReport, type ConfigurationDraft, type ConfigurationReport, type ConfigurationSource } from './configuration'
import { useModalDialog } from './useModalDialog'
import { WorkspaceTabPanel, WorkspaceTabs } from './WorkspaceTabs'

type ConfigurationPageProps = { client: ApiClient; canManage: boolean; isPlatformAdmin: boolean }
type Preview = { draft: ConfigurationDraft; expected_version_id: string | null; before: unknown; after: unknown; devices: ConfigurationReport['devices'] }
type ConfigurationWorkspaceTab = 'drafts' | 'deployments' | 'versions' | 'payments'

const emptyConfig = JSON.stringify({ currency: 'CNY', packages: [{ id: 'standard', name: 'Standard', price_minor: 500, copies: 1 }], timezone: 'Asia/Shanghai', capture_countdown_seconds: 5, print_enabled: true }, null, 2)

function formatJSON(value: unknown): string { return JSON.stringify(value, null, 2) }

export function ConfigurationPage({ client, canManage, isPlatformAdmin }: ConfigurationPageProps) {
  const [activeTab, setActiveTab] = useState<ConfigurationWorkspaceTab>('drafts')
  const [source, setSource] = useState<ConfigurationSource>('device')
  const [operatorId, setOperatorId] = useState('')
  const [operators, setOperators] = useState<Operator[]>([])
  const [report, setReport] = useState<ConfigurationReport | null>(null)
  const [preview, setPreview] = useState<Preview | null>(null)
  const [draftOpen, setDraftOpen] = useState(false)
  const [draftID, setDraftID] = useState('')
  const [draftRevision, setDraftRevision] = useState<number | undefined>()
  const [locationID, setLocationID] = useState('')
  const [reason, setReason] = useState('')
  const [configDraft, setConfigDraft] = useState(emptyConfig)
  const [inherit, setInherit] = useState(false)
  const [loading, setLoading] = useState(canManage)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [saved, setSaved] = useState(false)
  const draftModal = useModalDialog(draftOpen, () => { if (!saving) setDraftOpen(false) })
  const previewModal = useModalDialog(Boolean(preview), () => { if (!saving) setPreview(null) })

  const query = isPlatformAdmin && operatorId ? `?operator_id=${encodeURIComponent(operatorId)}&source=${source}` : `?source=${source}`
  const load = async () => {
    if (!canManage || isPlatformAdmin && !operatorId) return
    setLoading(true)
    setError('')
    try { setReport(normalizeConfigurationReport(await client.get<unknown>(`/api/v1/operator/configuration${query}`))) } catch (cause) { setError(cause instanceof ApiError ? cause.message : '配置发布记录暂不可用，请稍后重试') } finally { setLoading(false) }
  }

  useEffect(() => {
    if (!canManage || !isPlatformAdmin) return
    client.get<unknown>('/api/v1/operator/distributors').then(response => {
      const values = normalizeOperatorsResponse(response)
      setOperators(values)
      setOperatorId(current => current && values.some(value => value.id === current) ? current : '')
    }).catch(cause => setError(cause instanceof ApiError ? cause.message : '运营商列表暂不可用'))
  }, [canManage, client, isPlatformAdmin])

  useEffect(() => { void load() }, [canManage, client, isPlatformAdmin, source, operatorId])

  const locations = useMemo(() => [...new Set((report?.devices ?? []).map(device => device.location).filter((value): value is string => Boolean(value)))].sort(), [report])
  const resetDraft = () => { setDraftID(''); setDraftRevision(undefined); setLocationID(''); setReason(''); setConfigDraft(emptyConfig); setInherit(false); setSaved(false) }
  const openNew = () => { resetDraft(); setPreview(null); setDraftOpen(true) }
  const openExisting = (draft: ConfigurationDraft) => { setDraftID(draft.id); setDraftRevision(draft.revision); setLocationID(draft.location_id ?? ''); setReason(draft.reason); setConfigDraft(configurationText(draft.config)); setInherit(draft.inherit); setPreview(null); setSaved(false); setDraftOpen(true) }

  const save = async () => {
    setSaving(true); setError(''); setSaved(false)
    try {
      const payload = createConfigurationDraftPayload({ id: draftID || undefined, operatorId: isPlatformAdmin ? operatorId : undefined, locationId: locationID, source, configText: configDraft, reason, revision: draftRevision, inherit })
      const savedDraft = await client.post<ConfigurationDraft>('/api/v1/operator/configuration/drafts', payload)
      setDraftID(savedDraft.id); setDraftRevision(savedDraft.revision); setSaved(true); setDraftOpen(false); await load()
    } catch (cause) { setError(cause instanceof ApiError ? cause.message : cause instanceof Error ? cause.message : '配置草稿保存失败') } finally { setSaving(false) }
  }

  const showPreview = async (draft: ConfigurationDraft) => {
    setError('')
    try { setPreview(await client.get<Preview>(`/api/v1/operator/configuration/drafts/${encodeURIComponent(draft.id)}/preview${isPlatformAdmin && operatorId ? `?operator_id=${encodeURIComponent(operatorId)}` : ''}`)) } catch (cause) { setError(cause instanceof ApiError ? cause.message : '配置影响预览失败') }
  }

  const publish = async () => {
    if (!preview) return
    setSaving(true); setError('')
    try { await client.post(`/api/v1/operator/configuration/drafts/${encodeURIComponent(preview.draft.id)}/publish${isPlatformAdmin && operatorId ? `?operator_id=${encodeURIComponent(operatorId)}` : ''}`, createConfigurationPublishPayload(preview.draft.revision, preview.expected_version_id)); setPreview(null); resetDraft(); await load() } catch (cause) { setError(cause instanceof ApiError ? cause.message : '配置发布失败，请刷新后重试') } finally { setSaving(false) }
  }

  const retry = async (deploymentID: string) => {
    try { await client.post(`/api/v1/operator/configuration/deployments/${encodeURIComponent(deploymentID)}/retry${isPlatformAdmin && operatorId ? `?operator_id=${encodeURIComponent(operatorId)}` : ''}`, {}); await load() } catch (cause) { setError(cause instanceof ApiError ? cause.message : '重新下发失败') }
  }

  if (!canManage) return <section className="page-panel"><h2>配置中心</h2><p className="empty-state">当前角色没有配置管理权限。</p></section>

  const tabs = [
    { id: 'drafts' as const, label: '配置草稿', count: report?.drafts.length },
    { id: 'deployments' as const, label: '设备下发', count: report?.deployments.length },
    { id: 'versions' as const, label: '版本记录', count: report?.versions.length },
    { id: 'payments' as const, label: '支付与定价' },
  ]

  return <>
    <div className="configuration-workspace">
      <WorkspaceTabs id="configuration-workspace" label="配置工作区" tabs={tabs} active={activeTab} onChange={setActiveTab} />
      {activeTab === 'payments' ? <WorkspaceTabPanel id="configuration-workspace" tab="payments" label="支付与定价" active><PaymentConfigsPage client={client} canManage={canManage} isPlatformAdmin={isPlatformAdmin} /></WorkspaceTabPanel> : <section className="page-panel configuration-page" aria-labelledby="configuration-title" aria-busy={loading || saving}>
      <header className="page-heading"><div><p className="eyebrow">VERSIONED CONFIGURATION</p><h2 id="configuration-title">{activeTab === 'drafts' ? '配置草稿' : activeTab === 'deployments' ? '设备下发' : '版本记录'}</h2><p className="page-description">{activeTab === 'drafts' ? '先保存草稿并预览影响，再发布不可变版本。' : activeTab === 'deployments' ? '发送命令不等于设备已生效；以设备上行的 applied 事件为准。' : '查看已发布的不可变配置版本和作用域。'}</p></div>{activeTab === 'drafts' && <button ref={draftModal.triggerRef} className="primary-button" type="button" onClick={openNew}>新建草稿</button>}</header>
      <div className="configuration-toolbar"><div className="source-switcher" role="group" aria-label="配置来源"><button className={source === 'device' ? 'selected' : ''} type="button" aria-pressed={source === 'device'} onClick={() => { setSource('device'); setPreview(null) }}>实体设备</button><button className={source === 'simulation' ? 'selected' : ''} type="button" aria-pressed={source === 'simulation'} onClick={() => { setSource('simulation'); setPreview(null) }}>模拟设备</button></div>
      {isPlatformAdmin && <label className="configuration-scope">查看运营商数据<select value={operatorId} onChange={event => { setOperatorId(event.target.value); setPreview(null) }}><option value="">请选择数据范围</option>{operators.map(operator => <option value={operator.id} key={operator.id}>{operator.name}</option>)}</select></label>}</div>
      {error && <p className="inline-error" role="alert">{error}</p>}{saved && <p className="save-status" role="status">草稿已保存。</p>}
      {isPlatformAdmin && !operatorId ? <p className="empty-state">平台管理员请选择一个运营商数据范围；这不会切换登录身份。</p> : !report && loading ? <div className="operator-table-skeleton skeleton" aria-label="正在加载配置发布记录" /> : report && <>
        <WorkspaceTabPanel id="configuration-workspace" tab="drafts" label="配置草稿" active={activeTab === 'drafts'}>{report.drafts.length === 0 ? <p className="empty-state">暂无草稿。</p> : <div className="table-scroll"><table className="legacy-table"><caption className="sr-only">配置草稿</caption><thead><tr><th>作用域</th><th>修订</th><th>说明</th><th>操作</th></tr></thead><tbody>{report.drafts.map(draft => <tr key={draft.id}><th>{draft.location_id || '运营商默认'}<small>{draft.id}</small></th><td>{draft.revision}</td><td>{draft.reason}{draft.inherit && <small>继承默认</small>}</td><td className="table-actions"><button className="text-button" type="button" onClick={event => { draftModal.rememberTrigger(event.currentTarget); openExisting(draft) }}>编辑</button><button className="text-button" type="button" onClick={event => { previewModal.rememberTrigger(event.currentTarget); void showPreview(draft) }}>预览影响</button></td></tr>)}</tbody></table></div>}</WorkspaceTabPanel>
        <WorkspaceTabPanel id="configuration-workspace" tab="deployments" label="设备下发" active={activeTab === 'deployments'}><p className="inline-info">sent 表示已进入 MQTT 下发链路；只有设备上行的 applied 事件才表示配置真正生效。</p>{report.deployments.length === 0 ? <p className="empty-state">暂无下发记录。</p> : <div className="table-scroll"><table className="legacy-table"><caption className="sr-only">配置设备下发记录</caption><thead><tr><th>设备</th><th>目标版本</th><th>状态</th><th>时间</th><th>操作</th></tr></thead><tbody>{report.deployments.map(deployment => <tr key={deployment.id}><th>{report.devices.find(device => device.id === deployment.device_id)?.name || deployment.device_id}<small>{deployment.location_id || '未设置位置'}</small></th><td><code>{deployment.version_id}</code></td><td><span className={`status-badge ${deployment.status === 'applied' ? 'online' : deployment.status === 'failed' ? 'offline' : 'attention'}`}>{deployment.status}</span>{deployment.message && <small>{deployment.message}</small>}</td><td>{deployment.created_at ? new Date(deployment.created_at).toLocaleString('zh-CN') : '时间未知'}</td><td>{deployment.status !== 'applied' && <button className="text-button" type="button" onClick={() => void retry(deployment.id)}>重试</button>}</td></tr>)}</tbody></table></div>}</WorkspaceTabPanel>
        <WorkspaceTabPanel id="configuration-workspace" tab="versions" label="版本记录" active={activeTab === 'versions'}>{report.versions.length === 0 ? <p className="empty-state">暂无已发布版本。</p> : <div className="table-scroll"><table className="legacy-table"><caption className="sr-only">不可变配置版本</caption><thead><tr><th>版本</th><th>作用域</th><th>说明</th><th>发布时间</th></tr></thead><tbody>{report.versions.map(version => <tr key={version.id}><th><code>{version.id}</code></th><td>{version.location_id || '运营商默认'}</td><td>{version.reason || '无说明'}</td><td>{version.created_at ? new Date(version.created_at).toLocaleString('zh-CN') : '时间未知'}</td></tr>)}</tbody></table></div>}</WorkspaceTabPanel>
      </>}
    </section>}
    </div>
    {draftOpen && <div className="dialog-backdrop" role="presentation"><dialog ref={draftModal.dialogRef} className="inline-dialog dialog-wide" aria-modal="true" aria-labelledby="configuration-draft-title" aria-busy={saving}><div className="dialog-heading"><h2 id="configuration-draft-title">{draftID ? '编辑配置草稿' : '新建配置草稿'}</h2><button className="text-button" type="button" onClick={() => setDraftOpen(false)} disabled={saving} aria-label="关闭配置草稿编辑器">×</button></div><p className="inline-info">保存草稿不会激活设备；发布前请先查看字段差异和受影响设备。</p>{error && <p className="inline-error" role="alert">{error}</p>}<form className="settings-form compact-form" onSubmit={event => { event.preventDefault(); void save() }}><label>作用域<select value={locationID} onChange={event => setLocationID(event.target.value)} disabled={Boolean(draftID)}><option value="">运营商默认</option>{locations.map(location => <option value={location} key={location}>{location} · 位置覆盖</option>)}</select></label><label>发布说明<input value={reason} maxLength={1000} onChange={event => setReason(event.target.value)} placeholder="例如：调整标准套餐和营业时间" required /></label><label className="checkbox-row"><input type="checkbox" checked={inherit} onChange={event => setInherit(event.target.checked)} /><span>移除位置覆盖并继承默认配置<small>仅位置覆盖草稿可使用。</small></span></label><label>配置 JSON<textarea rows={15} value={configDraft} onChange={event => setConfigDraft(event.target.value)} spellCheck={false} /></label><div className="dialog-actions"><button className="secondary-button" type="button" onClick={() => setDraftOpen(false)} disabled={saving}>取消</button><button className="primary-button" type="submit" disabled={saving}>{saving ? '保存中…' : '保存草稿'}</button></div></form></dialog></div>}
    {preview && <div className="dialog-backdrop" role="presentation"><dialog ref={previewModal.dialogRef} className="inline-dialog dialog-wide" aria-modal="true" aria-labelledby="configuration-preview-title" aria-busy={saving}><div className="dialog-heading"><div><h2 id="configuration-preview-title">发布预览</h2><p>草稿 revision {preview.draft.revision} · {preview.devices.length} 台受影响设备</p></div><button className="text-button" type="button" onClick={() => setPreview(null)} disabled={saving} aria-label="关闭发布预览">×</button></div>{error && <p className="inline-error" role="alert">{error}</p>}<div className="analytics-grid configuration-diff-grid"><div><h3>发布前</h3><pre>{formatJSON(preview.before ?? '未发布')}</pre></div><div><h3>发布后</h3><pre>{formatJSON(preview.after)}</pre></div></div><h3>受影响设备</h3><ul className="plain-list">{preview.devices.map(device => <li key={device.id}>{device.name} · {device.location || '未设置位置'}</li>)}</ul><p className="inline-info">发送配置不代表设备已生效；每台设备仍需返回 applied 证据。</p><div className="dialog-actions"><button className="secondary-button" type="button" onClick={() => setPreview(null)} disabled={saving}>返回草稿</button><button className="primary-button" type="button" onClick={() => void publish()} disabled={saving}>{saving ? '发布中…' : '确认发布'}</button></div></dialog></div>}
  </>
}
