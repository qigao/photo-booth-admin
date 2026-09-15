import { useState } from 'react'
import Taro from '@tarojs/taro'
import { Button, Input } from '@tarojs/components'
import { login } from '../../api'
import { Shell, useAction } from '../../ui'

export default function Login() {
  const [username, setUsername] = useState(''), [password, setPassword] = useState(''), [operatorSlug, setOperatorSlug] = useState(''), action = useAction()
  return <Shell title='现场运维登录' subtitle='使用平台分配的运维账号登录' error={action.error} showHomeAction={false}><div className='form card'><label>用户名<Input value={username} onInput={e => setUsername(e.detail.value)} placeholder='请输入用户名' /></label><label>密码<Input password value={password} onInput={e => setPassword(e.detail.value)} placeholder='请输入密码' /></label><label>运营商标识（可选）<Input value={operatorSlug} onInput={e => setOperatorSlug(e.detail.value)} placeholder='仅多运营商账号填写' /></label><Button className='primary full' loading={action.busy} onClick={() => action.run(async () => { await login(username.trim(), password, operatorSlug.trim() || undefined); await Taro.reLaunch({ url: '/pages/home/index' }) })}>登录</Button></div></Shell>
}
