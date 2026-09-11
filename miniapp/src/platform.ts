import Taro from '@tarojs/taro'
import { providerFor } from './core'
declare const wx: { login(options: {success(r:{code:string}):void; fail(e:unknown):void}):void }
declare const my: { getAuthCode(options: {scopes:string[];success(r:{authCode:string}):void;fail(e:unknown):void}):void; scan(options:{type:string;success(r:{code:string}):void;fail(e:unknown):void}):void }
export const provider = providerFor(process.env.TARO_ENV || '')
export function loginCode(): Promise<string> {
 return new Promise((resolve,reject) => {
  const fail = () => reject(new Error('平台授权未完成，请重试'))
  if (process.env.TARO_ENV === 'weapp') wx.login({success: r => r.code ? resolve(r.code) : fail(),fail})
  else my.getAuthCode({scopes:['auth_base'],success:r => r.authCode ? resolve(r.authCode) : fail(),fail})
 })
}
export async function scanCode(): Promise<string> {
 if (process.env.TARO_ENV === 'alipay') return new Promise((resolve,reject) => my.scan({type:'qr',success:r=>resolve(r.code),fail:()=>reject(new Error('扫码未完成，请重试'))}))
 return (await Taro.scanCode({scanType:['qrCode']})).result
}
export async function confirm(title:string, content:string) { return (await Taro.showModal({title,content,confirmText:'确认',cancelText:'取消'})).confirm }
