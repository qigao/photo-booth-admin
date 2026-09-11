module.exports = {
 presets: [['taro', { framework: 'react', ts: true }]],
 plugins: [[
  'import',
  { libraryName: '@taroify/core', libraryDirectory: '', style: true },
  '@taroify/core',
 ]],
}
