import Taro from '@tarojs/taro'
import { createApi } from './http'
import { commitLogin } from './core'
import { loginCode, provider } from './platform'
const storageKey = 'frame.customer.session.v1'
export const origin = API_ORIGIN.replace(/\/$/, '')
export const token = (): string => Taro.getStorageSync(storageKey) || ''
let authRedirecting = false
export const api = createApi(origin, options => Taro.request(options), token, () => Taro.removeStorageSync(storageKey), () => { if(!authRedirecting){authRedirecting=true;void Taro.reLaunch({url:'/pages/home/index'}).catch(()=>{}).finally(()=>{authRedirecting=false})} })
export async function login() {
 const startingToken = token()
 const config = await api<{providers:Record<string,boolean>}>('/config','GET',undefined,false)
 if (!config.providers[provider]) throw new Error('当前平台登录尚未配置，请联系运营方')
 const result = await api<{token:string}>('/login','POST',{provider,code:await loginCode()},false)
 commitLogin(startingToken,result.token,token,value=>Taro.setStorageSync(storageKey,value))
}
export async function logout() { await api('/logout','POST'); Taro.removeStorageSync(storageKey) }
export function requestKey(scope:string, replace=false):string {
 const name=`frame.request.${scope}`
 let value:string = Taro.getStorageSync(name)
 if (!value || replace) { value = `mini-${Date.now()}-${Math.random().toString(36).slice(2)}-${Math.random().toString(36).slice(2)}`; Taro.setStorageSync(name,value) }
 return value
}
export type Album = {orderId:string;deviceName:string;amountMinor:number;currency:string;photoIndices:number[];availablePhotos:number;photoCount:number;paid:boolean;ready:boolean;mode:string;copies:number;paymentStatus:string;printState:string}
export function status(value:string) { return ({unpaid:'待付款',pending:'处理中',confirmed:'已确认',failed:'失败',expired:'已过期',awaiting_scan:'等待扫码打印',queued:'排队中',printing:'打印中',completed:'已完成',succeeded:'已成功',joined:'另一账户已验证',open:'等待另一账户',consumed:'已关联'} as Record<string,string>)[value] || value }
export const money = (album:Album) => `${(album.amountMinor/100).toFixed(2)} ${album.currency}`
