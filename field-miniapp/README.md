# 现场运维小程序

独立的 Taro React TypeScript 小程序，用于现场人员登录后查看设备状态、记录换纸/色带、创建维修工单并更新处理状态。它不是客户相册，也不包含支付或照片浏览流程。

微信和支付宝均使用原生授权码登录，由 Go 后端验证平台身份。微信首次绑定时填写运营商标识和供审核的微信显示名，把申请编号发给管理员。管理员在 Web「成员 → 绑定微信」选择同一运营商下的申请。批准后用同一个微信身份重新登录。设备二维码用于进入运维设备页，打印机二维码用于客户打印小程序。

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

登录和业务请求走 `/api/v1/tenant/field/*`，服务端根据会话中的运营商与当前账号权限隔离数据。微信和支付宝的首次登录均在「现场用户」工作区审核。

现场接口包括设备和耗材查询、耗材检查与更换、维修工单和设备运维。

### Retro MQTT v3 设备运维

Web 从设备列表的 Windows、应用、打印或更新按钮进入。现场小程序打开设备详情即可查看授权设备的状态和历史，提交命令前扫描该设备二维码。两端读取相同的操作记录。Windows 重启、关机的成功结果表示系统已接受请求，现场人员可用最后在线时间和启动标识核对。

打印菜单中的「重启打印服务」影响所有 Windows 本地打印队列，仅在设备启用此能力时显示。设备有活动作业时拒绝执行。软件远程升级只列出设备型号、平台和组件匹配且带发布签名的 ZIP。从 Web 的发布包页面上传 ZIP 和 Base64 CMS 发布签名。

运营商管理员可在网页「设备资料 → 设备信息」启用或停用远程运维。启用后，后台根据该设备的 v3 心跳报告开放命令和目标，已有白名单继续约束范围。旧终端沿用已配置命令，显式启用且没有可用旧白名单时开放 `os.status`。特定命令目标、设备平台及现场账号授权通过设备配置 API 管理。`PUT /api/v1/operator/stations/{id}` 接受合并后的整个 `config` JSON 字符串。保留 `retro_maintenance_enabled` 开关。命令目标使用实际 Trident 应用名、打印队列逻辑 ID 或资源 ID，无目标的 OS 操作使用空数组。`retro_maintenance_users` 使用同一运营商的现场账号 ID，移除 ID 会撤销该账号在此设备上的运维访问。

```json
{
  "retro_maintenance": {
    "app.status": ["camera"],
    "app.restart": ["camera"],
    "app.update": ["camera"],
    "os.status": [],
    "printer.status": ["main"],
    "printer.spooler.restart": [],
    "background.update": ["lobby"],
    "screensaver.update": ["lobby"],
    "photo_templates.update": ["studio"]
  },
  "retro_update_platform": "windows-x64",
  "retro_maintenance_users": ["field-account-id"]
}
```

Web 使用 `/api/v1/operator/stations/{id}/maintenance`，现场端使用 `/api/v1/tenant/field/stations/{id}/maintenance`。GET 返回在线状态、设备观测、允许的操作、可用资源包和最近的结果。POST 使用 `type`、`request_key` 和适用的业务参数。现场 POST 附 `qr`。同键同参重试返回原操作。各运营商可从共享目录为自己的设备选择平台已就绪的模板和屏保。既有运营商自有包继续按所属运营商授权。新旧版本使用相同的逻辑资源 ID。首次打印须关联该设备尚无提交记录的已支付订单。重印须指定原命令 ID 和原因。取消打印须指定队列和已有作业 ID。

下发新上传的包时，后台匹配设备型号和已配置的平台。软件还需匹配配置中的应用名。只有部署了支持签名验证与安装的 Trident 执行器，才为对应设备增加 `"app.update": ["camera"]` 等目标。当前 Retro 源码已实现屏保和模板执行器，`app.update` 安装执行器仍待接入。屏保和模板需要分别允许真实的 S3 HTTPS 对象前缀，模板更新前要停止 Image MCP。后台受理只表示命令已入队，设备回传的安装版本和结果显示在操作记录中。

#### 运行历史

Web 和现场小程序的设备详情可查看最近 1 小时、24 小时或 7 天的单机历史。选取时段可读取在线时长和 CPU、内存、磁盘的采样平均值。点击故障或操作可定位到绘图时段。

两端使用各自前缀下的 `GET /stations/{id}/maintenance/history?range=1h|24h|7d`，继承设备详情的读取权限。服务端从现有设备记录和命令 outbox 生成固定数量的数据点，两端沿用同一份统计。时间线以 Go 后端实际收到的有效 Trident 心跳为依据，2 分钟无新证据标记为心跳超时。无历史证据的区段显示未知。缺少某项采样的时间点显示断线。故障使用后台接收时间，命令使用持久化受理和终态时间。Windows 电源结果沿用「Windows 已接受请求」。

保留期沿用设备记录配置。一次查询最多读取最近 25,000 条窗口内的心跳，最多返回 40 条事件。命中上限时界面标注覆盖范围。使用现有记录避免引入新的遥测存储和迁移。7 天窗口每 5 分钟刷新，短窗口每 1 分钟刷新，切换范围或手动刷新立即更新。

`range` 省略时使用 `24h`。响应中的 `from`、`to` 与桶起点为 Unix 秒，`step_seconds` 为桶宽，`summary` 汇总各状态的秒数。`buckets` 包含每桶状态秒数与指标均值，缺采样的指标为 `null`。`events` 按时间倒序，`truncated` 与 `more_events` 指示上限。无效范围返回 `400`，现场账号缺少该机授权返回 `403`，不可见设备返回 `404`。查询在 HTTP 请求内持有数据库游标和有界采样数据，取消请求会关闭游标，读取失败返回错误。上线时先更新 Go，再发布两个客户端。回滚时先退客户端，再退 Go，沿用原有设备记录和命令记录。

## Docker 与远程访问

EU Compose 服务名为 `field-mini`，仅监听 `127.0.0.1:4175`；边缘 Nginx 通过受保护的 `/field-artifacts/` 暴露构建产物，访问前由后端验证运维 JWT/管理员会话。API 域名仍使用 `FRAME_MINIAPP_API_ORIGIN` 对应的 `API_DOMAIN`。

导入微信开发者工具时选择 `project.config.json`（`miniprogramRoot` 指向 `dist/weapp`）；支付宝工具选择 `dist/alipay`。请在各平台登记 API HTTPS 合法域名并配置隐私说明。
