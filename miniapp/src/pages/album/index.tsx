import { useState } from 'react'
import Taro, { useDidShow, useRouter } from '@tarojs/taro'
import { Button } from '@taroify/core'
import { Image, View } from '@tarojs/components'
import { Album, api, money, status } from '../../api'
import { ApiError } from '../../http'
import { Shell, go, useAction } from '../../ui'
import { printerSelectionPath } from '../../print-flow'
import { previewBatch } from '../../core'
export default function AlbumPage(){
 const id=useRouter().params.id || '',[album,setAlbum]=useState<Album>(),[notice,setNotice]=useState(''),[photos,setPhotos]=useState<Record<number,string>>({}),{busy,error,run}=useAction()
 const loadThumbnails=async(indices:number[])=>{const loaded=await Promise.all(indices.map(async index=>{const result=await api<{url:string}>(`/albums/${encodeURIComponent(id)}/photos/${index}`);if(!/^https:\/\//.test(result.url))throw new Error('照片地址不可用');return [index,result.url] as const}));setPhotos(current=>({...current,...Object.fromEntries(loaded)}))}
 const refresh=async()=>{try{const updated=(await api<{album:Album}>(`/albums/${encodeURIComponent(id)}`)).album;setAlbum(updated);setPhotos({});await loadThumbnails(previewBatch(updated.photoIndices,{},12))}catch(e){if(e instanceof ApiError&&[401,403,404].includes(e.status)){setAlbum(undefined);setPhotos({})}throw e}}
 useDidShow(()=>{void run(refresh)})
 const preview=async(index:number)=>{let url=photos[index];if(!url){const photo=await api<{url:string}>(`/albums/${encodeURIComponent(id)}/photos/${index}`);if(!/^https:\/\//.test(photo.url))throw new Error('照片地址不可用');url=photo.url;setPhotos(current=>({...current,[index]:url}))}const urls=album?.photoIndices.flatMap(photoIndex=>photos[photoIndex]?[photos[photoIndex]]:photoIndex===index?[url]:[])||[url];await Taro.previewImage({current:url,urls})}
 const nextPreviewIndices=album?previewBatch(album.photoIndices,photos,12):[]
 return <Shell title={album?.deviceName || '相册'} subtitle='照片通过临时安全链接打开，请勿分享给他人。' error={error}>
 {notice&&<View className='notice'>{notice}</View>}{album&&<><View className='card'><View className='heading'>{money(album)}</View><View>付款：{status(album.paymentStatus)}</View><View>打印：{status(album.printState)} · {album.copies} 份</View><Button variant='outlined' color='primary' block disabled={busy} loading={busy} onClick={()=>run(refresh)}>刷新付款与打印状态</Button>
 {album.paid&&album.ready&&album.mode==='deferred'&&<Button variant='outlined' color='primary' block disabled={busy} onClick={()=>go(printerSelectionPath(id))}>扫描打印机二维码</Button>}</View>
 <View className='gallery-heading'><View className='heading'>照片</View><View className='muted'>{album.availablePhotos} / {album.photoCount}</View></View><View className='photo-grid gallery-photo-grid'>{album.photoIndices.map(index=><Button variant='text' color='primary' key={index} className='photo photo-tile' disabled={busy} onClick={()=>run(()=>preview(index))}>{photos[index]?<Image src={photos[index]} mode='aspectFill' className='thumbnail' ariaLabel={`照片 ${index+1}`} />:<View className='thumbnail-placeholder'>照片 {index+1}</View>}</Button>)}</View>{nextPreviewIndices.length>0&&<Button variant='outlined' color='primary' block disabled={busy} loading={busy} onClick={()=>run(()=>loadThumbnails(nextPreviewIndices))}>加载更多照片预览</Button>}{!album.photoIndices.length&&<View className='muted'>照片尚未就绪，请稍后刷新。</View>}</>}
 </Shell>
}
