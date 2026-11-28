import { useEffect, useRef, useState, type FormEvent } from 'react'
import { ActionButton } from './ActionButton'
import { type ApiClient } from './api'
import { Pagination } from './PaginationControl'
import { useModalDialog } from './useModalDialog'
import type { DeviceModel } from './DeviceModelsPage'
import { deviceReleasePath } from './routes'
import './software-uploads.css'

const uploadsPath = '/api/v1/operator/software-uploads'
const maxZIPBytes = 512 * 1024 * 1024
const platforms = { 'windows-x64': 'Windows x64', 'windows-arm64': 'Windows ARM64', 'android-arm64': 'Android ARM64' }
const components = { camera: 'Camera', trident: 'Trident', 'image-mcp': 'Image MCP', manager: 'Manager' }
const categories = { app: '软件', screensaver: '屏保', photo_templates: '模板', background: '背景' }
type Category = keyof typeof categories
type Component = keyof typeof components | Exclude<Category, 'app'>
type Target = { model: string; component: Component; platform: keyof typeof platforms; version: string }
type Upload = Target & {
  id: string; filename: string; size_bytes: number; uploaded_by: string; status: 'pending' | 'uploaded'
  created_at: string; uploaded_at?: string; sha256?: string; can_complete?: boolean; shared?: boolean
  can_download?: boolean; operator_id?: string; operator_name?: string
  signature?: string
}
type UploadPage = { items: Upload[]; total: number }
type UploadSession = { upload: Upload; upload_url?: string }
const initialTarget: Target = { model: '', component: 'camera', platform: 'windows-x64', version: '' }
const packageCategory = (component: Component): Category =>
  component === 'screensaver' || component === 'photo_templates' || component === 'background' ? component : 'app'

function writeArchive(url: string, file: File, request: XMLHttpRequest, onProgress: (value: number) => void): Promise<void> {
  return new Promise((resolve, reject) => {
    request.open('PUT', url)
    request.setRequestHeader('Content-Type', 'application/zip')
    request.setRequestHeader('If-None-Match', '*')
    request.timeout = 15 * 60 * 1000
    request.upload.onprogress = event => {
      if (event.lengthComputable) onProgress(Math.round(event.loaded / event.total * 100))
    }
    request.onerror = () => reject(new Error('S3 上传连接失败，请检查网络后重试。'))
    request.onabort = () => reject(new Error('软件包上传已取消。'))
    request.ontimeout = () => reject(new Error('S3 上传超时，请重试。'))
    request.onload = () => {
      if (request.status >= 200 && request.status < 300) resolve()
      else if (request.status === 412) reject(new Error('此记录已有 S3 文件。请关闭窗口，在上传历史中选择核验。'))
      else reject(new Error(`S3 上传失败（${request.status}）。`))
    }
    request.send(file)
  })
}

export function SoftwareUploads({ client, models, showOwner = false }: { client: ApiClient; models: DeviceModel[]; showOwner?: boolean }) {
  const [data, setData] = useState<UploadPage>({ items: [], total: 0 })
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(20)
  const [categoryFilter, setCategoryFilter] = useState<Category | ''>('')
  const [revision, setRevision] = useState(0)
  const [loading, setLoading] = useState(true)
  const [listError, setListError] = useState('')
  const [notice, setNotice] = useState('')
  const [verification, setVerification] = useState('')
  const [download, setDownload] = useState('')
  const [open, setOpen] = useState(false)
  const [resume, setResume] = useState<Upload | null>(null)
  const [target, setTarget] = useState(initialTarget)
  const [file, setFile] = useState<File | null>(null)
  const [publisherSignature, setPublisherSignature] = useState('')
  const [busy, setBusy] = useState(false)
  const [phase, setPhase] = useState('')
  const [progress, setProgress] = useState<number | null>(null)
  const [uploadError, setUploadError] = useState('')
  const attempt = useRef<{ id: string; signature: string; file: File; sent: boolean } | null>(null)
  const activeRequest = useRef<XMLHttpRequest | null>(null)
  const modal = useModalDialog(open, () => { if (!busy) setOpen(false) })
  const eligibleModels = models.filter(model => model.enabled)

  useEffect(() => {
    let active = true
    setLoading(true)
    setListError('')
    const query = new URLSearchParams({ page: String(page), page_size: String(pageSize) })
    if (categoryFilter) query.set('kind', categoryFilter)
    client.get<UploadPage>(`${uploadsPath}?${query}`).then(result => {
      if (active) setData(result)
    }).catch(cause => {
      if (active) setListError(cause instanceof Error ? cause.message : '无法读取上传历史')
    }).finally(() => { if (active) setLoading(false) })
    return () => { active = false }
  }, [client, page, pageSize, revision, categoryFilter])

  useEffect(() => () => activeRequest.current?.abort(), [])

  function refreshHistory() { setPage(1); setRevision(value => value + 1) }

  function complete(id: string) { return client.post<Upload>(`${uploadsPath}/${encodeURIComponent(id)}/complete`, {}) }

  function openUpload(trigger: HTMLButtonElement, existing: Upload | null = null) {
    modal.rememberTrigger(trigger)
    setResume(existing)
    setTarget(existing ? { model: existing.model, platform: existing.platform, component: existing.component, version: existing.version }
      : { ...initialTarget, model: eligibleModels[0].code })
    setFile(null); setUploadError(''); setProgress(null)
    setPublisherSignature(existing?.signature ?? '')
    attempt.current = null
    setOpen(true)
  }

  async function verifyFromHistory(id: string) {
    setVerification(id)
    setNotice('')
    setListError('')
    try { await complete(id); setNotice('软件包已核验入库。'); refreshHistory() }
    catch (cause) { setListError(cause instanceof Error ? cause.message : '无法核验上传') }
    finally { setVerification('') }
  }

  async function downloadFromHistory(id: string) {
    setDownload(id)
    setListError('')
    try {
      const { download_url } = await client.get<{ download_url: string }>(`${uploadsPath}/${encodeURIComponent(id)}/download-url`)
      window.location.assign(download_url)
    } catch (cause) {
      setListError(cause instanceof Error ? cause.message : '无法下载软件 ZIP')
    } finally { setDownload('') }
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (busy) return
    if (!file || !/\.zip$/i.test(file.name) || file.size < 22 || file.size > maxZIPBytes) {
      setUploadError('请选择有效的 ZIP 文件，单包上限为 512 MiB。')
      return
    }
    if (resume && (file.name !== resume.filename || file.size !== resume.size_bytes)) {
      setUploadError('请选择此记录原来的 ZIP 文件。')
      return
    }
    const signedWindowsApp = packageCategory(target.component) === 'app' && target.platform !== 'android-arm64'
    const detachedSignature = signedWindowsApp ? publisherSignature.trim() : ''
    if (detachedSignature && (file.size > 128 * 1024 * 1024 || !/^[A-Za-z0-9+/]+={0,2}$/.test(detachedSignature))) {
      setUploadError('远程升级包需要 Base64 发布签名，且 ZIP 不得超过 128 MiB。')
      return
    }
    const input = { ...target, version: target.version.trim(), filename: file.name, size_bytes: file.size,
      ...(detachedSignature ? { signature: detachedSignature } : {}) }
    const signature = JSON.stringify(input)
    if (attempt.current?.signature !== signature || attempt.current.file !== file) {
      attempt.current = { id: resume?.id ?? crypto.randomUUID(), signature, file, sent: false }
    }
    const upload = attempt.current
    setBusy(true)
    setUploadError('')
    setNotice('')
    setProgress(null)
    try {
      if (!upload.sent) {
        setPhase('正在申请上传地址')
        const session = await client.post<UploadSession>(uploadsPath, { ...input, id: upload.id })
        if (session.upload.status !== 'uploaded') {
          if (!session.upload_url) throw new Error('上传地址缺失。')
          const request = new XMLHttpRequest()
          activeRequest.current = request
          setPhase('正在上传到 S3')
          setProgress(0)
          await writeArchive(session.upload_url, file, request, setProgress)
        }
        upload.sent = true
      }
      setPhase('正在核验文件并保存记录')
      setProgress(null)
      await complete(upload.id)
      setOpen(false)
      setNotice('软件包已核验入库。')
    } catch (cause) {
      setUploadError(cause instanceof Error ? cause.message : '上传失败')
    } finally {
      activeRequest.current = null
      setBusy(false)
      setPhase('')
      refreshHistory()
    }
  }

  return <section className="page-panel software-uploads" aria-labelledby="software-uploads-title" aria-busy={loading}>
    <header className="page-heading"><h2 id="software-uploads-title">发布包</h2>
      <ActionButton className="primary-button" type="button" disabled={!eligibleModels.length} onClick={event => openUpload(event.currentTarget)}>上传 ZIP</ActionButton>
    </header>
    <label className="software-category-filter">分类 <select value={categoryFilter} onChange={event => {
      setCategoryFilter(event.target.value as Category | ''); setPage(1)
    }}><option value="">全部分类</option>{Object.entries(categories).map(([key, title]) => <option key={key} value={key}>{title}</option>)}</select></label>
    <p role="status">{notice}</p>
    {listError && <p className="inline-error" role="alert">{listError}</p>}
    {loading ? <p role="status">正在读取上传历史…</p> : data.items.length ? <div className="table-scroll">
      <table className="legacy-table"><caption className="sr-only">发布包上传历史</caption><thead><tr>
        <th scope="col">文件</th><th scope="col">型号</th><th scope="col">分类与平台</th><th scope="col">版本</th>
        {showOwner && <th scope="col">归属</th>}<th scope="col">上传人员</th><th scope="col">时间</th><th scope="col">状态</th><th scope="col">操作</th>
      </tr></thead><tbody>{data.items.map(item => <tr key={item.id}>
        <th scope="row"><span className="software-file-name">{item.filename}</span><small>{(item.size_bytes / 1024 ** 2).toFixed(2)} MiB</small></th>
        <td>{models.find(model => model.code === item.model)?.name ?? item.model}</td>
        <td>{categories[packageCategory(item.component)]}{item.component in components ? ` · ${components[item.component as keyof typeof components]}` : ''}
          <small>{platforms[item.platform]}</small></td><td>{item.version}</td>
        {showOwner && <td>{item.operator_name || item.operator_id || '平台'}</td>}
        <td>{item.uploaded_by || (item.shared ? '共享目录' : '—')}</td><td>{new Date(item.uploaded_at ?? item.created_at).toLocaleString('zh-CN')}</td>
        <td>{item.status === 'uploaded' ? '已入库' : '待完成'}</td>
        <td>{item.can_complete && <div className="software-upload-actions">
          <ActionButton className="text-button" type="button" disabled={!!verification || !eligibleModels.some(model => model.code === item.model)}
            onClick={event => openUpload(event.currentTarget, item)}>继续上传</ActionButton>
          <ActionButton className="text-button" type="button" disabled={!!verification}
            onClick={() => void verifyFromHistory(item.id)}>{verification === item.id ? '正在核验…' : '核验已上传文件'}</ActionButton>
        </div>}
          {item.status === 'uploaded' && item.can_download !== false && <ActionButton className="text-button" type="button" disabled={!!download}
            onClick={() => void downloadFromHistory(item.id)}>{download === item.id ? '正在获取下载地址…' : '下载 ZIP'}</ActionButton>}
          {!showOwner && item.status === 'uploaded' && <a className="text-button" href={deviceReleasePath('/devices', item.id, item.model)}>选择设备下发</a>}
          {item.sha256 && <details><summary>SHA-256</summary><code className="software-digest">{item.sha256}</code></details>}</td>
      </tr>)}</tbody></table>
    </div> : !listError && <p className="empty-state">暂无发布包上传记录。</p>}
    {data.total > 0 && <Pagination label="发布包上传历史分页" page={page} pageSize={pageSize} total={data.total} loading={loading}
      onPageChange={setPage} onPageSizeChange={size => { setPageSize(size); setPage(1) }} />}
    {open && <div className="dialog-backdrop"><dialog ref={modal.dialogRef} className="inline-dialog" aria-labelledby="software-upload-title" aria-busy={busy}>
      <div className="dialog-heading"><h3 id="software-upload-title">上传发布包</h3>
        <ActionButton type="button" className="text-button" disabled={busy} aria-label="关闭软件上传窗口" onClick={() => setOpen(false)}>关闭</ActionButton>
      </div>
      <form className="settings-form compact-form" onSubmit={event => void submit(event)}>
        <label>包分类<select value={packageCategory(target.component)} disabled={busy || !!resume} onChange={event => {
          const next = event.target.value as Category
          setTarget({ ...target, component: next === 'app' ? 'camera' : next, platform: next !== 'app' && target.platform === 'android-arm64' ? 'windows-x64' : target.platform })
        }}>{Object.entries(categories).map(([key, title]) => <option key={key} value={key}>{title}</option>)}</select></label>
        <label>设备型号<select value={target.model} autoFocus required disabled={busy || !!resume} onChange={event => setTarget({ ...target, model: event.target.value })}>
          {eligibleModels.map(model => <option key={model.code} value={model.code}>{model.name}</option>)}
        </select></label>
        <label>平台<select value={target.platform} disabled={busy || !!resume} onChange={event => {
          const platform = event.target.value as Target['platform']
          setTarget({ ...target, platform, component: platform === 'android-arm64' ? 'camera' : target.component })
        }}>{Object.entries(platforms).filter(([key]) => key !== 'android-arm64' || packageCategory(target.component) === 'app').map(([key, title]) => <option key={key} value={key}>{title}</option>)}</select></label>
        {packageCategory(target.component) === 'app' && <label>客户端组件<select value={target.component} disabled={busy || !!resume} onChange={event => setTarget({ ...target, component: event.target.value as Component })}>
          {Object.entries(components).filter(([key]) => target.platform !== 'android-arm64' || key === 'camera').map(([key, title]) => <option key={key} value={key}>{title}</option>)}
        </select></label>}
        <label>版本<input required maxLength={80} value={target.version} disabled={busy || !!resume} onChange={event => setTarget({ ...target, version: event.target.value })} /></label>
        {packageCategory(target.component) === 'app' && target.platform !== 'android-arm64' &&
          <label className="field-wide">发布签名（远程升级必填）<input value={publisherSignature}
            maxLength={16384} placeholder="Base64 CMS 签名" disabled={busy || !!resume}
            onChange={event => setPublisherSignature(event.target.value)} /></label>}
        <label className="field-wide">ZIP 文件<input type="file" accept=".zip,application/zip" required disabled={busy}
          aria-describedby="software-upload-limit" onChange={event => setFile(event.target.files?.[0] ?? null)} /></label>
        <p id="software-upload-limit" className="field-wide muted">{resume ? `请选择原文件 ${resume.filename}` : '单包上限 512 MiB'}</p>
        <p className="field-wide" role="status">{phase}</p>
        {progress !== null && <progress className="field-wide" aria-label="软件包上传进度" value={progress} max={100}>{progress}%</progress>}
        {uploadError && <p className="field-wide inline-error" role="alert">{uploadError}</p>}
        <div className="dialog-actions"><ActionButton type="button" className="secondary-button" disabled={busy} onClick={() => setOpen(false)}>取消</ActionButton>
          <ActionButton type="submit" className="primary-button" disabled={busy}>上传 ZIP</ActionButton></div>
      </form>
    </dialog></div>}
  </section>
}
