import { ActionButton } from './ActionButton'
import { useEffect, useState, type FormEvent } from 'react'
import { ApiError, type ApiClient } from './api'
import { normalizeOperatorsResponse, type Operator } from './operators'
import { PricingPlansSection } from './PricingPlansSection'
import { Pagination } from './PaginationControl'
import { collectAllPages, paginatedPath, paginationMeta } from './pagination'
import { createPaymentConfigPayload, emptyPaymentConfigForm, normalizePaymentConfigs, paymentConfigForm, paymentGatewayLabel, type PaymentConfig, type PaymentConfigForm } from './paymentConfigs'
import { useModalDialog } from './useModalDialog'

type PaymentConfigsPageProps = { client: ApiClient; canManage: boolean; isPlatformAdmin: boolean }

const gatewayTypes = [
  { value: 'wechat', label: '微信支付' },
  { value: 'alipay', label: '支付宝' },
  { value: 'paypal', label: 'PayPal' },
  { value: 'dummy', label: '模拟支付' },
]

export function PaymentConfigsPage({ client, canManage, isPlatformAdmin }: PaymentConfigsPageProps) {
  const [configs, setConfigs] = useState<PaymentConfig[]>([])
  const [operators, setOperators] = useState<Operator[]>([])
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(20)
  const [total, setTotal] = useState(0)
  const [form, setForm] = useState<PaymentConfigForm>(() => emptyPaymentConfigForm())
  const [dialog, setDialog] = useState(false)
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const paymentModal = useModalDialog(dialog, () => { if (!saving) setDialog(false) })

  const loadConfigs = async () => {
    if (!canManage) { setLoading(false); return }
    setLoading(true)
    setError('')
    try {
      const [configResponse, operatorResponse] = await Promise.all([
        client.get<unknown>(paginatedPath('/api/v1/payments/configs', page, pageSize)),
        isPlatformAdmin ? collectAllPages((operatorPage, size) => client.get<unknown>(paginatedPath('/api/v1/operator/distributors', operatorPage, size)), normalizeOperatorsResponse) : Promise.resolve(null),
      ])
      const values = normalizePaymentConfigs(configResponse)
      setConfigs(values)
      setTotal(paginationMeta(configResponse, values.length).total)
      if (operatorResponse) setOperators(operatorResponse)
    } catch (cause) {
      setError(cause instanceof ApiError ? cause.message : '支付配置暂不可用，请稍后重试')
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => { void loadConfigs() }, [canManage, client, isPlatformAdmin, page, pageSize])

  const openCreate = () => { setForm(emptyPaymentConfigForm('', '')); setDialog(true) }
  const openEdit = (config: PaymentConfig) => { setForm(paymentConfigForm(config)); setDialog(true) }

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    setSaving(true)
    setError('')
    try {
      await client.patch('/api/v1/payments/configs', createPaymentConfigPayload(form))
      setDialog(false)
      await loadConfigs()
    } catch (cause) {
      setError(cause instanceof ApiError ? cause.message : cause instanceof Error ? cause.message : '支付配置保存失败，请稍后重试')
    } finally {
      setSaving(false)
    }
  }

  if (!canManage) return <section className="page-panel" aria-labelledby="payment-config-title"><div className="section-heading"><div><p className="eyebrow">PAYMENT CONFIGURATION</p><h2 id="payment-config-title">支付配置</h2></div></div><p className="empty-state">当前角色没有支付配置管理权限。</p></section>

  return <>
  <section className="page-panel" aria-labelledby="payment-config-title" aria-busy={loading || saving}>
    <header className="page-heading"><div><p className="eyebrow">PAYMENT CONFIGURATION</p><h2 id="payment-config-title">支付配置</h2><p className="page-description">管理支付渠道、账号和凭据。密钥加密保存，不会回显。</p></div><ActionButton ref={paymentModal.triggerRef} className="primary-button" type="button" onClick={openCreate}>新增支付渠道</ActionButton></header>
    <p className="inline-info">支付回调、二维码和支付状态由系统统一处理。编辑时留空密钥字段，将保留已保存的密钥。</p>
    {error && <p className="inline-error" role="alert">{error}</p>}
    {loading ? <div className="operator-table-skeleton skeleton" aria-label="正在加载支付配置" /> : configs.length === 0 ? <p className="empty-state">尚未配置支付渠道。</p> : <div className="table-scroll"><table className="legacy-table payment-config-table"><caption className="sr-only">支付渠道配置</caption><thead><tr><th scope="col">渠道</th>{isPlatformAdmin && <th scope="col">运营商</th>}<th scope="col">模式</th><th scope="col">凭据</th><th scope="col">更新时间</th><th scope="col">操作</th></tr></thead><tbody>{configs.map(config => <tr key={config.id}><th scope="row"><strong>{paymentGatewayLabel(config.gateway_type)}</strong><small>{config.account_name || config.id}</small></th>{isPlatformAdmin && <td>{operators.find(operator => operator.id === config.operator_id)?.name ?? config.operator_id}</td>}<td><span className={`status-badge ${config.is_enabled ? 'online' : 'offline'}`}>{config.is_enabled ? '已启用' : '已停用'}</span><small>{config.default_pay_mode === 'native' ? '原生支付' : '网页支付'}</small></td><td>{[config.has_private_key && '私钥', config.has_public_key && '公钥', config.has_platform_key && '平台密钥', config.has_config_data && '附加配置'].filter(Boolean).join(' · ') || '未配置凭据'}</td><td>{config.updated_at ? new Date(config.updated_at).toLocaleString('zh-CN') : '时间未知'}</td><td><ActionButton className="text-button" type="button" onClick={event => { paymentModal.rememberTrigger(event.currentTarget); openEdit(config) }}>编辑</ActionButton></td></tr>)}</tbody></table></div>}
    <Pagination label="支付配置分页" page={page} pageSize={pageSize} total={total} loading={loading} onPageChange={setPage} onPageSizeChange={value => { setPage(1); setPageSize(value) }} />

    {dialog && <div className="dialog-backdrop" role="presentation"><dialog ref={paymentModal.dialogRef} className="inline-dialog dialog-wide" aria-modal="true" aria-labelledby="payment-config-dialog-title" aria-busy={saving}><div className="dialog-heading"><h3 id="payment-config-dialog-title">{form.id ? '编辑支付渠道' : '新增支付渠道'}</h3><ActionButton className="text-button" type="button" onClick={() => setDialog(false)} disabled={saving} aria-label="关闭支付配置表单">×</ActionButton></div><p>敏感字段不会预填；不修改时保持为空即可。</p>{error && <p className="inline-error" role="alert">{error}</p>}<form className="settings-form compact-form" onSubmit={submit}>
      {isPlatformAdmin && <label>运营商<select required disabled={Boolean(form.id)} value={form.operatorId} onChange={event => setForm(current => ({ ...current, operatorId: event.target.value }))}><option value="">请选择运营商</option>{operators.map(operator => <option value={operator.id} key={operator.id}>{operator.name}</option>)}</select></label>}
      <label>支付渠道<select disabled={Boolean(form.id)} value={form.gatewayType} onChange={event => setForm(current => ({ ...current, gatewayType: event.target.value }))}>{gatewayTypes.map(option => <option value={option.value} key={option.value}>{option.label}</option>)}</select></label>
      <label>账号名称<input required maxLength={120} value={form.accountName} onChange={event => setForm(current => ({ ...current, accountName: event.target.value }))} /></label>
      <label>应用 ID<input maxLength={255} value={form.appId} onChange={event => setForm(current => ({ ...current, appId: event.target.value }))} /></label>
      <label>支付模式<select value={form.defaultPayMode} onChange={event => setForm(current => ({ ...current, defaultPayMode: event.target.value }))}><option value="native">原生支付</option><option value="web">网页支付</option></select></label>
      <label className="checkbox-row"><input type="checkbox" checked={form.isEnabled} onChange={event => setForm(current => ({ ...current, isEnabled: event.target.checked }))} /><span>启用此支付渠道<small>禁用后不会出现在新的支付选项中。</small></span></label>
      <label className="field-wide">网关地址<input type="url" value={form.gatewayUrl} onChange={event => setForm(current => ({ ...current, gatewayUrl: event.target.value }))} placeholder="留空使用默认网关" /></label>
      <label className="field-wide">私钥<input type="password" autoComplete="new-password" value={form.privateKey} onChange={event => setForm(current => ({ ...current, privateKey: event.target.value }))} placeholder="留空保持现有密钥" /></label>
      <label className="field-wide">公钥<input type="password" autoComplete="new-password" value={form.publicKey} onChange={event => setForm(current => ({ ...current, publicKey: event.target.value }))} placeholder="留空保持现有密钥" /></label>
      <label className="field-wide">平台密钥<input type="password" autoComplete="new-password" value={form.platformKey} onChange={event => setForm(current => ({ ...current, platformKey: event.target.value }))} placeholder="留空保持现有密钥" /></label>
      <label className="field-wide">附加配置 JSON<textarea rows={4} value={form.configDataText} onChange={event => setForm(current => ({ ...current, configDataText: event.target.value }))} placeholder='例如 {"mch_id":"...","serial_no":"..."}' /></label>
      <div className="dialog-actions"><ActionButton className="secondary-button" type="button" onClick={() => setDialog(false)} disabled={saving}>取消</ActionButton><ActionButton className="primary-button" type="submit" disabled={saving}>{saving ? '保存中…' : '保存配置'}</ActionButton></div>
    </form></dialog></div>}
  </section>
  <PricingPlansSection client={client} canManage={canManage} isPlatformAdmin={isPlatformAdmin} />
  </>
}
