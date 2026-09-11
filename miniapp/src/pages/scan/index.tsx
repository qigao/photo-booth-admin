import { useState } from 'react'
import { useRouter } from '@tarojs/taro'
import { Button } from '@taroify/core'
import { Input, Label, View } from '@tarojs/components'
import { Album, api, origin, requestKey } from '../../api'
import { Scan, parseScan } from '../../core'
import { confirm, scanCode } from '../../platform'
import { Shell, go, useAction } from '../../ui'
type Printer = {name:string;locationName:string}
export default function ScanPage(){
 const params=useRouter().params,[input,setInput]=useState(params.kind&&params.token?`/customer/${params.kind}/${params.token}`:''),[scan,setScan]=useState<Scan>(),[printer,setPrinter]=useState<Printer>(),[albums,setAlbums]=useState<Album[]>([]),[notice,setNotice]=useState(''),{busy,error,run}=useAction()
 const inspect=async(value:string)=>{setScan(undefined);setPrinter(undefined);setAlbums([]);const parsed=parseScan(value,origin);setScan(parsed);setPrinter(undefined);setAlbums([]);setNotice('');if(parsed.kind==='printer'){const found=await api<{printer:Printer}>(`/printers/${encodeURIComponent(parsed.token)}`);setPrinter(found.printer);setAlbums((await api<{albums:Album[]}>(`/albums?printerToken=${encodeURIComponent(parsed.token)}`)).albums)}}
 return <Shell title='扫码领取与打印' subtitle='先识别二维码，再核对并确认操作。' error={error}>
 <View className='card'><Button color='primary' block disabled={busy} loading={busy} onClick={()=>run(async()=>{const result=await scanCode();setInput(result);await inspect(result)})}>打开扫一扫</Button><Label for='scan-value'>或粘贴相册 / 打印机链接</Label><Input id='scan-value' value={input} onInput={e=>{setInput(e.detail.value);setScan(undefined);setPrinter(undefined)}} placeholder='https://…/customer/…' /><Button variant='outlined' color='primary' block disabled={busy} onClick={()=>run(()=>inspect(input))}>识别链接</Button></View>
 {notice&&<View className='notice'>{notice}</View>}
 {scan?.kind==='claim'&&<View className='card'><View className='heading'>确认领取相册</View><View>领取后，相册将关联到当前登录账户。请确认这是你本人的照片。</View><Button color='primary' block disabled={busy} onClick={()=>run(async()=>{if(!await confirm('领取到当前账户','请确认二维码属于你本人。领取后可在我的相册查看照片。'))return;const result=await api<{orderId:string}>('/claims','POST',{token:scan.token});setScan(undefined);await go(`/pages/album/index?id=${encodeURIComponent(result.orderId)}`)})}>确认领取</Button></View>}
 {scan?.kind==='link'&&<Button variant='outlined' color='primary' block onClick={()=>go(`/pages/link/index?token=${encodeURIComponent(scan.token)}`)}>前往账户关联确认</Button>}
 {scan?.kind==='printer'&&printer&&<View className='card'><View className='heading'>{printer.name}</View><View className='muted'>{printer.locationName}</View><View>选择已付款且照片齐全的相册：</View>{albums.filter(a=>a.ready&&a.mode==='deferred').map(a=><Button variant='outlined' color='primary' block key={a.orderId} disabled={busy} onClick={()=>run(async()=>{if(!await confirm('确认打印',`将「${a.deviceName}」的 ${a.photoCount} 张照片、${a.copies} 份发送到「${printer.name}」（${printer.locationName}）。`))return;const result=await api<{attemptId:string;state:string}>(`/printers/${encodeURIComponent(scan.token)}/print`,'POST',{orderId:a.orderId,requestKey:requestKey(`print.${a.orderId}.${scan.token}`)});setNotice(`打印请求已提交（${result.state}）。请在相册刷新最终状态。`);setAlbums([])})}>打印「{a.deviceName}」· {a.copies} 份</Button>)}{!albums.some(a=>a.ready&&a.mode==='deferred')&&<View className='muted'>暂无可打印相册。请先在相册确认付款、照片及打印状态。</View>}</View>}
 </Shell>
}
