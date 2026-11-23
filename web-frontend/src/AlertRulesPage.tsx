import { useEffect, useId, useState } from 'react'
import { ActionButton } from './ActionButton'
import { AlertRuleEditor } from './AlertRuleEditor'
import type { ApiClient } from './api'
import { useOperatorScope } from './OperatorScopeContext'

type Rule = { id: string; name: string; content: string; enabled: boolean; version: number }
const defaultRule = `rule DeviceFault "设备故障告警" salience 10 {
    when
        MF.IsFault == true || MF.Status == "error"
    then
        MF.Alert = true;
        MF.AlertKind = "device_fault";
        MF.AlertReason = MF.Message;
        Retract("DeviceFault");
}`

export function AlertRulesPage({ client, isPlatformAdmin }: { client: ApiClient; isPlatformAdmin: boolean }) {
  const ruleContentLabel = useId()
  const { operatorId } = useOperatorScope()
  const query = isPlatformAdmin ? `?tenant_id=${encodeURIComponent(operatorId)}` : ''
  const [rule, setRule] = useState<Rule | null>(null)
  const [name, setName] = useState('设备告警'), [content, setContent] = useState(defaultRule), [enabled, setEnabled] = useState(true)
  const [loading, setLoading] = useState(true), [ready, setReady] = useState(false), [saving, setSaving] = useState(false), [error, setError] = useState(''), [saved, setSaved] = useState(false)
  useEffect(() => {
    if (isPlatformAdmin && !operatorId) { setLoading(false); return }
    let cancelled = false
    setLoading(true); setReady(false); setError(''); setSaved(false)
    client.get<{ items: Rule[] }>(`/api/v1/operator/alert-rules${query}`).then(response => {
      if (cancelled) return
      const first = response.items?.[0] ?? null
      setRule(first); setName(first?.name ?? '设备告警'); setContent(first?.content ?? defaultRule); setEnabled(first?.enabled ?? true); setReady(true)
    }).catch(cause => { if (!cancelled) setError(cause instanceof Error ? cause.message : '读取告警规则失败') }).finally(() => { if (!cancelled) setLoading(false) })
    return () => { cancelled = true }
  }, [client, query, operatorId, isPlatformAdmin])
  const save = async () => {
    setSaving(true); setSaved(false); setError('')
    try {
      const payload = { name: name.trim(), content: content.trim(), enabled }
      if (rule) await client.put(`/api/v1/operator/alert-rules/${encodeURIComponent(rule.id)}${query}`, payload)
      else await client.post(`/api/v1/operator/alert-rules${query}`, payload)
      setReady(false)
      const response = await client.get<{ items: Rule[] }>(`/api/v1/operator/alert-rules${query}`)
      setRule(response.items?.[0] ?? null); setReady(true); setSaved(true)
    } catch (cause) { setError(cause instanceof Error ? cause.message : '保存告警规则失败') }
    finally { setSaving(false) }
  }
  if (isPlatformAdmin && !operatorId) return <section className="page-panel"><h2>告警规则</h2><p>请先在左侧选择一个运营商。</p></section>
  const disabled = loading || saving || !ready
  return <section className="page-panel" aria-busy={loading || saving}>
    <div className="page-heading"><div><h2>告警规则</h2><p className="page-description">配置设备事件触发告警的条件。</p></div></div>
    {error && <p role="alert" className="inline-error">{error}</p>}
    {saved && <p role="status">告警规则已保存。</p>}
    <form className="settings-form compact-form" onSubmit={event => { event.preventDefault(); void save() }}>
      <fieldset className="field-wide alert-rule-fieldset" disabled={disabled}>
        <legend>MQTT 告警规则</legend>
        <label>规则名称<input required maxLength={120} value={name} onChange={event => { setName(event.target.value); setSaved(false) }} /></label>
        <div className="alert-rule-field">
          <span id={ruleContentLabel}>规则内容</span>
          <AlertRuleEditor value={content} labelId={ruleContentLabel} disabled={disabled}
            onChange={value => { setContent(value); setSaved(false) }} />
        </div>
        <label><input type="checkbox" checked={enabled} onChange={event => { setEnabled(event.target.checked); setSaved(false) }} />启用规则</label>
        {rule && <p>当前版本：v{rule.version}</p>}
        <p className="muted">规则保存后会在下一条 MQTT 消息到达时生效。</p>
      </fieldset>
      <div className="form-actions">
        <ActionButton type="submit" className="primary-button" disabled={disabled || !name.trim() || !content.trim()}>保存</ActionButton>
      </div>
    </form>
  </section>
}
