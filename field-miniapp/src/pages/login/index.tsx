import { useState } from 'react'
import Taro from '@tarojs/taro'
import { Button, Input, Text, View } from '@tarojs/components'
import { login, wechatLogin } from '../../api'
import { Shell, useAction } from '../../ui'

export default function Login() {
  const [username, setUsername] = useState(''), [password, setPassword] = useState(''), [operatorSlug, setOperatorSlug] = useState(''), action = useAction()
  return <Shell title='现场运维登录' subtitle='微信登录需先由服务端绑定到已有运维账号' error={action.error} showHomeAction={false}><View className='form card'><View className='form-field'><Text>用户名</Text><Input value={username} onInput={e => setUsername(e.detail.value)} placeholder='首次绑定时填写' /></View><View className='form-field'><Text>密码</Text><Input password value={password} onInput={e => setPassword(e.detail.value)} placeholder='首次绑定时填写' /></View><View className='form-field'><Text>运营商标识（可选）</Text><Input value={operatorSlug} onInput={e => setOperatorSlug(e.detail.value)} placeholder='仅多运营商账号填写' /></View><Button className='primary full' loading={action.busy} onClick={() => action.run(async () => { await wechatLogin(username.trim() || undefined, password || undefined, operatorSlug.trim() || undefined); await Taro.reLaunch({ url: '/pages/home/index' }) })}>微信登录并绑定</Button><Button className='secondary full' loading={action.busy} onClick={() => action.run(async () => { await login(username.trim(), password, operatorSlug.trim() || undefined); await Taro.reLaunch({ url: '/pages/home/index' }) })}>账号密码登录</Button></View></Shell>
}
