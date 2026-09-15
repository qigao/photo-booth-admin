import { Album } from './api'
import { parseScan } from './core'

export function printerSelectionPath(orderID: string): string {
  const value = orderID.trim()
  if (!value) throw new Error('订单编号不可为空')
  return `/pages/scan/index?orderId=${encodeURIComponent(value)}`
}

export function parsePrinterSelection(value: string, origin: string): { kind: 'printer'; token: string } {
  const parsed = parseScan(value, origin)
  if (parsed.kind !== 'printer') throw new Error('请扫描打印机二维码')
  return { kind: 'printer', token: parsed.token }
}

export function printSummary(album: Album, printer: { name: string; locationName: string }): string {
  return `将「${album.deviceName}」的 ${album.availablePhotos} 张照片、${album.copies} 份发送到「${printer.name}」（${printer.locationName}）。`
}
