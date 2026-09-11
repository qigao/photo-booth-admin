import { defineConfig } from '@tarojs/cli'
export default defineConfig<'webpack5'>({
 projectName: 'frame-customer', date: '2026-09-11', designWidth: 750,
 deviceRatio: { 640: 1.17, 750: 1, 828: 0.905 }, sourceRoot: 'src',
 outputRoot: `dist/${process.env.TARO_ENV || 'weapp'}`, framework: 'react',
 compiler: { type: 'webpack5', prebundle: { enable: false } },
 plugins: ['@tarojs/plugin-platform-weapp', '@tarojs/plugin-platform-alipay'],
 defineConstants: { API_ORIGIN: JSON.stringify(process.env.FRAME_MINIAPP_API_ORIGIN || '') },
 // Taro's webpackbar passes obsolete ProgressPlugin options to patched webpack.
 mini: { webpackChain(chain) { chain.plugins.delete('webpackbar') } }, copy: { patterns: [], options: {} }
})
