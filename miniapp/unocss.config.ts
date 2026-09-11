import { defineConfig, presetAttributify, transformerVariantGroup } from 'unocss'
import { presetApplet, presetRemRpx } from 'unocss-applet'
import presetEase from 'unocss-preset-ease'

const tokens = {
 gray: { 1: 'var(--gray-1)', 2: 'var(--gray-2)', 3: 'var(--gray-3)', 4: 'var(--gray-4)', 5: 'var(--gray-5)', 6: 'var(--gray-6)', 7: 'var(--gray-7)', 8: 'var(--gray-8)', 9: 'var(--gray-9)', 10: 'var(--gray-10)' },
 primary: { 1: 'var(--blue-1)', 2: 'var(--blue-2)', 3: 'var(--blue-3)', 4: 'var(--blue-4)', 5: 'var(--blue-5)', 6: 'var(--blue-6)', 7: 'var(--blue-7)', 8: 'var(--blue-8)', 9: 'var(--blue-9)', 10: 'var(--blue-10)' },
 success: 'var(--success-color)', danger: 'var(--danger-color)', warning: 'var(--warning-color)', red: { 1: 'var(--red-1)', 6: 'var(--red)' }, white: 'var(--white)',
 text: 'var(--text-color)', background: 'var(--background-color)', textLink: 'var(--text-link-color)',
}

export default defineConfig({
 presets: [presetEase(), presetApplet(), presetAttributify(), presetRemRpx({ mode: process.env.TARO_ENV === 'h5' ? 'rpx2rem' : 'rem2rpx' })],
 theme: {
 colors: tokens,
  fontSize: { xs: 'var(--font-size-xs)', sm: 'var(--font-size-sm)', md: 'var(--font-size-md)', base: 'var(--font-size-base)', lg: 'var(--font-size-lg)', xl: 'var(--font-size-xl)' },
  spacing: { base: 'var(--padding-base)', xs: 'var(--padding-xs)', sm: 'var(--padding-sm)', md: 'var(--padding-md)', lg: 'var(--padding-lg)', xl: 'var(--padding-xl)' },
  borderRadius: { sm: 'var(--border-radius-sm)', md: 'var(--border-radius-md)', lg: 'var(--border-radius-lg)', max: 'var(--border-radius-max)' },
 },
 shortcuts: {
  'flex-center': 'flex items-center justify-center',
  'page-card': 'rounded-lg bg-white p-lg shadow-sm',
  'page-action': 'h-11 rounded-md px-md text-base font-medium active:scale-[.96] transition-transform',
 },
 transformers: [transformerVariantGroup()],
})
