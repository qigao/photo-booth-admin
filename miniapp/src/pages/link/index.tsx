import { useState } from 'react'
import Taro, { useRouter } from '@tarojs/taro'
import { Button } from '@taroify/core'
import { Input, Label, Text, View } from '@tarojs/components'
import { api, origin, status } from '../../api'
import { parseScan } from '../../core'
import { confirm, scanCode } from '../../platform'
import { Shell, useAction } from '../../ui'
type Link = {id:string;token?:string;status?:string;expiresAt:number;otherProviders?:string[]}
export default function LinkPage(){
 const [link,setLink]=useState<Link>(),[input,setInput]=useState(useRouter().params.token||''),[notice,setNotice]=useState(''),{busy,error,run}=useAction()
 const join=async()=>{const parsed=parseScan(input,origin,true);if(parsed.kind!=='link')throw new Error('请填写账户关联码');if(!await confirm('验证当前账户','只关联你本人持有的两个账户。另一账户需要再次确认合并；关联后当前账户可能需要重新登录。'))return;await api('/links/join','POST',{token:parsed.token});setNotice('当前账户已验证。请回到发起关联的账户刷新，并完成最终确认。');setInput('')}
 return <Shell title='关联另一平台账户' subtitle='微信与支付宝账户默认独立。只有你确认的两个账户才会合并相册。' error={error}>
 {notice&&<View className='notice'>{notice}</View>}
 <View className='card'><View className='heading'>1. 在此账户发起</View><View className='muted'>生成短期关联码，交给你自己的另一平台账户。不要发送给他人。</View><Button variant='outlined' color='primary' block disabled={busy || (!!link && !['expired','cancelled','confirmed'].includes(link.status||''))} onClick={()=>run(async()=>{if(await confirm('发起账户关联','请准备在另一平台登录你本人的账户。'))setLink(await api<Link>('/links','POST'))})}>生成关联码</Button>
 {link&&<><Text selectable className='code'>{link.token}</Text><View className='muted'>有效期至 {new Date(link.expiresAt).toLocaleString()}</View>{link.token&&<Button variant='outlined' color='primary' block onClick={()=>Taro.setClipboardData({data:link.token!})}>复制关联码</Button>}<Button variant='outlined' color='primary' block disabled={busy} onClick={()=>run(async()=>{const updated=await api<Link>(`/links/${encodeURIComponent(link.id)}`);setLink({...updated,token:link.token})})}>刷新验证状态</Button><View>状态：{status(link.status||'open')}</View><View>已验证平台：{link.otherProviders?.join('、')||'等待另一账户'}</View>{link.status==='joined'&&<Button color='primary' block disabled={busy} onClick={()=>run(async()=>{if(!await confirm('最终确认合并账户','确认两个账户都属于你本人。合并将保留相册与订单，另一账户现有登录会失效。'))return;const result=await api<{status:string}>(`/links/${encodeURIComponent(link.id)}/confirm`,'POST');setLink({...link,status:result.status,token:undefined});setNotice('账户关联已确认，请返回首页刷新相册。')})}>我确认两个账户都属于我，合并相册</Button>}</>}
 </View><View className='card'><View className='heading'>2. 在另一账户验证</View><Label for='link-code'>关联码或关联链接</Label><Input id='link-code' value={input} onInput={e=>setInput(e.detail.value)} placeholder='粘贴本人另一账户生成的关联码' /><Button variant='outlined' color='primary' block disabled={busy} onClick={()=>run(async()=>setInput(await scanCode()))}>扫描关联码</Button><Button color='primary' block disabled={busy} onClick={()=>run(join)}>确认并验证当前账户</Button></View>
 </Shell>
}
