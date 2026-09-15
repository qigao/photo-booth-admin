import { useState } from 'react'
import { useDidShow, useRouter } from '@tarojs/taro'
import { Button } from '@taroify/core'
import { Input, Label, View } from '@tarojs/components'
import { Album, api, origin, requestKey, status } from '../../api'
import { confirm, scanCode } from '../../platform'
import { Shell, useAction } from '../../ui'
import { parsePrinterSelection, printSummary } from '../../print-flow'

type Printer = { name: string; locationName: string; token?: string }

export default function ScanPage() {
  const orderID = useRouter().params.orderId || ''
  const [input, setInput] = useState('')
  const [album, setAlbum] = useState<Album>()
  const [printer, setPrinter] = useState<Printer>()
  const [notice, setNotice] = useState('')
  const { busy, error, run } = useAction()
  const load = async () => {
    if (!orderID) throw new Error('请从已付款相册进入打印机选择')
    const result = await api<{ album: Album }>(`/albums/${encodeURIComponent(orderID)}`)
    if (!result.album.paid || !result.album.ready || result.album.mode !== 'deferred') throw new Error('该相册尚未准备好打印')
    setAlbum(result.album)
  }
  useDidShow(() => { void run(load) })
  const inspect = async (value: string) => {
    if (!album) throw new Error('相册尚未加载')
    const parsed = parsePrinterSelection(value, origin)
    const found = await api<{ printer: Printer }>(`/printers/${encodeURIComponent(parsed.token)}`)
    setPrinter({ ...found.printer, token: parsed.token })
    setNotice('')
  }
  const submit = async () => {
    if (!album || !printer?.token) throw new Error('请先选择打印机')
    if (!await confirm('确认打印', printSummary(album, printer))) return
    const result = await api<{ attemptId: string; state: string }>(`/printers/${encodeURIComponent(printer.token)}/print`, 'POST', { orderId: orderID, requestKey: requestKey(`print.${orderID}.${printer.token}`) })
    setNotice(`打印请求已提交（${result.state}）。请在相册刷新最终状态。`)
  }
  return <Shell title='扫码选择打印机' subtitle='已付款相册只需扫码选择打印机，照片数量与份数不可在此修改。' error={error}>
    <View className='card'><Button color='primary' block disabled={busy || !album} loading={busy} onClick={() => run(async () => { const result = await scanCode(); setInput(result); await inspect(result) })}>打开扫一扫</Button><Label for='scan-value'>或粘贴打印机链接</Label><Input id='scan-value' value={input} onInput={e => { setInput(e.detail.value); setPrinter(undefined) }} placeholder='https://…/customer/printer/…' /><Button variant='outlined' color='primary' block disabled={busy || !album} onClick={() => run(() => inspect(input))}>识别打印机</Button></View>
    {notice && <View className='notice'>{notice}</View>}
    {album && <View className='card'><View className='heading'>{album.deviceName}</View><View className='muted'>{album.availablePhotos} 张照片 · {album.copies} 份</View><View>付款：{album.paid ? '已付款' : '尚未确认'} · 打印：{status(album.printState)}</View>{printer && <><View className='heading'>{printer.name}</View><View className='muted'>{printer.locationName}</View><Button color='primary' block disabled={busy} onClick={() => run(submit)}>确认发送打印</Button></>}</View>}
  </Shell>
}
