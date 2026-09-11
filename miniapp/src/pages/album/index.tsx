import { useState } from 'react'
import Taro, { useDidShow, useRouter } from '@tarojs/taro'
import { Button } from '@taroify/core'
import { Image, View } from '@tarojs/components'
import { Album, api, money, requestKey, status } from '../../api'
import { ApiError } from '../../http'
import { confirm } from '../../platform'
import { Shell, go, useAction } from '../../ui'
export default function AlbumPage(){
 const id=useRouter().params.id || '',[album,setAlbum]=useState<Album>(),[notice,setNotice]=useState(''),[photos,setPhotos]=useState<Record<number,string>>({}),{busy,error,run}=useAction()
 const refresh=async()=>{try{const updated=(await api<{album:Album}>(`/albums/${encodeURIComponent(id)}`)).album;setAlbum(updated);setPhotos({})}catch(e){if(e instanceof ApiError&&[401,403,404].includes(e.status)){setAlbum(undefined);setPhotos({})}throw e}}
 useDidShow(()=>{void run(refresh)})
 const preview=async(index:number)=>{const photo=await api<{url:string}>(`/albums/${encodeURIComponent(id)}/photos/${index}`);if(!/^https:\/\//.test(photo.url))throw new Error('照片地址不可用');await Taro.previewImage({current:photo.url,urls:[photo.url]})}
 return <Shell title={album?.deviceName || '相册'} subtitle='照片通过临时安全链接打开，请勿分享给他人。' error={error}>
 {notice&&<View className='notice'>{notice}</View>}{album&&<><View className='card'><View className='heading'>{money(album)}</View><View>付款：{status(album.paymentStatus)}</View><View>打印：{status(album.printState)} · {album.copies} 份</View><Button variant='outlined' color='primary' block disabled={busy} loading={busy} onClick={()=>run(refresh)}>刷新付款与打印状态</Button>
 {!album.paid&&<><View className='muted'>当前为模拟支付，不会扣款。结果以服务端确认为准。</View><Button color='primary' block disabled={busy || album.paymentStatus==='pending'} onClick={()=>run(async()=>{if(!await confirm('确认模拟付款',`订单金额 ${money(album)}。此操作不会真实扣款。`))return;let result=await api<{status:string}>(`/albums/${encodeURIComponent(id)}/payment`,'POST',{requestKey:requestKey(`payment.${id}`)});if(['failed','expired'].includes(result.status)&&await confirm('重新提交模拟付款','服务端确认此前请求失败或过期。是否重新提交？'))result=await api<{status:string}>(`/albums/${encodeURIComponent(id)}/payment`,'POST',{requestKey:requestKey(`payment.${id}`,true)});setNotice(`付款请求：${status(result.status)}。请刷新查看最终结果。`);await refresh()})}>确认模拟付款</Button></>}
 {album.mode==='deferred'&&<Button variant='outlined' color='primary' block disabled={busy || !album.ready} onClick={()=>go('/pages/scan/index')}>扫描打印机二维码</Button>}</View>
 <View className='heading'>照片 · {album.availablePhotos} / {album.photoCount}</View><Button variant='outlined' color='primary' block disabled={busy} onClick={()=>run(async()=>{for(const index of album.photoIndices.slice(0,12)){const result=await api<{url:string}>(`/albums/${encodeURIComponent(id)}/photos/${index}`);if(!/^https:\/\//.test(result.url))throw new Error('照片地址不可用');setPhotos(current=>({...current,[index]:result.url}))}})}>加载前 12 张照片预览</Button><View className='photo-grid'>{album.photoIndices.map(index=><Button variant='outlined' color='primary' key={index} className='photo' disabled={busy} onClick={()=>run(()=>preview(index))}>{photos[index]&&<Image src={photos[index]} mode='aspectFill' className='thumbnail' ariaLabel={`照片 ${index+1}`} />}查看照片 {index+1}</Button>)}</View>{!album.photoIndices.length&&<View className='muted'>照片尚未就绪，请稍后刷新。</View>}</>}
 </Shell>
}
