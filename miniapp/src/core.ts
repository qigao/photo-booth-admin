export type Provider = 'wechat' | 'alipay'
export function providerFor(platform: string): Provider {
 if (platform === 'weapp') return 'wechat'
 if (platform === 'alipay') return 'alipay'
 throw new Error('请在微信或支付宝小程序中打开')
}
export type Scan = { kind: 'claim' | 'printer'; token: string; operatorId?: string; printerId?: string }
const tokenPattern = /^[A-Za-z0-9_-]{16,256}$/
export function parseScan(input: string, origin: string): Scan {
 const value = input.trim()
	const field = /^frame:\/\/printer\?([^#]+)$/i.exec(value)
	if (field) {
		const params: Record<string, string> = {}
		for (const pair of field[1].split('&')) { const [key, raw] = pair.split('='); if (key && raw) { try { params[key] = decodeURIComponent(raw) } catch { throw new Error('打印机二维码格式错误') } } }
		const operatorId = params.operator_id || params.tenant_id
		const printerId = params.printer_id || params.device_id
		if (!operatorId || !printerId) throw new Error('打印机二维码缺少运营商或设备标识')
		return { kind: 'printer', token: `field:${printerId}`, operatorId, printerId }
	}
 // Parse without depending on URL (not provided by every mini-program runtime).
 let path = value
 if (/^https:\/\//i.test(value)) {
  const match = /^(https:\/\/[^/?#]+)(\/[^?#]*)$/i.exec(value)
  if (!match || match[1].toLowerCase() !== origin.replace(/\/$/, '').toLowerCase()) throw new Error('二维码不是本服务的安全链接')
  path = match[2]
 }
 const match = /^\/customer\/(claim|printer)\/([A-Za-z0-9_-]{16,256})$/.exec(path)
 if (!match) throw new Error('请扫描本服务的相册码或打印机码')
 return { kind: match[1] as Scan['kind'], token: match[2] }
}
export function launchScan(query: Record<string, unknown>, origin: string): Scan | null {
 const raw = query.q || query.qrCode || query.scene
 if (typeof raw === 'string') {
  let decoded: string
  try { decoded = decodeURIComponent(raw) } catch { throw new Error('启动二维码格式错误') }
  return parseScan(decoded, origin)
 }
 if (typeof query.kind === 'string' && typeof query.token === 'string') return parseScan(`/customer/${query.kind}/${query.token}`, origin)
 return null
}
export function sessionAfterStatus(token: string, status: number): string { return status === 401 ? '' : token }
export function validOrigin(origin: string): boolean { return /^https:\/\/[a-z0-9.-]+(?::[0-9]+)?$/i.test(origin) }

/** Return a direct album destination when login unambiguously restored one album. */
export function destinationAfterLogin(albums: Array<{ orderId: string; paid?: boolean }>): string | null {
 const paid = albums.filter(album => album.paid !== false && typeof album.orderId === 'string' && album.orderId.length > 0)
 return paid.length === 1 ? `/pages/album/index?id=${encodeURIComponent(paid[0].orderId)}` : null
}

export function previewBatch(indices: number[], loaded: Record<number, string>, size: number): number[] {
 return size > 0 ? indices.filter(index => !loaded[index]).slice(0, size) : []
}

export function commitLogin(startingToken:string, incoming:unknown, read:()=>string, write:(token:string)=>void) {
 if(read()!==startingToken)throw new Error('登录账户已变化，请重新打开页面')
 if(typeof incoming!=='string'||!tokenPattern.test(incoming))throw new Error('登录响应无效，请联系运营方')
 write(incoming)
}
