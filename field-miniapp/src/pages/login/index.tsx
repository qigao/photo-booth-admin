import { useState } from 'react'
import Taro from '@tarojs/taro'
import { Button, Text, View } from '@tarojs/components'
import { wechatLogin } from '../../api'
import { Shell, useAction } from '../../ui'

export default function Login() {
  const [notice, setNotice] = useState(''), action = useAction()
  return <Shell title='现场运维登录' subtitle='仅支持微信登录' error={action.error} showHomeAction={false}>
    <View className='card form'>
      <Text className='block text-md text-gray-7'>首次登录会将微信身份提交给平台管理员。审核通过后，再次打开即可直接进入运维工作台。</Text>
      {notice && <View className='page-error mt-md rounded-md bg-orange-1 p-md text-orange-8' role='status'>{notice}</View>}
      <Button className='primary full mt-lg' loading={action.busy} onClick={() => action.run(async () => {
        setNotice('')
        const result = await wechatLogin()
        if ('status' in result) { setNotice(result.message); return }
        await Taro.reLaunch({ url: '/pages/home/index' })
      })}>微信登录</Button>
    </View>
  </Shell>
}
