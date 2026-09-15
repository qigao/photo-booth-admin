import { useState } from 'react'
import { useDidShow } from '@tarojs/taro'
import { Button, Tag } from '@taroify/core'
import { Text, View } from '@tarojs/components'
import { Album, api, login, logout, money, token } from '../../api'
import { ApiError } from '../../http'
import { Shell, go, useAction } from '../../ui'

export default function Home() {
  const [albums, setAlbums] = useState<Album[]>([])
  const [signed, setSigned] = useState(false)
  const [loaded, setLoaded] = useState(false)
  const { busy, error, run } = useAction()
  const refresh = async () => {
    setSigned(!!token())
    if (!token()) { setAlbums([]); setLoaded(false); return }
    try {
      const data = await api<{ albums: Album[] }>('/albums')
      setAlbums(data.albums)
      setLoaded(true)
    } catch (e) {
      if (e instanceof ApiError && [401, 403].includes(e.status)) { setAlbums([]); setLoaded(false) }
      throw e
    }
  }
  useDidShow(() => { void run(refresh) })
  return <Shell title='留住这一刻' subtitle='登录后查看已付款相册，再选择打印机完成打印。' error={error} showHomeAction={false}>
    {!signed || !token() ? <View className='card'><View className='heading'>你的照片，随时回来看看</View><Text className='muted'>使用当前平台账户登录，付款后照片会自动归入相册。</Text><Button color='primary' block loading={busy} disabled={busy} onClick={() => run(async () => { await login(); await refresh() })}>授权登录</Button></View> : <>
      <View className='actions'><Button variant='outlined' color='primary' block onClick={() => go('/pages/link/index')}>关联另一平台账户</Button></View>
      <View className='section'><View className='heading'>我的相册</View><Button variant='outlined' color='primary' block disabled={busy} loading={busy} onClick={() => run(refresh)}>刷新相册</Button></View>
      {loaded && !albums.length && <View className='card muted'>已付款照片会自动出现在这里。</View>}
      {albums.map(album => <View className='card' key={album.orderId}><View className='heading'>{album.deviceName}</View><View className='muted'>{album.availablePhotos} 张照片 · {money(album)}</View><Tag color={album.paid ? 'success' : 'warning'} shape='rounded'>{album.paid ? '已付款' : '待付款'}</Tag><Button variant='outlined' color='primary' block onClick={() => go(`/pages/album/index?id=${encodeURIComponent(album.orderId)}`)}>查看照片</Button></View>)}
      <Button variant='text' color='primary' block disabled={busy} onClick={() => run(async () => { await logout(); setSigned(false); setAlbums([]); setLoaded(false) })}>退出登录</Button>
    </>}
  </Shell>
}
