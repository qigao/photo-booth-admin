import { useState } from 'react'
import Taro from '@tarojs/taro'
import { Button, Input, Text, View } from '@tarojs/components'
import { login } from '../../api'
import { Shell, useAction } from '../../ui'

export default function Login() {
  const [username, setUsername] = useState(''), [password, setPassword] = useState(''), [operatorSlug, setOperatorSlug] = useState(''), action = useAction()
  return <Shell title='现场运维登录' subtitle='使用平台分配的运维账号登录' error={action.error} showHomeAction={false}><View className='form card'><View className='form-field'><Text>用户名</Text><Input value={username} onInput={e => setUsername(e.detail.value)} placeholder='请输入用户名' /></View><View className='form-field'><Text>密码</Text><Input password value={password} onInput={e => setPassword(e.detail.value)} placeholder='请输入密码' /></View><View className='form-field'><Text>运营商标识（可选）</Text><Input value={operatorSlug} onInput={e => setOperatorSlug(e.detail.value)} placeholder='仅多运营商账号填写' /></View><Button className='primary full' loading={action.busy} onClick={() => action.run(async () => { await login(username.trim(), password, operatorSlug.trim() || undefined); await Taro.reLaunch({ url: '/pages/home/index' }) })}>登录</Button></View></Shell>
}
