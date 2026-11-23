import { useState } from 'react'
import Taro from '@tarojs/taro'
import { Button, Input, Text, View } from '@tarojs/components'
import { fieldLogin, isAlipay } from '../../api'
import { Shell, useAction } from '../../ui'

export default function Login() {
  const [notice, setNotice] = useState(''), action = useAction()
  const [operatorSlug, setOperatorSlug] = useState('')
  const [displayName, setDisplayName] = useState('')
  const provider = isAlipay ? '支付宝' : '微信'
  return <Shell title='现场运维登录' error={action.error} showHomeAction={false}>
    <View className='card form'>
      {!isAlipay && <>
        <Text className='block text-md text-gray-7'>首次绑定请填写运营商标识和微信显示名。</Text>
        <View className='form-field'><Text>运营商标识</Text><Input value={operatorSlug} maxlength={80} onInput={event => setOperatorSlug(event.detail.value)} placeholder='运营商提供的登录标识' /></View>
        <View className='form-field'><Text>微信显示名</Text><Input value={displayName} maxlength={80} onInput={event => setDisplayName(event.detail.value)} placeholder='供管理员核对身份' /></View>
      </>}
      {notice && <View className='page-error mt-md rounded-md bg-orange-1 p-md text-orange-8' role='status'>{notice}</View>}
      <Button className='primary full mt-lg' loading={action.busy} onClick={() => action.run(async () => {
        setNotice('')
        if (!isAlipay && displayName.trim() && !operatorSlug.trim()) throw new Error('请输入运营商标识')
        const result = await fieldLogin(operatorSlug, displayName)
        if ('status' in result) {
          setNotice(!isAlipay && !operatorSlug.trim()
            ? '尚未绑定。填写运营商标识和微信显示名后再次登录，提交给运营商审核。'
            : result.request_id ? `${result.message} · ${result.request_id}` : result.message)
          return
        }
        await Taro.reLaunch({ url: '/pages/home/index' })
      })}>{provider}登录</Button>
    </View>
  </Shell>
}
