import { createSwcRegister, getModuleDefaultExport } from '@tarojs/helper'
import { defineConfig } from '@tarojs/cli'

export default defineConfig(async () => {
 createSwcRegister({ only: [(filePath: string) => filePath.includes('@unocss')] })
 const UnoCSS = getModuleDefaultExport(await import('@unocss/webpack'))
 return {
  projectName: 'frame-field-operations', date: '2026-09-15', designWidth: 750,
  deviceRatio: { 640: 1.17, 750: 1, 828: 0.905 }, sourceRoot: 'src',
  outputRoot: `dist/${process.env.TARO_ENV || 'weapp'}`, framework: 'react',
  compiler: { type: 'webpack5', prebundle: { enable: false } },
  plugins: ['@tarojs/plugin-platform-weapp', '@tarojs/plugin-platform-alipay'],
  defineConstants: { API_ORIGIN: JSON.stringify(process.env.FRAME_MINIAPP_API_ORIGIN || '') },
  // Taro's webpackbar passes obsolete ProgressPlugin options to patched webpack.
  mini: { webpackChain(chain) { chain.plugins.delete('webpackbar'); chain.plugin('unocss').use(UnoCSS()) } },
  copy: { patterns: [], options: {} }
 }
})
