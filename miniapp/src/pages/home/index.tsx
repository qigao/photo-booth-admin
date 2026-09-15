import { useState } from 'react'
import { useDidShow } from '@tarojs/taro'
import { Button } from '@taroify/core'
import { Image, Text, View } from '@tarojs/components'
import { Album, api, login, logout, origin, token } from '../../api'
import { ApiError } from '../../http'
import { Shell, go, useAction } from '../../ui'
import { takeLaunch } from '../../launch'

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
  useDidShow(() => { void run(async () => { const pending = takeLaunch(origin); if (pending?.kind === 'claim') { if (!token()) await login(); const claimed = await api<{ orderId: string }>('/claims', 'POST', { token: pending.token }); await refresh(); if (claimed.orderId) { go(`/pages/album/index?id=${encodeURIComponent(claimed.orderId)}`); return } } await refresh() }) })
  return <Shell title='相册' subtitle='查看已关联的远程照片，并按相册发起打印。' error={error} showHomeAction={false}>
    {!signed || !token() ? <View className='card'><View className='heading'>登录后查看相册</View><Text className='muted'>支付完成后，请从关联地址进入小程序，并使用支付时的同一微信/支付宝账号登录。小程序只读取已授权相册中的远程照片。</Text><Button color='primary' block loading={busy} disabled={busy} onClick={() => run(async () => { await login(); await refresh() })}>登录并查看相册</Button></View> : <>
      <View className='section gallery-toolbar'><View className='heading'>我的相册</View><Button variant='text' color='primary' disabled={busy} loading={busy} onClick={() => run(refresh)}>刷新</Button></View>
      {signed && !loaded && <View className='card'><View className='heading'>正在加载相册</View><Text className='muted'>正在查找关联相册和远程照片，请稍候。</Text></View>}
      {signed && loaded && !albums.length && <View className='card'><View className='empty-album-preview'><View className='empty-album-preview-cover'><View className='empty-album-preview-badge'>相册</View></View><View className='empty-album-preview-title'>我的相册</View><View className='empty-album-preview-state'>尚未找到关联照片</View></View><View className='heading'>暂无相册</View><Text className='muted'>当前账号没有可查看的关联相册。请从支付完成后收到的关联地址进入小程序；如果已经打开关联地址，请确认使用的是支付时的同一微信/支付宝账号。</Text><Button variant='outlined' color='primary' block disabled={busy} onClick={() => run(refresh)}>重新查找相册</Button></View>}
      <View className='album-grid'>{albums.map(album => <Button variant='text' color='primary' className='album-tile' key={album.orderId} onClick={() => go(`/pages/album/index?id=${encodeURIComponent(album.orderId)}`)}><View className='album-cover'>{covers[album.orderId] ? <Image src={covers[album.orderId]} mode='aspectFill' className='album-cover-image' ariaLabel={`${album.deviceName} 封面`} /> : <View className='album-cover-placeholder'>相册</View>}</View><View className='album-tile-title'>{album.deviceName}</View><View className='album-tile-meta'>{album.availablePhotos} 张照片</View></Button>)}</View>
      <Button variant='text' color='primary' block disabled={busy} onClick={() => run(async () => { await logout(); setSigned(false); setAlbums([]); setCovers({}); setLoaded(false) })}>退出登录</Button>
    </>}
  </Shell>
}
