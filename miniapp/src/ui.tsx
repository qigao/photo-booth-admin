import { useRef, useState } from 'react'
import Taro from '@tarojs/taro'
import { Button, Text, View } from '@tarojs/components'
export function useAction() {
 const [busy,setBusy]=useState(false), [error,setError]=useState(''), lock=useRef(false)
 const run=async (action:()=>Promise<unknown>) => { if(lock.current)return; lock.current=true; setBusy(true);setError('');try{await action()}catch(e){setError(e instanceof Error?e.message:'操作未完成，请重试')}finally{lock.current=false;setBusy(false)} }
 return {busy,error,run}
}
export function Shell({title,subtitle,error,children}:{title:string;subtitle?:string;error?:string;children:React.ReactNode}) {
 return <View className='page'><Text className='eyebrow'>FRAME · 拾光</Text><View className='title'>{title}</View>{subtitle&&<View className='subtitle'>{subtitle}</View>}{error&&<View className='error' role='alert'>{error}</View>}{children}<Button className='quiet' onClick={()=>Taro.reLaunch({url:'/pages/home/index'})}>返回我的相册</Button></View>
}
export function go(path:string) { return Taro.navigateTo({url:path}) }
