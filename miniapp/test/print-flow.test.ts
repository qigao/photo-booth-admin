import { test } from 'node:test'
import assert from 'node:assert/strict'
import { parsePrinterSelection, printSummary, printerSelectionPath } from '../src/print-flow'

const origin = 'https://photos.example.com'
const token = 'abcDEF0123456789_-'
const album = { deviceName: '设备 A', availablePhotos: 3, copies: 2 } as any

test('printer selection path encodes the order ID', () => {
  assert.equal(printerSelectionPath('order/a?b'), '/pages/scan/index?orderId=order%2Fa%3Fb')
  assert.equal(printerSelectionPath('order-1', 3), '/pages/scan/index?orderId=order-1&photoIndex=3')
  assert.throws(() => printerSelectionPath('   '), /订单编号不可为空/)
})

test('printer selection accepts HTTPS and relative printer QR values only', () => {
  assert.deepEqual(parsePrinterSelection(`${origin}/customer/printer/${token}`, origin), { kind: 'printer', token })
  assert.deepEqual(parsePrinterSelection(`/customer/printer/${token}`, origin), { kind: 'printer', token })
  assert.throws(() => parsePrinterSelection(`${origin}/customer/claim/${token}`, origin), /打印机二维码/)
  assert.throws(() => parsePrinterSelection(`${origin}/customer/link/${token}`, origin), /本服务|打印机二维码/)
})

test('print summary contains printer, photo total, and copy count', () => {
  const text = printSummary(album, { name: '打印机 1', locationName: '南门' })
  assert.match(text, /打印机 1/)
  assert.match(text, /南门/)
  assert.match(text, /3 张照片/)
  assert.match(text, /2 份/)
  assert.match(printSummary(album, { name: '打印机 1', locationName: '南门' }, 1), /第 2 张照片/)
})
