import { Album } from './api'
import { parseScan } from './core'

export function printerSelectionPath(orderID: string, photoIndex?: number): string {
  const value = orderID.trim()
  if (!value) throw new Error('订单编号不可为空')
  const suffix = Number.isInteger(photoIndex) && (photoIndex as number) >= 0 ? `&photoIndex=${photoIndex}` : ''
  return `/pages/scan/index?orderId=${encodeURIComponent(value)}${suffix}`
}

export function parsePrinterSelection(value: string, origin: string): { kind: 'printer'; token: string; operatorId?: string; printerId?: string } {
 const parsed = parseScan(value, origin)
 if (parsed.kind !== 'printer') throw new Error('请扫描打印机二维码')
 return parsed.printerId
  ? { kind: 'printer', token: parsed.token, operatorId: parsed.operatorId, printerId: parsed.printerId }
  : { kind: 'printer', token: parsed.token }
}

export function printSummary(album: Album, printer: { name: string; locationName: string }, photoIndex?: number): string {
  const selection = Number.isInteger(photoIndex) && (photoIndex as number) >= 0
    ? `第 ${(photoIndex as number) + 1} 张照片`
    : `${album.availablePhotos} 张照片`
  return `将「${album.deviceName}」的 ${selection}、${album.copies} 份发送到「${printer.name}」（${printer.locationName}）。`
}
