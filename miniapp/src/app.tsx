import { PropsWithChildren } from 'react'
import { useDidShow, useLaunch } from '@tarojs/taro'
import { captureLaunch } from './launch'
import './app.scss'
import 'uno.css'
export default function App({children}:PropsWithChildren) {
 useLaunch(options=>captureLaunch(options.query))
 useDidShow(options=>captureLaunch(options?.query))
 return children
}
