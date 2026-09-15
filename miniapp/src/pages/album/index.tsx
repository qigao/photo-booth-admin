import { useState } from 'react'
import Taro, { useDidShow, useRouter } from '@tarojs/taro'
import { Button } from '@taroify/core'
import { Image, View } from '@tarojs/components'
import { Album, api, status } from '../../api'
import { ApiError } from '../../http'
import { Shell, go, useAction } from '../../ui'
import { printerSelectionPath } from '../../print-flow'
import { previewBatch } from '../../core'
export default function AlbumPage(){
 const id=useRouter().params.id || '',[album,setAlbum]=useState<Album>(),[photos,setPhotos]=useState<Record<number,string>>({}),[selectionMode,setSelectionMode]=useState<'album'|'photo'>('album'),[selectedPhoto,setSelectedPhoto]=useState<number|null>(null),{busy,error,run}=useAction()
 const loadThumbnails=async(indices:number[])=>{const loaded=await Promise.all(indices.map(async index=>{const result=await api<{url:string}>(`/albums/${encodeURIComponent(id)}/photos/${index}`);if(!/^https:\/\//.test(result.url))throw new Error('照片地址不可用');return [index,result.url] as const}));setPhotos(current=>({...current,...Object.fromEntries(loaded)}))}
 const refresh=async()=>{try{const updated=(await api<{album:Album}>(`/albums/${encodeURIComponent(id)}`)).album;setAlbum(updated);setPhotos({});await loadThumbnails(previewBatch(updated.photoIndices,{},12))}catch(e){if(e instanceof ApiError&&[401,403,404].includes(e.status)){setAlbum(undefined);setPhotos({})}throw e}}
 useDidShow(()=>{void run(refresh)})
 const preview=async(index:number)=>{let url=photos[index];if(!url){const photo=await api<{url:string}>(`/albums/${encodeURIComponent(id)}/photos/${index}`);if(!/^https:\/\//.test(photo.url))throw new Error('照片地址不可用');url=photo.url;setPhotos(current=>({...current,[index]:url}))}const urls=album?.photoIndices.flatMap(photoIndex=>photos[photoIndex]?[photos[photoIndex]]:photoIndex===index?[url]:[])||[url];await Taro.previewImage({current:url,urls})}
 const nextPreviewIndices=album?previewBatch(album.photoIndices,photos,12):[]
 return <Shell title={album?.deviceName || '相册'} subtitle='照片通过临时安全链接打开，请勿分享给他人。' error={error}>
 {album&&<><View className='card'><View className='heading'>相册信息</View><View>{album.availablePhotos} / {album.photoCount} 张照片</View><View>打印：{status(album.printState)}</View><Button variant='outlined' color='primary' block disabled={busy} loading={busy} onClick={()=>run(refresh)}>刷新相册与打印状态</Button>
 {album.ready&&album.mode==='deferred'&&<><View className='print-choice-heading'>打印范围</View><View className='print-choice'><Button variant={selectionMode==='album'?'contained':'outlined'} color='primary' disabled={busy} onClick={()=>{setSelectionMode('album');setSelectedPhoto(null)}}>整本相册</Button><Button variant={selectionMode==='photo'?'contained':'outlined'} color='primary' disabled={busy} onClick={()=>setSelectionMode('photo')}>选择单张</Button></View>{selectionMode==='photo'&&<View className='muted'>{selectedPhoto===null?'请在下方点选一张照片':`已选择第 ${selectedPhoto+1} 张照片`}</View>}<Button variant='outlined' color='primary' block disabled={busy|| (selectionMode==='photo'&&selectedPhoto===null)} onClick={()=>go(printerSelectionPath(id, selectionMode==='photo' ? selectedPhoto ?? undefined : undefined))}>扫描打印机二维码</Button></>}</View>
 <View className='gallery-heading'><View className='heading'>照片</View><View className='muted'>{album.availablePhotos} / {album.photoCount}</View></View><View className='photo-grid gallery-photo-grid'>{album.photoIndices.map(index=><Button variant='text' color='primary' key={index} className={`photo photo-tile ${selectedPhoto===index?'photo-tile-selected':''}`} disabled={busy} onClick={()=>run(()=>selectionMode==='photo' ? (setSelectedPhoto(index), Promise.resolve()) : preview(index))}>{photos[index]?<Image src={photos[index]} mode='aspectFill' className='thumbnail' ariaLabel={`照片 ${index+1}`} />:<View className='thumbnail-placeholder'>照片 {index+1}</View>}{selectionMode==='photo'&&<View className='photo-selection-label'>{selectedPhoto===index?'已选择':'选择'}</View>}</Button>)}</View>{nextPreviewIndices.length>0&&<Button variant='outlined' color='primary' block disabled={busy} loading={busy} onClick={()=>run(()=>loadThumbnails(nextPreviewIndices))}>加载更多照片预览</Button>}{!album.photoIndices.length&&<View className='muted'>照片尚未就绪，请稍后刷新。</View>}</>}
 </Shell>
}
