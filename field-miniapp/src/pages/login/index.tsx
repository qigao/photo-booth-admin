import { useState } from 'react'
import Taro from '@tarojs/taro'
import { Button, Text, View } from '@tarojs/components'
import { fieldLogin, isAlipay, scanOperatorAndBind } from '../../api'
import { Shell, useAction } from '../../ui'

export default function Login() {
  const [notice, setNotice] = useState(''), action = useAction()
  const provider = isAlipay ? '支付宝' : '微信'
  return <Shell title='现场运维登录' error={action.error} showHomeAction={false}>
    <View className='card form'>
      <Text className='block text-md text-gray-7'>首次登录会将{provider}身份提交给管理员审核。</Text>
      {notice && <View className='page-error mt-md rounded-md bg-orange-1 p-md text-orange-8' role='status'>{notice}</View>}
      <Button className='primary full mt-lg' loading={action.busy} onClick={() => action.run(async () => {
        setNotice('')
        const result = await fieldLogin()
        if ('status' in result) { setNotice(`${result.message} · ${result.request_id}`); return }
        await Taro.reLaunch({ url: '/pages/home/index' })
      })}>{provider}登录</Button>
      {!isAlipay && <Button className='secondary full mt-md' loading={action.busy} onClick={() => action.run(async () => {
        setNotice('')
        await scanOperatorAndBind()
        await Taro.reLaunch({ url: '/pages/home/index' })
      })}>扫码运营商二维码并绑定运维</Button>}
    </View>
  </Shell>
}
