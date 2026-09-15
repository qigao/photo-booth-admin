import { useState } from 'react'
import { useDidShow } from '@tarojs/taro'
import { Button, Tag } from '@taroify/core'
import { Text, View } from '@tarojs/components'
import { Album, api, login, logout, money, token } from '../../api'
import { ApiError } from '../../http'
import { Shell, go, useAction } from '../../ui'
import { destinationAfterLogin } from '../../core'

export default function Home() {
  const [albums, setAlbums] = useState<Album[]>([])
  const [signed, setSigned] = useState(false)
  const [loaded, setLoaded] = useState(false)
  const { busy, error, run } = useAction()
  const refresh = async (): Promise<Album[]> => {
    setSigned(!!token())
    if (!token()) { setAlbums([]); setLoaded(false); return [] }
    try {
      const data = await api<{ albums: Album[] }>('/albums')
      setAlbums(data.albums)
      setLoaded(true)
      return data.albums
    } catch (e) {
      if (e instanceof ApiError && [401, 403].includes(e.status)) { setAlbums([]); setLoaded(false) }
      throw e
    }
  }
  useDidShow(() => { void run(refresh) })
  return <Shell title='留住这一刻' subtitle='先在设备完成支付，再用同一微信/支付宝账号登录。' error={error} showHomeAction={false}>
    {!signed || !token() ? <View className='card'><View className='heading'>支付后自动找回相册</View><Text className='muted'>设备支付回调会验证付款账号并绑定订单。请使用支付时的同一平台账号授权，登录后即可查看照片。</Text><Button color='primary' block loading={busy} disabled={busy} onClick={() => run(async () => { await login(); const restored = await refresh(); const destination = destinationAfterLogin(restored); if (destination) go(destination) })}>授权关联并进入相册</Button></View> : <>
      <View className='section'><View className='heading'>我的相册</View><Button variant='outlined' color='primary' block disabled={busy} loading={busy} onClick={() => run(refresh)}>刷新相册</Button></View>
      {loaded && !albums.length && <View className='card'><View className='heading'>暂无已付款相册</View><Text className='muted'>请确认已在设备完成支付，并使用支付时的同一微信/支付宝账号登录。若刚完成支付，请稍后刷新。</Text><Button variant='outlined' color='primary' block disabled={busy} onClick={() => run(async () => { await logout(); setSigned(false); setAlbums([]); setLoaded(false); await login(); await refresh() })}>重新授权并查找照片</Button></View>}
      {albums.map(album => <View className='card' key={album.orderId}><View className='heading'>{album.deviceName}</View><View className='muted'>{album.availablePhotos} 张照片 · {money(album)}</View><Tag color={album.paid ? 'success' : 'warning'} shape='rounded'>{album.paid ? '已付款' : '待付款'}</Tag><Button variant='outlined' color='primary' block onClick={() => go(`/pages/album/index?id=${encodeURIComponent(album.orderId)}`)}>查看照片</Button></View>)}
      <Button variant='text' color='primary' block disabled={busy} onClick={() => run(async () => { await logout(); setSigned(false); setAlbums([]); setLoaded(false) })}>退出登录</Button>
    </>}
  </Shell>
}
