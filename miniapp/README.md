# 拾光双平台小程序

同一套 Taro React TypeScript 页面分别编译微信和支付宝原生小程序；不是管理后台 WebView。独立 npm 包与锁文件，不使用根项目的 node_modules。

## 安装和构建

需要 Node.js 22 或更新版本。已在 Node.js 24.5.0 验证。配置中只有公开 API origin，平台 secret / private key 必须保留在服务端。

`.env.example` 仅作为发布配置模板；也可以在构建进程中直接设置
`FRAME_MINIAPP_API_ORIGIN`。不要把服务端环境文件或平台密钥复制到本目录。

```powershell
cd miniapp
npm ci
$env:FRAME_MINIAPP_API_ORIGIN = 'https://photos.example.com'
npm run typecheck
npm test
npm run build:weapp
npm run build:alipay
```

产物分别为 `dist/weapp` 与 `dist/alipay`，两者可同时存在。未设置 origin 仍可检查编译，但实际请求会给出“请联系运营方设置 HTTPS API 地址并重新构建小程序”，不会模拟身份或使用测试 token。origin 必须是没有路径、查询或认证信息的 HTTPS origin。

构建后可运行 `npm run artifact-check`（或仓库根目录的
`npm run miniapp:artifact-check`）检查两个包的入口、页面清单和文件内容。
检查会拒绝服务端密钥名称、私钥文件、凭据文件或私钥头，并且不会打印
匹配到的文件内容。它不能替代平台开发工具、真机登录或发布审核。

结构根据 npm `@tarojs/cli@4.2.1/templates/default` 的 React / TypeScript / Webpack5 模板与官方编译配置适配，仅保留两个目标平台。所有 Taro 包固定 4.2.1，React 18.3.1，TypeScript 5.9.2；依赖修复后的 Webpack 为 5.110.3。样式基础采用 `unocss@66.6.8` + `unocss-applet`，组件采用 `@taroify/core@0.9.2`，设计 token 位于 `src/app.scss`，UnoCSS 规则位于 `unocss.config.ts`。Taro 的旧 webpackbar 向新版 ProgressPlugin 传入废弃参数，因此只关闭构建进度条；编译检查保留。

## 平台开发工具配置

微信开发者工具导入本目录，`project.config.json` 指向 `dist/weapp`。`touristappid` 仅是模板占位，使用已登记的真实微信 appId 在开发工具本地配置中替换；它必须对应服务端 `FRAME_WECHAT_APP_ID`。保持 request 合法域名检查启用。

支付宝开发者工具导入 `dist/alipay`，选择已登记的支付宝应用。根目录 `mini.project.json` 也提供构建路径信息。真实支付宝 appId 必须对应服务端 `FRAME_ALIPAY_APP_ID`。

两个平台分别登记 API HTTPS 域名以及服务端返回的 S3 照片 HTTPS 域名（request / 图片下载相关域名）。请按平台控制台要求登记普通二维码跳转规则、应用权限与隐私说明；编译成功不会自动创建这些平台配置。扫码支持同 origin 的 `/customer/claim/:token`、`/customer/printer/:token`、`/customer/link/:token` 或这些精确相对路径。普通二维码规则需要把原始地址放入 `q` / `qrCode` 查询；也支持编码后的完整路径 `scene` 或 `kind` + `token` 查询。冷启动和再次进入的查询先留在内存，登录后才打开确认页面。原始账户关联 token 只在用户明确进入的关联输入表单接受。

## 已实现流程

- 当前平台真实授权：微信 `wx.login`，支付宝 `my.getAuthCode(auth_base)`。服务端 `/config` 未启用该平台时给出可处理错误；客户端不包含任何 mock 身份。
- 我的相册、状态手动刷新、最多 12 张安全照片预览以及逐张原生 `previewImage`。预览地址短期有效，不持久化。相册可逐张查看全部可用照片。
- 支持“先支付后登录”：客户先在设备使用微信/支付宝支付二维码完成付款，服务端在已验签回调中绑定付款人身份；随后在小程序使用支付时的同一平台账号登录，相册会自动出现。照片已存在 MinIO，客户端不上传照片也不接触 MinIO 凭据。
- 从已付款且就绪的相册进入“扫码选择打印机”，只接受打印机二维码；确认框展示照片总数和不可修改的打印份数，随后提交幂等打印请求。领取码、账户关联码和旧模拟付款接口仅保留兼容性，不出现在正常打印流程。
- 请求号本地保留。网络不确定时重用原号；只有服务端明确返回该请求 failed / expired 且用户再次确认后才生成新付款请求号。打印请求也不会自动换号重试。
- 两账户关联：发起账户生成短期 token、另一登录账户明确确认验证、发起账户刷新并最终确认合并。支持现有网页账户生成的 `/customer/link/:token` 桥接码。复制 token 即可跨平台输入，不自动合并，不公开展示个人身份标识。
- 所有私有 JSON API 仅发送 Bearer。每次响应检查当前账户仍与请求账户相同；401 或账户变更会清理旧页面栈并返回首页，避免旧相册、照片或关联码留在页面。退出调用服务端撤销，成功后删除本地会话。

## 验证范围与待办

已运行 TypeScript 检查、15 项 Node/tsx 单元测试、两个实际生产构建。测试覆盖二维码来源与路径限制、冷/热启动查询、平台选择、JSON POST 空对象、Bearer header、401、并发账户切换、旧响应丢弃、禁止隐式重试。生产依赖审计为零漏洞。

尚未进行真实平台开发工具、真机、VoiceOver / TalkBack 的验证；没有登录平台账号、真实付款、上传审核包或发布。发布前需要使用各自真实 appId、服务端密钥、HTTPS 域名配置进行两套独立联调，验证“支付后使用同一账号登录并自动出现相册”、登录/撤销/重新登录相册恢复、领取/打印取消和确认、双账户关联及过期、网络故障、二维码冷/热启动、图片地址过期、字号放大和原生确认框可读性。旧的模拟付款接口只用于迁移兼容，不应作为真实收款入口提交。

## 依赖审计

固定的 transitive overrides 修复 Swiper 原型污染、esbuild 开发服务跨域、qs 拒绝服务、UUID 越界、webpack/dev-server 漏洞、PostCSS 和 serialize-javascript。Swiper 12 的 override 只对本项目两个原生目标验证；未支持或验证 H5 构建。Webpack dev server 没有在此项目启动。

`npm audit --omit=dev`：0 项；完整 `npm audit`：20 项（1 critical / 10 high / 8 moderate / 1 low），仅来自 Taro 4.2.1 的开发/构建工具链，详情见 `DEPENDENCY-AUDIT.md`。未使用会降级 Taro 或产生 breaking change 的 `npm audit fix --force` 来掩盖这些结果；不要使用此 CLI 从不可信仓库下载模板。后续 Taro 更新需重新检查，已构建小程序不包含这些 Node 工具。

## 官方来源

- [Taro 编译配置](https://docs.taro.zone/docs/config/)
- [Taro 编译配置详情](https://docs.taro.zone/docs/config-detail/)
- [Taro 4.2.1 官方 npm 包](https://www.npmjs.com/package/@tarojs/cli/v/4.2.1)
- [微信 wx.login](https://developers.weixin.qq.com/miniprogram/dev/api/open-api/login/wx.login.html)
- [支付宝 my.getAuthCode](https://opendocs.alipay.com/mini/api/openapi-authorize)

## 联调配置预检

仓库根目录提供 `npm run miniapp:preflight`。服务端环境文件的加载方式和变量见 [配置说明](../docs/mini-programs.md#read-only-configuration-preflight)。命令不会输出密钥，也不会上传小程序。退出码 0 仅表示配置结构通过检查，不代表真实登录或发布通过。

两端分别按 [真机验收表](../docs/miniapp-native-acceptance.md) 留存结果。客户端构建只传公开 API 地址，服务端密钥环境文件不要交给小程序构建或开发工具。

HTTP 缓存规则依赖已固定到修复版本 4.2.0；新增旧调用方缓存命中与 UTF-8 参数兼容测试。URL 解码库新版与旧 CommonJS 调用方不兼容，未强行替换，详见依赖审计记录。
