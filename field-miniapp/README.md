# 现场运维小程序

独立的 Taro React TypeScript 小程序，用于现场人员登录后查看设备状态、记录换纸/色带、创建维修工单并更新处理状态。它不是客户相册，也不包含支付或照片浏览流程。

登录优先使用微信 `wx.login`。后端先向微信换取并验证 OpenID；首次使用需要同时填写已存在的运维账号和密码，服务端验证通过后将微信 OpenID 绑定到该账号并签发运维 JWT。之后可直接微信登录。陌生微信号不会自动注册为运维用户。

## 构建

```powershell
npm ci
$env:FRAME_MINIAPP_API_ORIGIN = 'https://api.example.com'
npm run typecheck
npm test
npm run build:weapp
npm run build:alipay
npm run artifact-check
```

构建产物为 `dist/weapp` 与 `dist/alipay`。只传入公开 HTTPS API origin；微信/支付宝 AppID 与 secret 仅由服务端配置，当前可暂时复用现有应用凭据，后续应为现场运维申请独立 AppID。

## 权限与接口

登录使用现有账号体系 `POST /api/v1/auth/login`。仅 `admin`、`super_admin`、`printer_store` 可进入现场接口；普通客户账号没有权限。业务请求限定在 `/api/v1/tenant/field/*`，由服务端按 JWT 租户范围隔离。

现场接口包括设备/耗材分页查询、带 revision 的耗材检查与更换、维修工单创建/分派/状态流转。所有写操作都要求原因，服务端保留审计记录并通过既有 MQTT 下行链路通知设备程序（如后续增加设备命令）。

## Docker 与远程访问

EU Compose 服务名为 `field-mini`，仅监听 `127.0.0.1:4175`；边缘 Nginx 通过受保护的 `/field-artifacts/` 暴露构建产物，访问前由后端验证运维 JWT/管理员会话。API 域名仍使用 `FRAME_MINIAPP_API_ORIGIN` 对应的 `API_DOMAIN`。

导入微信开发者工具时选择 `project.config.json`（`miniprogramRoot` 指向 `dist/weapp`）；支付宝工具选择 `dist/alipay`。请在各平台登记 API HTTPS 合法域名并配置隐私说明。
