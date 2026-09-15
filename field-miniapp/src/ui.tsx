import { useRef, useState } from 'react'
import Taro from '@tarojs/taro'
import { Button, ConfigProvider } from '@taroify/core'
import { Text, View } from '@tarojs/components'
export function useAction() {
 const [busy,setBusy]=useState(false), [error,setError]=useState(''), lock=useRef(false)
 const run=async (action:()=>Promise<unknown>) => { if(lock.current)return; lock.current=true; setBusy(true);setError('');try{await action()}catch(e){setError(e instanceof Error?e.message:'操作未完成，请重试')}finally{lock.current=false;setBusy(false)} }
 return {busy,error,run}
}
export function Shell({title,subtitle,error,children,showHomeAction=false}:{title:string;subtitle?:string;error?:string;children:React.ReactNode;showHomeAction?:boolean}) {
 return <ConfigProvider theme={{primaryColor:'var(--blue-6)',successColor:'var(--green-6)',dangerColor:'var(--red)',warningColor:'var(--orange)'}}><View className='min-h-screen bg-background text-text'><View className='page px-lg pb-xl'><Text className='mb-xs block text-xs font-medium tracking-widest text-gray-6'>FRAME · 现场运维</Text><View className='text-2xl font-bold text-gray-10'>{title}</View>{subtitle&&<View className='mt-xs text-md text-gray-6'>{subtitle}</View>}{error&&<View className='page-error mt-md rounded-md bg-red-1 p-md text-danger' role='alert'>{error}</View>}{children}{showHomeAction&&<Button variant='text' color='primary' block className='mt-xl' onClick={()=>Taro.reLaunch({url:'/pages/home/index'})}>返回运维首页</Button>}</View></View></ConfigProvider>
}
export function go(path:string) { return Taro.navigateTo({url:path}) }
