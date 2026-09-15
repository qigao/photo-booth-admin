import { useState } from 'react'
import { useDidShow } from '@tarojs/taro'
import { Button, Tag } from '@taroify/core'
import { Image, Text, View } from '@tarojs/components'
import { Album, api, login, logout, money, token } from '../../api'
import { ApiError } from '../../http'
import { Shell, go, useAction } from '../../ui'
import { destinationAfterLogin } from '../../core'

export default function Home() {
  const [albums, setAlbums] = useState<Album[]>([])
  const [covers, setCovers] = useState<Record<string, string>>({})
  const [signed, setSigned] = useState(false)
  const [loaded, setLoaded] = useState(false)
  const { busy, error, run } = useAction()
  const refresh = async (): Promise<Album[]> => {
    setSigned(!!token())
    if (!token()) { setAlbums([]); setCovers({}); setLoaded(false); return [] }
    try {
      const data = await api<{ albums?: Album[] }>('/albums')
      // Keep the gallery renderable when an older backend returns a missing or
      // null collection instead of the current empty array contract.
      const nextAlbums = Array.isArray(data.albums) ? data.albums : []
      setAlbums(nextAlbums)
      setLoaded(true)
      const coverEntries = await Promise.all(nextAlbums.map(async album => {
        const indices = Array.isArray(album.photoIndices) ? album.photoIndices : []
        const index = indices[0]
        if (index === undefined || covers[album.orderId]) return null
        try {
          const photo = await api<{ url: string }>(`/albums/${encodeURIComponent(album.orderId)}/photos/${index}`)
          return /^https:\/\//.test(photo.url) ? [album.orderId, photo.url] as const : null
        } catch { return null }
      }))
      const nextCovers = Object.fromEntries(coverEntries.filter((entry): entry is readonly [string, string] => entry !== null))
      if (Object.keys(nextCovers).length) setCovers(current => ({ ...current, ...nextCovers }))
      return nextAlbums
    } catch (e) {
      if (e instanceof ApiError && [401, 403].includes(e.status)) { setAlbums([]); setCovers({}); setLoaded(false) }
      throw e
    }
  }
  useDidShow(() => { void run(refresh) })
  return <Shell title='相册' subtitle='已付款的照片会自动归入你的相册。' error={error} showHomeAction={false}>
    {!signed || !token() ? <View className='card'><View className='heading'>支付后自动找回相册</View><Text className='muted'>设备支付回调会验证付款账号并绑定订单。请使用支付时的同一平台账号授权，登录后即可查看照片。</Text><Button color='primary' block loading={busy} disabled={busy} onClick={() => run(async () => { await login(); const restored = await refresh(); const destination = destinationAfterLogin(restored); if (destination) go(destination) })}>授权关联并进入相册</Button></View> : <>
      <View className='section gallery-toolbar'><View className='heading'>我的相册</View><Button variant='text' color='primary' disabled={busy} loading={busy} onClick={() => run(refresh)}>刷新</Button></View>
      {signed && !loaded && <View className='card'><View className='heading'>正在加载相册</View><Text className='muted'>正在查找已付款订单和照片，请稍候。</Text></View>}
      {signed && loaded && !albums.length && <View className='card'><View className='empty-album-preview'><View className='empty-album-preview-cover'><View className='empty-album-preview-badge'>相册</View></View><View className='empty-album-preview-title'>我的相册</View><View className='empty-album-preview-state'>等待已付款照片</View></View><View className='heading'>暂无已付款相册</View><Text className='muted'>请确认已在设备完成支付，并使用支付时的同一微信/支付宝账号登录。若刚完成支付，请稍后刷新。</Text><Button variant='outlined' color='primary' block disabled={busy} onClick={() => run(async () => { await logout(); setSigned(false); setAlbums([]); setCovers({}); setLoaded(false); await login(); await refresh() })}>重新授权并查找照片</Button></View>}
      <View className='album-grid'>{albums.map(album => <Button variant='text' color='primary' className='album-tile' key={album.orderId} onClick={() => go(`/pages/album/index?id=${encodeURIComponent(album.orderId)}`)}><View className='album-cover'>{covers[album.orderId] ? <Image src={covers[album.orderId]} mode='aspectFill' className='album-cover-image' ariaLabel={`${album.deviceName} 封面`} /> : <View className='album-cover-placeholder'>相册</View>}</View><View className='album-tile-title'>{album.deviceName}</View><View className='album-tile-meta'>{album.availablePhotos} 张照片 · {money(album)}</View><Tag color={album.paid ? 'success' : 'warning'} shape='rounded'>{album.paid ? '已付款' : '待付款'}</Tag></Button>)}</View>
      <Button variant='text' color='primary' block disabled={busy} onClick={() => run(async () => { await logout(); setSigned(false); setAlbums([]); setCovers({}); setLoaded(false) })}>退出登录</Button>
    </>}
  </Shell>
}
