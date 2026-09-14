# 经销商验收证据清单

#38 完成状态：未证实。此清单按 GitHub #39–#49 的58条验收要求逐项记录当前证据和缺口，不修改原始范围，也不勾选尚未验收的项目。

当前核对基线：`2fb370f`（2026-09-14，包含 PR #135 合并后的 Leaflet 位置地图、平台管理员设备/位置运营商范围选择、独立部署、小程序产物扫描、设备操作模态、实时权限撤销、MQTT 角色切换撤销、成员角色确认模态、全局告警栏、独立 React 经销商概览、EU edge gateway smoke、支付 readiness 状态、React Analytics 业务比较、平台管理员经销商范围选择、汇总到明细范围传递、结算报告周期过滤、结算差异案件范围过滤、案件创建维度校验、零收入门店比较、跨期退款统计、支付确认时间、结算确认时间、报告更新时间、当前可营业设备快照、设备数据历史页及经营指标卡明细导航，以及后续验收文档更新）。该代码在本地通过 Go 后端 `go test ./...`、`go vet ./...`，React 前端 114项测试、typecheck 和 production build，并通过根目录 `npm test` 的401项测试；React 静态预览使用 Chrome 验证了认证、Locations 地图加载、标记编辑模态和空白地图登记模态，Overview 地图保持只读。设备列表和设备详情的状态检查、重启、编辑、删除均通过模态窗口确认，MQTT 凭据也只在临时安全窗口中显示，关闭后清空，且只有设备管理角色看到凭据入口。Go 认证中间件会在每次 HTTP 请求及实时 WebSocket 广播前从当前数据库刷新角色和租户范围，旧 JWT 在成员降权、停用或租户变更后立即失效；角色变更若已有 MQTT principal，则先撤销旧远程身份，撤销失败不会写入新角色，成功后再创建并同步新 ACL；回归测试覆盖旧 principal 不复用及 Flowie 撤销失败保护。React 成员页的角色操作也改为确认模态，并提示旧 MQTT 权限撤销后新 ACL 尚待重试的状态。既有浏览器、试点和恢复证据仍按历史记录保留。GitHub CI 本次四个 job 均在执行步骤前失败，未产生日志，记录为仓库 runner/billing 配置门槛，不替代本地验证。这些结果证明本地自动化覆盖，不代表实体硬件、真实支付、公共 HTTPS/WSS 或生产恢复已经验收。历史基线和限制保留在[浏览器验收记录](browser-acceptance.md)。

实现入口用于定位代码与测试，不能单独作为该条要求完成的证明。需要实际部署、浏览器、设备或支付渠道的条目保持开放。

补充串行浏览器验收（2026-09-13）：在当前 `main`（`41549d8`）执行 `npm run test:browser`，43/43 通过，耗时约197秒。覆盖两经销商七角色资源矩阵、成员停用后的存量会话、位置地图地址失败/键盘坐标/拖拽、Overview 地图只读与撤权、通知详情与已读、订单打印/退款/责任人、照片取片与保留清理、结算、耗材、服务中心、配置回退、移动导航/筛选和焦点/模态行为。该结果强化本地浏览器验收，不替代实体设备、真实支付、公共 HTTPS/WSS、外部通知或生产恢复门槛。

补充 miniapp 产物验收（2026-09-13）：执行 `npm run miniapp:verify` 通过：TypeScript 检查、15 项 miniapp 测试、Taro WeChat 构建、Taro Alipay 构建和产物秘密扫描均通过；扫描结果为 weapp 30 个文件、Alipay 27 个文件。产物只保留客户端配置，不包含后端 JWT、MQTT 或支付私钥；真实微信/支付宝发布与登录审核仍需外部环境验收。

补充 pilot 验收证据（2026-09-13）：执行 `npm run pilot:acceptance` 通过 11/11 项，覆盖两个经销商、四个模拟设备、七种成员角色、首登改密、跨范围/跨经销商拒绝、MQTT 断线重放不重复记账、退款审批分离、模拟结算和验证后的 SQLite 备份恢复。该套件使用临时数据库与回环 MQTT，不接触生产数据库、S3 或支付渠道；确认的设备规模、峰值、RPO/RTO、实体设备和生产部署仍需外部验收。

补充独立 React 经销商概览实现（2026-09-13）：`d4bacf3` 新增 Go `/api/v1/auth/dealer-overview`，按当前经销商范围和租户激活的支付环境选择 `simulation`/`channel`，提供日/周/月、CNY/USD/EUR、确认收入、退款、净收、不同订单/设备分母、趋势和门店比较，以及在线/离线/故障/未知设备数；退款后的 `refunded` 支付仍保留原确认收入，退款按实际处理时间计入。React `/` 与 `/dealer` 使用该接口，不再调用旧通用统计卡片或提供前端模拟来源切换。后端回归覆盖来源隔离、退款后状态、Asia/Shanghai 日窗口、门店和角色路由；React 103/103、typecheck、production build、Go 全量测试/vet 和根目录400项测试通过。该项是独立 SPA 的代码/API 与静态构建证据，尚未替代已记录的 Chrome 现场、真实支付渠道、实体设备或生产部署验收。

补充 EU edge gateway 验证（2026-09-13）：`3bf37a8` 为 `deploy/eu/smoke.mjs` 增加可选 `--check-gateway`，对 admin origin 的 `/gateway/v1/auth/me` 和带 Upgrade 头的 `/gateway/v1/ws` 发起未认证请求，要求分别保留 Go 的401 JSON认证边界；EU Nginx 两个 HTTPS server block 增加 HSTS。部署 smoke 3/3、EU edge 静态契约4/4、React 104/104、typecheck、Go 全量测试/vet 和根目录401项测试通过。该项验证可重复的代理配置和未认证边界，不声称真实公网 DNS/TLS 证书、已认证 WSS 重连、生产监控、容量或 RPO/RTO 已验收。

补充支付 readiness 状态（2026-09-13）：`53827d3` 让 Go `/ready` 在不返回任何支付密钥的前提下独立报告 `payment: configured|unconfigured|unavailable`；当前模拟支付未配置时仍不阻断数据库、存储、Flowie 和 MQTT 的核心 readiness，避免把“模拟可运行”和“真实渠道已接通”混为一谈。回归覆盖启用/停用配置和无表/无数据库边界；Go 全量测试和 vet 通过。该状态是配置可见性，不代表真实支付渠道连通、商户回调或结算验收。

补充 React Analytics 业务比较（2026-09-13）：`0f9aaf3` 将独立 SPA 的 `/analytics` 从旧图片/上传统计卡片改为调用后端 `/api/v1/auth/dealer-overview` 的业务报告，提供日/周/月、币种、确认收入、退款率、净收、每台收益、收入/退款趋势和门店比较；不在分析页平铺订单、照片或设备历史，而是导航到各自专用页面。来源仍由后端选择，前端没有模拟来源开关。React 104/104、typecheck 和 production build 通过；该页面尚未替代真实渠道、硬件或公网浏览器验收。

补充平台管理员经销商范围（2026-09-13）：`7534cb4` 为独立 React 的 `/dealer` 和 `/analytics` 增加平台管理员运营商选择器，选择后只向后端发送 `operator_id`，普通经销商不显示跨租户选择。Go 概览回归覆盖 super admin 选择第二经销商、渠道来源、币种和位置结果，验证不混入当前租户数据；前端查询契约覆盖 URL 编码和没有来源选择器。React 105/105、typecheck、production build、Go `go test ./...`、`go vet ./...` 和根目录 401 项测试通过。仍未替代真实生产数据与公网浏览器验收。

补充汇总到明细范围（2026-09-13）：`8f0cf44` 让 Overview/Analytics 的订单、结算、运维入口保留当前经销商、门店、来源和币种；订单入口另外传递后端报告的精确 UTC 起止时间。Go 订单列表新增 `location_id`、`start_at`/`end_at`、币种和来源过滤，并预加载支付币种，防止 USD/EUR 明细仍按 CNY 显示；结算和运维页面从链接初始化对应范围。回归覆盖门店、时间、来源和币种交集只返回目标订单；React 107/107、typecheck、production build、Go full test/vet 和根目录 401/401 通过。该范围传递仍需真实生产数据与浏览器验收。

补充结算报告周期范围（2026-09-13）：`85ed502` 为结算列表增加 `start_at`/`end_at` 精确 UTC 区间重叠过滤；Analytics/Overview 的结算链接现在同时保留经销商、门店、来源、币种和报告周期，非法或倒置时间返回400。回归覆盖窗口内与窗口外账单；React 107/107、typecheck、production build、Go full test/vet 和根目录 401/401 通过。该证据仍不替代真实生产结算、支付、硬件、公网浏览器和恢复验收。

补充结算案件范围（2026-09-13）：`602c1e3` 修复结算列表只过滤账单而把租户内全部差异案件带入详情的问题；案件现在和账单共享门店、来源、币种及报告周期范围，按案件创建时间落入 UTC 窗口过滤。回归覆盖窗口内/窗口外、异门店、异来源和异币种账单与案件；Go full test/vet、根目录 401/401 通过。该证据仍不替代真实生产结算、支付、硬件、公网浏览器和恢复验收。

补充结算案件创建边界（2026-09-13）：`5d72e80` 为 reconciliation case 创建增加当前经销商门店存在性校验，并规范化/校验来源与币种；不存在门店返回404，非法维度返回422，合法数据保存规范化值。回归覆盖 foreign location、invalid source、invalid currency 和 valid case；Go full test/vet、根目录 401/401 通过。该证据仍不替代真实生产结算与跨角色浏览器验收。

补充经营比较空值边界（2026-09-13）：`a3a9bf8` 让经营概览在选定来源有流水时补齐经销商已配置但收入为零的门店，并在按零收入门店筛选时保留该行；完全没有选定来源流水时仍返回空门店列表，保留 UI 空状态。回归覆盖两门店横向比较、零收入位置筛选和无证据空状态；Go full test/vet、根目录 401/401 通过。该证据仍不替代真实生产数据和跨角色浏览器验收。

补充跨期退款统计边界（2026-09-14）：`c716ed8` 修复 Go 经营概览只从报告期内支付寻找退款的问题；现在退款按实际 processed 时间进入当期趋势、退款额、净收和门店比较，即使原支付在更早账期，且不会把原支付金额重复计入当期 gross。回归覆盖跨期支付/当期退款、负净收、退款订单分母和趋势合计；Go full test/vet、根目录 401/401 通过。该证据仍不替代真实渠道对账和生产数据验收。

补充支付确认时间边界（2026-09-14）：`b6e779c` 为 `payments.confirmed_at` 增加持久化字段；渠道回调、顾客模拟成功和 reconcile 成功路径在确认时写入该字段，经营概览的 gross 与趋势按确认时间归属日期/周/月，不再按请求创建时间提前记账。旧库迁移把既有 `success` 行的 `updated_at` 作为确认时间近似，仍无字段的历史行才回退到 `created_at`；退款仍独立按 processed 时间统计。新增跨日收入回归和旧库迁移回归；Go `go test ./...`、`go vet ./...`、根目录 `npm test` 的401项通过。真实渠道确认时间、回调延迟和生产历史数据仍需外部对账验收。

补充结算确认时间与来源边界（2026-09-14）：`43d912f` 让结算同步沿用持久化 `confirmed_at` 作为 payment ledger 的 `occurred_at`/规则时间，不再使用会被后续状态变化覆盖的 `updated_at`；退款仍按 `processed_at`。同时，sandbox 非 dummy provider 也明确归入 simulation，避免把测试渠道误记为真实 channel。回归覆盖确认时间晚于创建/更新时间、退款追加同步和 sandbox WeChat 来源隔离；Go `go test ./...`、`go vet ./...` 通过。真实渠道账单、商户对账和会计规则仍需 #42 外部验收。

补充报告更新时间显示（2026-09-14）：`272cff1` 让 React Overview 与 Analytics 直接展示后端快照的更新时间，并以带 `dateTime` 的 `<time>` 元素明确按上海时间呈现；空值显示“更新时间未知”，避免把旧缓存误认为实时数据。新增格式及时区回归，前端 108 项测试、typecheck 和 production build 通过。该显示改进不替代真实部署监控、渠道延迟和生产数据新鲜度验收。

补充当前可营业设备快照（2026-09-14）：`f07ed5b` 为 Overview 与 Analytics 增加后端 `serviceable/known/serviceable_rate` 指标，并在门店比较中显示同一快照。在线、active、ready、available、busy、printing 计为可营业；offline/disconnected 计为离线；fault/error/maintenance 计为故障；超过45秒、未来时间戳或未识别状态计为未知。可营业率只用已知设备作分母，未知设备不被当作在线或故障，也不从当前状态推断历史可用时长。Go 回归、React 108项测试、typecheck、production build、`go vet` 和根目录401项测试通过。历史可营业率仍以运营服务的观测区间计算，实体设备和生产快照验收仍开放。

补充当前主干浏览器验收（2026-09-14）：在 `main` `29ac28c` 执行串行 `npm run test:browser`，43/43 通过（约228秒）。新增快照字段未破坏经营分析双经销商/角色/来源/币种/空状态隔离、Overview 财务/WebSocket/撤权、地图只读、设备与位置模态、结算、耗材、服务中心及移动布局；这份证据仍不替代实体设备、真实支付、外部通知、公网 HTTPS/WSS 或生产恢复验收。

补充当前主干 Mini App 与 pilot 复核（2026-09-14）：执行 `npm run miniapp:verify` 通过 TypeScript、15 项客户端测试、Taro WeChat/Alipay 双构建及产物秘密扫描（weapp 30 文件、Alipay 27 文件）；执行 `npm run pilot:acceptance` 通过 11/11 项，覆盖双经销商、七角色、MQTT 重放、退款审批、结算访问和备份恢复。两项均使用模拟/隔离环境，不代表微信/支付宝发布审核、真实设备、真实支付、公网部署或生产恢复已验收。

补充订单路径容错（当前主干）：`e1fac23` 让 bookings/orders 详情复用安全的订单 ID 提取器，异常百分号编码不会触发 SPA 渲染异常；新增 bookings、orders 和跨资源路径回归。React 111 项测试、typecheck 和 production build 通过。

补充耗材经销商范围（当前主干）：`6d5285f` 让平台管理员在耗材工作区选择运营商，查询通过 `tenant_id` 限定设备、库存、历史和机型；从设备详情进入耗材子页时先按设备定位其运营商，再将范围带入库存和机型写操作。后端返回设备归属标识并覆盖平台管理员跨租户列表隔离；React 112 项测试、typecheck、production build，Go 全量测试和 vet 通过。

补充平台设备读取范围（当前主干）：`719b7d7` 统一设备列表、设备详情、MQTT 凭据和设备数据历史的范围规则：`super_admin` 未指定 `scope` 时默认平台范围，显式 `scope=tenant` 仍可收窄到当前租户；回归覆盖默认跨经销商读取和显式租户收窄。Go 全量测试和 vet 通过；实体设备和生产角色矩阵仍需验收。

补充照片交付平台范围与操作模态（2026-09-14）：`dbb3f2f` 为平台管理员增加运营商选择器，照片集合、保留策略、挂起/释放和清理请求统一携带所选 `tenant_id`；未选择运营商时不加载或写入照片交付数据，普通经销商继续使用当前租户范围。挂起原因和清理确认从浏览器原生 prompt/confirm 改为页面内模态窗口，保持取消、提交中和错误状态。React 112项测试、typecheck 和 production build 通过；PR [#136](https://github.com/qigao/photo-booth-admin/pull/136) 跟踪实现。真实 S3 清理、客户取片、角色矩阵和生产租户仍需外部验收。

补充服务中心平台范围与合并状态（2026-09-14）：`d4b1dc0` 将 Service Center 的列表、设备详情、保修、补给申请、状态流转和维修工单关联统一带入平台管理员选择的 `tenant_id`，未选择运营商时不读取服务数据；跳转 Operations 和帮助页保留范围。服务状态和运营商删除操作已在 PR [#137](https://github.com/qigao/photo-booth-admin/pull/137) 改为模态窗口，服务范围与 Go 回归测试在 PR [#138](https://github.com/qigao/photo-booth-admin/pull/138) 合并。#38 的真实硬件、支付、外部通知和生产恢复门槛仍开放。

补充设备/位置平台范围（2026-09-14）：PR [#139](https://github.com/qigao/photo-booth-admin/pull/139) 将平台管理员的 Locations/Devices 工作区改为先选择运营商，再按所选 `tenant_id` 读取地图、设备列表和位置汇总；地图登记设备时显式写入目标运营商，设备详情/打印设置链接保留该范围。Go station reads 只接受 `super_admin` 的显式 `tenant_id` 选择，普通经销商忽略客户端租户参数；回归覆盖两运营商读取隔离和注册归属。React 113项测试、typecheck、production build、Go 全量测试/vet 和根目录 401 项测试通过。实体设备交付与生产角色矩阵仍需外部验收。

补充订单/退款平台范围（2026-09-14）：PR [#140](https://github.com/qigao/photo-booth-admin/pull/140) 将平台管理员 Orders 页面改为先选择运营商，Overview 进入订单详情、返回列表、状态推进、退款申请/审核及异常退款补偿打印均保留所选 `tenant_id`；Go 订单详情/状态和支付退款/补偿接口对 super admin 的显式租户范围执行后端校验，普通经销商仍忽略客户端租户参数并使用会话范围。回归覆盖双运营商订单详情/状态、退款申请/审核隔离；React 114项测试、typecheck、production build、Go 全量测试/vet 和根目录 401 项测试通过。真实支付、实体打印和生产角色矩阵仍需外部验收。

补充 EU 公网 smoke（2026-09-14）：GitHub Actions 已停止/无法提供 runner 执行日志，因此从 EU 部署入口实际访问 `https://api.dev.my-photo.xyz` 与 `https://admin.dev.my-photo.xyz`，`/health` 返回200、前端首页返回200、同源 `/gateway/v1/auth/me` 与 `/gateway/v1/ws` 未认证边界均返回401；`/ready` 返回503 `not_ready`，表示服务可达但生产依赖尚未全部就绪。仓库内 EU 配置测试7/7、pilot 验收11/11通过；本地 checkout 没有 Docker 或生产 `.env`，未声称重建 Compose、真实证书/设备/支付和生产恢复已完成。

补充设备路径容错（当前主干）：`c4245cc` 让打印设置、生命周期和设备数据页复用安全的设备 ID 提取器，异常百分号编码不会让 SPA 渲染崩溃；新增异常编码回归。React 110 项测试、typecheck 和 production build 通过。

补充设备子页路由边界（当前主干）：`6f386f2` 统一从 `/devices/:id/...` 路径读取设备 ID，修复设备详情与耗材子页误把 `devices` 当作设备 ID 的问题，并覆盖 URL 编码 ID 回归。React 110 项测试、typecheck 和 production build 通过。

补充设备数据页（当前主干）：Go 新增 `GET /api/v1/operator/stations/:id/data`，按当前租户/设备范围分页读取 canonical `DeviceRecord`，支持事件类型、来源、类别和状态过滤；React 设备详情新增“数据历史”入口，原始 MQTT payload 留在设备专用页，不回流到 Overview/Analytics。回归覆盖租户隔离、分页、React 记录规范化和路由；Go `go test ./...`、`go vet ./...`、React 109 项测试、typecheck、production build 及根目录 401 项测试通过。真实设备上报仍需现场验收。

补充经营指标导航（当前主干）：`5b37fe9` 将独立 React Overview/Analytics 的确认收入、退款/净收和可营业设备卡片改为可访问链接，沿用当前后端快照的周期、币种、来源、门店及平台管理员运营商范围，分别进入订单、结算或运维明细；设备历史仍只从设备页进入。React 109 项测试、typecheck、production build 及根目录 401 项测试通过。浏览器全矩阵和真实生产数据仍需验收。

补充全局告警栏（当前工作树）：React 运维页不再平铺通知列表；顶部告警栏通过只读通知接口从同一租户范围读取未读数和最新通知，使用可关闭模态展示告警、分页浏览、标记已读并链接到位置范围内的运维页。平台管理员必须先在告警模态选择经销商，切换范围时先清空旧通知，读取、已读和跳转沿用同一范围，避免跨租户混读；外部通知渠道仍未配置。前端 typecheck/build 及 110 项测试通过，浏览器键盘/焦点和跨角色矩阵仍需补充现场验收。

## #39 P0: 经销商成员、固定角色与门店数据权限

实现与自动化入口：[src/permissions.ts](../src/permissions.ts), [src/member-routes.ts](../src/member-routes.ts), [src/platform-admin.ts](../src/platform-admin.ts), [test/permissions.test.ts](../test/permissions.test.ts), [test/dealer-access.test.ts](../test/dealer-access.test.ts), [test/memberships.test.ts](../test/memberships.test.ts).

| 编号 | 原验收要求 | 当前证据与未完成部分 |
|---|---|---|
| 39.1 | 直接创建独立用户账号、停用及门店范围管理（取消邀请制），所有编辑操作使用模态窗口；禁止移除最后一位负责人 | 真实Chrome已验证独立店员创建、创建弹窗Tab/Escape/焦点恢复、首次改密及密码不匹配；另已通过新经销商负责人初始密码登录、强制改密、旧密码401/新密码重登及外部工作区设备404；成员角色替换、停用和两个经销商的七角色资源矩阵已通过 Chrome；最后负责人保护仍以后台测试为证。 |
| 39.2 | 实现平台管理员、经销商负责人、门店管理员、运维、财务、店员、只读模板及明确权限矩阵 | `role-resource-matrix.test.ts` 在两个隔离经销商中为 owner/manager/operations/finance/clerk/viewer/refund_approver 检查设备、订单、结算和成员路径；平台创建与撤权弹窗也有 Chrome 证据。实体组织和生产账号仍待验收。 |
| 39.3 | 统一后端 authorize(actor, permission, resource) 与列表查询范围；覆盖 HTTP、HTMX、CSV、照片、WebSocket、MQTT 指令入口 | 后台入口有权限测试；Chrome已覆盖工单私有附件、取片访问、设备交接、Overview实时撤权和两个经销商资源路径。现有 MQTT/WebSocket ACL、导出、照片和跨归属回归均通过自动化，但逐项实体设备验收仍开放。 |
| 39.4 | 权限撤销后下一次请求生效，现有实时订阅立即重鉴权或关闭；后台任务执行时重新鉴权 | Chrome中Overview存量连接在撤销财务权限或会话后隐藏财务区域并清空净收值；成员停用及多个旧表单下一次请求被拒绝。`transfer-telemetry.test.ts` 已用真实 MQTT-over-WebSocket 与浏览器 live 连接验证完成交接后旧连接同时关闭，旧凭证不能重连；实体硬件仍待验收。 |
| 39.5 | 旧 admin 迁移为本 workspace 负责人，viewer 保留只读；不得自动授予平台管理员；保留可验证的备份恢复方案 | 迁移与恢复有演练证据；真实部署切换尚未执行。 |
| 39.6 | 跨经销商、跨门店、直接 URL、聚合计数、照片缓存、导出和实时推送均有越权回归测试 | 新增 Chrome 两经销商矩阵覆盖跨经销商订单 URL、隐藏门店、资源路径和停用后的现有会话；照片缓存、导出、实时推送的专项自动化也通过。生产数据和实体设备矩阵仍未验收。 |

补充39.1/39.4浏览器证据（2026-09-11）：两位负责人并发打开成员编辑表单后，一方先降权另一方；被降权者的旧停用/权限替换表单均403，唯一负责人和成员目录不变，也没有新增审计。自己的管理按钮/编辑弹窗不存在。Chrome重点1/1、Chromium成员与经销商UI12/12、成员后端4/4及类型检查通过。该场景验证HTTP即时撤权与自编辑入口保护；内部最后负责人计数守卫仍以后台测试为证，不扩大为完整角色矩阵验收。

补充 MQTT 角色切换撤销证据（2026-09-13）：`UpdateUser` 与 `UpdateUserRole` 在已有账号 principal 时均先调用 Flowie 删除旧身份，随后才写入新角色并生成新 principal；Flowie 撤销失败返回 502，数据库角色保持不变，避免旧 ACL 在后台继续有效。React 成员页不再用下拉框直接提交角色，而是通过确认模态提交，并在响应包含同步告警时显示“旧权限已撤销、等待新 ACL 重试”。`TestUpdateUserRoleRevokesAndReissuesExistingMQTTPrincipal`、`TestUpdateUserRoleRefusesWhenExistingMQTTPrincipalCannotBeRevoked` 随全量 Go 测试通过。该证据覆盖首选 Go 后端的远程身份切换顺序，仍不替代实际 broker、实体设备和全角色生产矩阵验收。

## #40 P1: 设备交付、激活与经销商归属转移

实现与自动化入口：[src/device-lifecycle.ts](../src/device-lifecycle.ts), [src/device-lifecycle-routes.ts](../src/device-lifecycle-routes.ts), [test/device-lifecycle.test.ts](../test/device-lifecycle.test.ts), [test/device-lifecycle-http.test.ts](../test/device-lifecycle-http.test.ts).

| 编号 | 原验收要求 | 当前证据与未完成部分 |
|---|---|---|
| 40.1 | 支持交付、激活、门店调拨、停用，操作在设备子页模态窗口完成 | Chrome 已验证调拨及交付→激活→停用→恢复的实际设备页入口/弹窗操作、原因/操作人历史、四个启停弹窗双向Tab与Escape焦点、390px及撤权旧表单403无状态更改。模拟心跳不能激活，停用使旧凭证失效，恢复不自动激活。激活成功使用认证后的隔离物理来源测试心跳，未经过实际broker/实体设备；物理验收仍开放。 |
| 40.2 | 跨经销商转移需有权操作的双方确认或显式平台权限，记录原因和交接结果 | Chrome 双会话已验证发起、接收确认与完成交接；接收方撤权后旧完成表单403且记录/原归属不变，完成后原设备页404而双方可看交接原因。平台覆盖及实体交接仍待验收。 |
| 40.3 | 历史订单固化成交时经销商和门店归属，历史照片不随设备转移；旧 S3 key 不重写 | 历史快照、旧归属隔离有测试；实际设备和照片交接未验收。 |
| 40.4 | 定义离线补报截止和归属判定，不能信任设备自报 workspace；无法归属事件进入隔离队列 | 归属与隔离队列有测试；物理断网缓存及交接补报待确认。 |
| 40.5 | 测试转移中断、并发转移、凭证失效、历史查询和离线补报 | 自动化失败/并发/凭证/历史覆盖存在；实际硬件中断演练未完成。 |

## #41 P0: 异常订单、出片流程与退款审批

实现与自动化入口：[src/order-workflows.ts](../src/order-workflows.ts), [src/workflow-routes.ts](../src/workflow-routes.ts), [test/order-workflows.test.ts](../test/order-workflows.test.ts), [test/workflow-http.test.ts](../test/workflow-http.test.ts).

| 编号 | 原验收要求 | 当前证据与未完成部分 |
|---|---|---|
| 41.1 | 列表支持异常类型、门店、设备、时间筛选；详情展示各环节状态、证据、责任人和下一步操作 | 异常类型/门店/设备/上海日期筛选及详情上下文已由浏览器验证。#99现已实现独立责任人、不可变更历史、对应操作人和基于证据/权限的下一步；Chromium及Chrome验证分配/清空/转交、并发旧表单、只读成员和提示状态变化。后端316/316、Chromium30/30、重点Chrome3/3通过；真实硬件与支付渠道验收仍开放。 |
| 41.2 | 补传、重打和退款使用独立模态窗口，携带幂等键、原因和审计；重打必须有硬件能力支持 | Chrome已验证补打剩余份数、退款申请/独立审批及请求重放；Print remaining copies关闭后返回原按钮焦点。异常退款新增明确确认模态，以及退款成功后的单次审计补偿打印模态。真实补打/补传、完整角色和其他命令模态仍待验收。 |
| 41.3 | 分离 refund.request 与 refund.approve，申请人不能审批自己的申请；校验剩余可退金额及并发退款 | Chrome已验证独立申请/审批、同请求重放不新增、2500→1500→0可退余额与输入上限/入口；异常退款必须由另一位授权成员勾选未决打印风险后审批，并跳过的仅是已明确记录的打印安全闸门；HTTP验证拒绝后释放额度。支付为后端模拟证据，真实退款渠道未接入。 |
| 41.4 | MQTT 上报金额与支付渠道确认金额分别展示；模拟状态不能作为真实退款或到账依据 | 来源隔离有测试；真实支付确认与页面展示未验收。 |
| 41.5 | 处理重复、乱序、迟到事件及执行超时；用模拟器覆盖付款后断网、打印失败和退款失败 | 乱序/重复/失败模拟有测试；异常退款要求原打印尝试先有终态且数量可核验，随后最多建立一条补偿打印尝试，设备回执会更新补偿状态并保留审计；真实设备断网/打印/退款失败未验收。 |
| 41.6 | 真实支付接入前明确渠道、商户模式、回调验签及退款接口；未接入时按钮明确为模拟 | 未配置真实渠道；商户模式、回调验签和退款接口仍需提供并实现/验证。 |

## #42 P0: 经销商对账、分成账单与结算记录

实现与自动化入口：[src/settlements.ts](../src/settlements.ts), [src/settlement-routes.ts](../src/settlement-routes.ts), [test/settlements.test.ts](../test/settlements.test.ts), [test/settlement-http.test.ts](../test/settlement-http.test.ts).

| 编号 | 原验收要求 | 当前证据与未完成部分 |
|---|---|---|
| 42.1 | 展示实收、退款、净收、费用、应结、待结和已到账；明确净收不是利润 | Chrome已验证模拟账单收款记录在独立核验前保持2000最小货币单位（CNY 20.00）待结、核验后归零；整数金额及来源隔离有测试。完整账单字段呈现与真实到账仍待验收。 |
| 42.2 | 按经销商、门店、币种和账期对账，未匹配、金额差异和重复记录进入差异队列 | 差异队列及门店范围有测试；实际渠道对账文件/回调尚缺。 |
| 42.3 | 规则按生效时间版本化，账单保存计算快照；已审核账单更正使用调整记录 | 版本规则/冻结账单/调整记录有测试；实际合同规则尚待确认。 |
| 42.4 | 默认 Asia/Shanghai、周一开始；退款按实际发生期计入，关联原订单；跨币种不相加 | 跨期退款、时区、币种有测试；真实账期对账未验收。 |
| 42.5 | 提供明细追溯、审核与账单导出；记录导出与结算变更审计 | Chromium/Chrome已点击财务审核冻结、标记待结和CSV下载，核对冻结账单金额/原订单、独立核验人及导出审计；撤销财务角色后旧链接403且不新增下载。使用隔离模拟账单，真实渠道和完整角色/跨经销商导出矩阵仍待验收。 |
| 42.6 | 手算样例覆盖跨期退款、部分退款、费用舍入、规则变更和重复回调；模拟账单不得显示真实到账 | 手算和模拟样例有自动化；模拟不得替代渠道重复回调验收。 |

## #43 P0: 可营业状态、设备告警与维修工单

实现与自动化入口：[src/operations.ts](../src/operations.ts), [src/operations-routes.ts](../src/operations-routes.ts), [test/operations.test.ts](../test/operations.test.ts), [test/operations-mqtt.test.ts](../test/operations-mqtt.test.ts), [test/operations-http.test.ts](../test/operations-http.test.ts).

补充通知计数证据（2026-09-13）：Go `operationNotificationsForVisible` 仍将返回列表限制为100条，但未读计数改为独立按当前租户、位置和用户读取记录统计，不再把第101条及更早的未读告警漏掉。`TestOperationNotificationUnreadCountIncludesRowsBeyondFirstPage` 使用101条通知、2条已读记录验证返回100条列表且未读数为99；Go 全量测试和 vet 通过。外部通知渠道、真实硬件故障和 broker 恢复仍待配置与验收。

补充通知分页证据（2026-09-13）：Go 运维接口新增 `notification_page`、`notification_page_size` 和 `notification_total`，在保持租户、位置和用户范围的同时支持历史通知翻页；React 运维页增加“较新通知/较早通知”导航，并在运营商或位置切换时回到第一页。回归测试验证101条通知的第二页包含最早记录、总数保持101且全量未读数仍为99；前端101项测试、TypeScript检查、production build、Go全量测试、Go vet和根目录400项测试均通过。

| 编号 | 原验收要求 | 当前证据与未完成部分 |
|---|---|---|
| 43.1 | 离线、打印机故障、相机故障、缺纸和上传异常有可配置阈值、去重、恢复与静默规则 | Chrome已验证从通知打开具体告警、确认操作人、静默原因/上海截止时间，以及四项阈值和门店静默保存；去重/恢复有后端测试，实际物理故障仍待验收。 |
| 43.2 | 数据过期或 broker 故障展示未知/数据中断，不把所有设备断言为硬件故障 | broker中断和未知状态有测试；实际部署故障监控未验收。 |
| 43.3 | 支持报修、指派、处理记录、附件及修复确认，操作均为模态窗口 | Chrome 已验证创建、指派、备注、PDF标记测试字节上传及逐字节下载、处理/修复/关闭/重开及历史保留；备注弹窗 Escape 恢复焦点，撤权旧表单与附件拒绝访问。其他角色组合和物理修复仍待验收。 |
| 43.4 | 首版站内通知；外部通知渠道另行配置，包含重试、去重和升级策略 | 站内重试/去重/升级有测试；外部渠道未配置且无送达证据。 |
| 43.5 | 测试持续故障、抖动、断网恢复、重复告警和跨门店工单权限 | 持续故障、抖动、恢复、范围有自动化；物理设备验证未完成。 |

## #44 P1: 耗材余量、补货提醒与更换记录

实现与自动化入口：[src/supplies.ts](../src/supplies.ts), [src/supplies-routes.ts](../src/supplies-routes.ts), [test/supplies.test.ts](../test/supplies.test.ts), [test/supplies-mqtt.test.ts](../test/supplies-mqtt.test.ts), [test/supplies-http.test.ts](../test/supplies-http.test.ts).

| 编号 | 原验收要求 | 当前证据与未完成部分 |
|---|---|---|
| 44.1 | 展示余量、预计可打印数量及低余量提醒，缺失数据展示未知 | Chrome 已验证未知初始状态、30/15 余量、15 份可打印及低余量状态；实际物理计数仍待验收。 |
| 44.2 | 更换、盘点和库存调整使用模态窗口，记录前后值和操作人 | Chrome 已通过容量配置、库存调整、更换与盘点模态，核对库存及历史前后值/操作人；手工重复提交缺陷 #76 已实现持久化重试保护、旧状态拒绝及并发/恢复回归，现场操作仍待验收。 |
| 44.3 | 打印失败、重打和重复事件遵循明确计数规则 | 消耗计数规则有测试；真实打印机失败/重打含义待确认。 |
| 44.4 | 测试重复上报、更换后迟到事件、计数器重置与耗材容量差异 | 重复/迟到/重置/容量差异有自动化；真实耗材样例待验收。 |

## #45 P1: 门店套餐定价与设备配置下发

实现与自动化入口：[src/configuration.ts](../src/configuration.ts), [src/configuration-routes.ts](../src/configuration-routes.ts), [test/configuration.test.ts](../test/configuration.test.ts), [test/configuration-mqtt.test.ts](../test/configuration-mqtt.test.ts), [test/configuration-http.test.ts](../test/configuration-http.test.ts).

| 编号 | 原验收要求 | 当前证据与未完成部分 |
|---|---|---|
| 45.1 | 编辑、发布确认、重试和回退均使用模态窗口，展示影响设备与变更差异 | Chrome 已验证草稿创建/编辑、2500分/3份差异及1台受影响设备、发布与重试，并比较3000→2500分后提交回退；回退目标与发布绑定分离，旧标签页重试409且意图不变。更多角色组合及物理生效仍待验收。 |
| 45.2 | 支持经销商默认值及门店显式覆盖；订单保存成交时套餐/价格快照 | 默认/覆盖与成交快照有测试；实际价格合同和终端显示未验收。 |
| 45.3 | 离线设备重连后拒绝过期指令，凭证和签名秘密不进入配置或浏览器 | 过期与凭证/秘密边界有测试；真实重连固件未验收。 |
| 45.4 | 仅在设备确认支持时提供回退；显示不支持的能力 | 已修复未声明能力仍显示回退入口的问题；HTTP/Chrome 验证不支持说明，以及同来源能力上报后窗口可用；实际硬件回退能力待确认。 |
| 45.5 | 模拟验证部分失败、乱序确认、重连、版本冲突和回退结果 | 部分失败/乱序/冲突/重连/回退已有模拟；不代表真实固件验证。 |

## #46 P1: 顾客取片、分享有效期与照片保留策略

实现与自动化入口：[src/photo-delivery.ts](../src/photo-delivery.ts), [src/photo-delivery-admin-routes.ts](../src/photo-delivery-admin-routes.ts), [test/photo-delivery.test.ts](../test/photo-delivery.test.ts), [test/photo-delivery-http.test.ts](../test/photo-delivery-http.test.ts).

| 编号 | 原验收要求 | 当前证据与未完成部分 |
|---|---|---|
| 46.1 | 顾客无需后台账号即可通过专属链接或二维码取片，不能枚举其他订单 | Chrome已验证店员创建120秒只读链接、一次展示秘密、匿名缩略图及双图模态切换；使用隔离图片读取器，生产S3取片仍待验收。 |
| 46.2 | 签名链接在授权后按需生成，默认短时有效；令牌到期或撤销后不能生成新链接，已签发链接保留其剩余有效期 | 按需签名及撤销/过期有测试和S3演示；实际生产配置未验收。 |
| 46.3 | photo.view/download/share/delete 分开授权，访问及删除记录审计且不记录令牌或签名 URL | Chrome已验证隐藏门店订单拒绝、只读链接无下载且下载请求404、撤销后访客页/预览404；真实下载/删除及其他角色组合仍待验收。 |
| 46.4 | 到期清理有预览、排除/保留标记、重试及审计；复用删除 tombstone 防止 MQTT 重放恢复 | Chrome已验证策略保存、保留标记阻止旧窗口清理409且无删除调用、解除保留、第二对象失败后pending及模态重试只处理未完成对象；使用隔离删除器，生产清理演练未执行。 |
| 46.5 | 明确缩略图缓存、原图和 S3 版本/备份的删除边界；以部署实际能力验收 | 缩略图/原图边界已说明；管理员查询无版本状态、生命周期未配置。3张演示照片跨主机备份/恢复及恢复副本清理已验证；本机备份仍保留，应用删除不会清除它，生产永久删除仍待验收。 |
| 46.6 | 测试过期、撤销、猜测限流、跨订单访问、删除中断与保留期配置边界 | 边界回归已有自动化；真实浏览器与部署策略仍开放。 |

## #47 P1: 经销商经营首页与门店收益比较

实现与自动化入口：[src/dealer-home.ts](../src/dealer-home.ts), [src/dealer-home-routes.ts](../src/dealer-home-routes.ts), [test/dealer-home.test.ts](../test/dealer-home.test.ts), [test/dealer-home-runtime.test.ts](../test/dealer-home-runtime.test.ts), [test/dealer-home-http.test.ts](../test/dealer-home-http.test.ts).

| 编号 | 原验收要求 | 当前证据与未完成部分 |
|---|---|---|
| 47.1 | 首页按角色和门店范围显示指标，无财务权限者不返回财务值 | Chrome使用预置支付/退款记录验证财务角色的20.00确认收入与99.00设备上报收入分离，WS退款后净收15.00，撤权/会话撤销后隐藏财务区域并清空净收值。其他角色和范围组合仍待验收。 |
| 47.2 | 日/周/月切换、币种、时区、数据来源及更新时间清晰，模拟数据单独切换 | 真实Chrome已验证日/周/月选择、提交保留与图表渲染，并修复筛选栏过高；币种/时区/来源组合交互仍需验收。 |
| 47.3 | 比较订单量、客单价、退款率、营业可用率及单机收入，定义分母和缺失数据处理 | 分母/缺失值和来源隔离有测试；实际图表可读性待验收。 |
| 47.4 | 指标点击进入已筛选订单/账单/工单，设备历史仍在该设备数据页 | Chrome已点击Overview成功退款链接，进入当天退款记录并显示5.00，再点击View order打开对应订单，随后进入该设备自身数据页。#102修复财务无photo.view时不显示订单详情的问题，并验证设备来源/币种、照片隔离及撤权/跨门店拒绝；另已由Chrome点击结算支持记录→精确UTC账单列表→目标账单，以及可营业状态记录→目标工单，验证读取不改变状态；#105另已接通并以Chrome点击Overview可营业状态入口至当天状态/工单；其他首页指标入口与跨币种/来源对照仍待验收。 |
| 47.5 | 地图只读；支持空数据、移动屏幕和权限不足状态，汇总与明细对账一致 | Overview财务区域390px无横向溢出、财务撤权隐藏区域并清空净收值已由Chrome验证；地图只读交互、空态及完整汇总明细对账仍待验收。 |

## #48 P2: 经销商补货采购、保修与服务中心

实现与自动化入口：[src/service-center.ts](../src/service-center.ts), [src/service-center-routes.ts](../src/service-center-routes.ts), [test/service-center.test.ts](../test/service-center.test.ts), [test/service-center-integration.test.ts](../test/service-center-integration.test.ts), [test/service-center-http.test.ts](../test/service-center-http.test.ts).

| 编号 | 原验收要求 | 当前证据与未完成部分 |
|---|---|---|
| 48.1 | 按设备展示保修起止、服务联系人和维修历史 | Chrome 已通过保修创建/修订模态与修订留存，关联工单显示保修版本 2；厂家保修真实性及其他角色呈现仍待验收。 |
| 48.2 | 补货申请、收货和取消使用模态窗口，保留数量及状态历史 | Chrome 已通过申请→确认→发货→收货与单独取消，核对 100 张纸/30 色带周期仅入库一次及完整状态历史；实际供应商交付仍待验收。 |
| 48.3 | 工单关联设备、保修和采购记录；不重复创建第二套维修状态机 | Chrome/Chromium已从补货申请卡片关联原有维修工单，核对保修版本2、采购修订与历史不变、工单列表不变，并点击进入原工单详情。候选列表排除隐藏门店工单及同设备不同来源工单；设备服务关联也有原有覆盖。更广的角色/跨经销商组合与实际维修仍待验收。 |
| 48.4 | 提供操作说明入口，验证跨经销商权限和重复提交 | Chrome 已点击说明入口、验证门店隔离与撤权 403；预先打开的重复收货表单返回 409 且库存不变。跨经销商有 HTTP 回归，浏览器矩阵尚未全部覆盖。 |

## #49 P0: 经销商试点上线、备份恢复与运行保障

实现与自动化入口：[src/recovery.ts](../src/recovery.ts), [src/health.ts](../src/health.ts), [src/health-history.ts](../src/health-history.ts), [src/deployment.ts](../src/deployment.ts), [test/pilot-acceptance.test.ts](../test/pilot-acceptance.test.ts), [test/pilot-load.test.ts](../test/pilot-load.test.ts), [test/recovery.test.ts](../test/recovery.test.ts).

| 编号 | 原验收要求 | 当前证据与未完成部分 |
|---|---|---|
| 49.1 | 完成 HTTPS/WSS、代理与 Cookie 设置、最小权限 S3 凭证和轮换验证，敏感信息不进入日志 | 应用HTTPS Origin/Cookie测试存在；当前演示环境已完成S3分离权限和真实轮换验证，旧凭证停用后拒绝访问。真实域名/TLS/WSS代理及生产范围仍待验收。 |
| 49.2 | 数据库备份和实际恢复演练覆盖迁移、订单、账单、权限和照片删除标记的一致性 | 有实际SQLite副本恢复及迁移、订单、账单、权限、删除标记演练；外部照片/秘密和真实切换仍独立。 |
| 49.3 | 健康检查与告警区分应用、broker、数据库、S3 和支付渠道故障 | 组件探测及本地持久历史已实现；本地已配置独立S3检查对象，并实测缺失/恢复状态持久化，核心服务及照片仍正常。支付适配、外部告警送达、进程/主机故障检测未验收。 |
| 49.4 | 记录经确认的设备数/并发目标、RPO/RTO，并按目标执行压力与恢复测试 | 参数化模拟工具已完成；2026-09-13 在 main `d2399c2` 用隔离目录运行 20 台设备、200 个订单、50 req/s，接受 201 个订单（含断线补报），吞吐 50.10/s、ACK P95 14.3ms、调度延迟 P95 15.3ms，备份/恢复验证 schema31。设备数/并发/峰值和 RPO/RTO 尚未获确认，因此该结果是本地模拟证据，不构成目标验收。 |
| 49.5 | 试点验收使用至少两个经销商、多个门店和全部角色；覆盖越权、断网补报、退款和对账 | 两个经销商/四门店/全部角色有HTTP/MQTT模拟；真实设备/浏览器/渠道试点仍未完成。 |
| 49.6 | 每项必需浏览器操作完成真实点击/键盘验收；支付及物理硬件验证未完成不得标记生产就绪 | PR #115提交fdb77a5的完整Chromium套件33项通过，新增交付/激活/停用/恢复场景在Chrome单独通过；PR #113的完整Chrome套件32项通过。具体范围及并发条件见浏览器验收记录，不将重点Chrome单测当作完整33项Chrome证据。剩余角色/操作组合、真实支付及物理硬件门槛仍开放，不能标为生产就绪。 |

## 下一步必须取得的证据

具体接入输入及对应实现/验收动作见[试点集成条件](pilot-integration-gates.md)。支付商户模式、设备能力和恢复目标尚无确认值；这些条件不由已有模拟测试替代。

1. 使用已接通的Playwright/Chrome继续逐页完成模态操作、焦点/键盘、窄屏、地图只读及图表切换；当前范围见[浏览器验收](browser-acceptance.md)。
2. 实际后台域名及代理拓扑、TLS/WSS连接和重连、Cookie及不可公开访问后端端口的证据。
3. 告警接收渠道及经过授权的送达演练；站内通知和本地健康历史不代替外部送达。
4. 实际支付渠道/商户模式/回调与退款接口资料，以及物理设备协议、能力和可用测试设备。
5. 已确认的设备/并发/峰值和RPO/RTO，按这些目标执行压力与服务恢复测试。
6. 生产经销商S3授权范围、独立照片备份恢复与永久删除边界；当前演示环境最小权限和凭证轮换已验证。

现有授权允许继续实现和提交草稿 PR；此清单不意味着已获准向外发送通知、合并或切换生产部署。

补充部署证据：通过已有 SSH 访问完成 [S3核查、应用凭证轮换及演示照片恢复](storage-acceptance.md)，确认分离动作和经销商前缀范围，实测越权拒绝、旧凭证停用，以及切换后的缩略图和照片预览。3张演示照片跨主机备份后恢复到独立目录，逐张校验并清理恢复副本；生产备份范围、计划和永久删除仍待验收。

### Additional browser evidence (2026-09-09)

The isolated Playwright suite now verifies location modal create/edit/discard/delete and immediate table freshness, device registration/detail modal edit/discard/delete, and member role replacement/deactivation against an already signed-in browser. Nine behavior checks plus the parent pass locally on installed Chrome. Two location defects were reproduced before their fixes: stale All locations rows and a repeated discard prompt after closing a focused dirty input. These are partial #39/#40/#49 evidence, not acceptance of the entire role/scope matrix or hardware workflows. See `docs/browser-acceptance.md`.

### Overview design revision (Issue #65)

Per user direction, the duplicate Dealer home landing is merged into Overview, detailed records remain on their own pages, and shared icon launchers open message/list dialogs. New window HTTP uses Alpine AJAX; MQTT/operations updates use scoped native WebSocket. Backend daemon owns test generation; visible source selectors and simulator buttons are removed. Financial source isolation remains an internal requirement. Prior browser evidence is superseded by `docs/overview-events.md` and the updated browser suite. External deployment/hardware/payment and full workflow acceptance gates remain open.

### Order and settlement keyboard correction (2026-09-10)

Print remaining copies and Verify receipt now restore their triggering button focus after Escape reopens detail. Both focused regressions failed before the fix and passed afterwards; full Chrome26/26 and build/typecheck pass. This does not close the complete keyboard, hardware or payment acceptance gates.


### Overview map access correction (2026-09-10)

Additional bounded evidence for 39.4, 47.5 and 49.6: real local WS scope/session revocation now clears open map popups, markers, lists and summary; stale HTTP responses cannot repopulate an old scope, including before the first WS snapshot. The browser scenario also verifies read-only marker/empty-map clicks, unpositioned status, 390px list layout, empty workspace and Locations-dialog Escape/focus. External tiles are blocked; no physical telemetry or full Leaflet keyboard claim. Current validation: full Chromium28/28, focused Chrome map test, 13 related backend tests and build/typecheck. See browser-acceptance.md for precise scope. Earlier baseline289/27 evidence remains attached to its own commit; it is not a full backend rerun for this change.


### Map popup keyboard correction — #95 (2026-09-10)

For 47.5/49.6, the browser scenario now verifies popup Escape/close-control dismissal and marker/list-launcher focus restoration, including 390px Show on map. On editable Locations, empty-point popup Escape returns to the map; the native editor retains focus for 12 forward Tab steps and returns to the marker after Escape. Chromium28/28, focused Chrome and build/typecheck pass; the earlier popup Escape exclusion is superseded only for these interactions. Full keyboard-boundary/screen-reader and wider #38 gates remain open.


### Order exception queue context (2026-09-10)

Additional evidence for 41.1/41.2/49.6: browser selections independently verify exception/location/machine/Shanghai date filtering and hidden scope options. Review/refresh and print-plan submission preserve filter context; resolving the matching exception reveals the filtered empty queue. A 51-order HTTP fixture verifies last-page success and stale-page/invalid-filter error handling. Full backend290/290, Chromium29/29, focused Chrome and build/typecheck pass; see browser-acceptance.md for the initial navigation timeout and final local-resource test scope. This does not close responsibility/next-step presentation, physical print or real payment acceptance.


## Order responsibility implementation (2026-09-10)

[Draft PR#101](https://github.com/qigao/photo-booth-admin/pull/101), implementation commit f3a6264, addresses #99 and the implementation gap identified in41.1: scoped assignment and append-only history are separate from command/payment/refund actors. Guidance uses backend admission previews, source-matched payment evidence and managed/legacy print safety. Independent refund review/rejection remains available while unsafe refund processing is held. Assignment grants no new authority.

Evidence: backend316/316, Chromium30/30, three focused installed-Chrome scenarios and build/typecheck pass. Schema26→27 rehearsal preserved69 existing business table hashes; schema26 restore and assigned schema27 restore/reopen passed. Local service now uses schema27; authenticated real order detail200, assignment modal and Escape focus verified without changing a live order. See browser-acceptance.md for precise scope and initial failures. #38 remains open: this is local/simulated acceptance, not real payment, hardware or production acceptance.


## Finance order-detail access (2026-09-10)

#102: the selected-order page previously rendered its only modal under photo.view, so a finance member with order.read could follow a supporting-record link without seeing the requested order. The new read-only modal exposes order facts independently from photo access. It labels the amount as device-reported and links to payment/fulfillment review; it does not imply channel confirmation.

Evidence: extended Overview finance browser regression first failed because Order details was absent, then passed in Chromium and installed Chrome. Full browser30/30, order backend9/9 and TypeScript checks pass. The fixture contains a private photo key and asserts no rendered key, image or photo request. It verifies exact device-data source,390px, both keyboard boundaries, Escape navigation, scoped order404 and revoked-reader403. Existing photo-viewer regressions remain passing. No schema/backend authority change or new real-payment acceptance claim.


## Supporting-record navigation (2026-09-10)

Additional47.4 evidence: the settlement browser scenario follows the rendered supporting-record link to the exact UTC bill list, reapplies filters without changing numeric boundaries, excludes a real second-location bill and opens the selected bill. Source/currency/date preservation is verified in URL/form values; location is additionally distinguished with actual bill data. The operations scenario records observations for both visible and hidden devices, reads without an explicit location filter as scoped operations, sees only the visible observation and opens its newest open ticket. It receives no analytics/device-history link. Ticket/bill snapshots and audit counts remain unchanged during those reads.

Full Chromium30/30, focused Chrome settlement/operations scenarios and TypeScript pass; independent review found no important issues. The readiness permission test was strengthened after review and rechecked in Chrome/fullChromium. Tests/docs only, no live-state changes. These begin at supporting-record URLs; they do not prove every Overview metric has an accessible entry link. Source/currency contrasting bill fixtures and real hardware/payment/deployment remain outside this evidence.


## Overview readiness entry point (2026-09-10)

#105 fixes the missing entry point after duplicate dealer-home removal: Ready for customers is now a native link to readiness observations for the current Shanghai day and server-selected source. It is supplied only with device.read. Existing event snapshots update the link after scope changes and remove its href on revoked permission/session termination. The stable readiness URL has no volatile asOf value, so idle WebSocket suppression is retained.

Evidence: failing unit and browser navigation reproduced before implementation; backend317/317, Chromium30/30, focused Chrome2/2 and build pass. The operations scenario now begins with the actual Overview link and reaches the expected latest open ticket, retaining hidden-device scope checks. Finance→operations→finance and session revocation browser paths verify link visibility and href removal. Local authenticated Overview→readiness click returns200/200 with simulation source and Asia/Shanghai. No business records were changed by verification; no schema change. Other homepage metrics, source/currency contrasts and real integration gates remain open.

### #107 Overview daily operating entries

Overview now exposes compact native links for today's exception-order count and today's recorded pending settlement. Both use the Shanghai calendar day, CNY and the server-selected source; the visible note explicitly excludes earlier periods. Exceptions reuse the reported-order cohort and current workflow classification. Pending settlement reads the existing ledger without synchronizing or creating bills. Each metric is omitted without its own permission; unavailable calculations/missing fee rules remain Unknown. WebSocket changes remove values and hrefs on permission/session revocation, and stable URLs preserve idle suppression.

Validation: backend 319/319, Chromium 30/30, focused installed Chrome 1/1, build/typecheck and independent review. Browser coverage clicks both Overview links, reconciles a CNY 20.00 recorded pending amount, excludes a hidden location's order, checks revocation and 390px overflow. The narrow screenshot was visually inspected. Backend tests distinguish Shanghai date/source/location, verify no reads write, reconcile detailed counts/amounts, and verify missing fees remain unknown. The first concurrently executed backend/browser run had two 5-second subprocess timeouts; the affected tests then passed 9/9 and the standalone backend run passed 319/319 without timeout changes.

Limits: this adds today's entry points, not historical date controls or an all-period backlog. No physical payment/hardware or production acceptance is claimed. Missing-rule browser presentation is supported by backend null coverage and shared client rendering, not a dedicated browser fixture.

### #109 Historical supporting-record filters

Supporting-record pages now open a native Filter records dialog with From/To, metric-scoped location choices, currency and timezone. Source and grouping are retained as hidden values. Submission resets pagination and removes the original asOf cutoff; today-payments/refunds submit to ordinary payments/refunds so historical dates are respected. The visible help explains full calendar days and the 366-day limit. Existing backend validation and authorization remain authoritative.

Evidence: backend 319/319, Chromium 31/31, focused installed Chrome 1/1, build/typecheck and independent review. Browser coverage starts from a today's-payment URL, filters to a historical USD order in one permitted location, excludes contrasting currency/location records, changes its inclusion by switching UTC/Shanghai, and rejects a stale form after finance permission is revoked. It verifies no filter-driven audit writes, scoped options, reversed dates, 366/367-day boundaries, future UTC dates, Tab wrap, Escape/focus return and 390px overflow. The mobile dialog screenshot was visually inspected. The 366-day/future additions were run in the final focused Chrome check after the full Chromium run.

Limits: the actual historical refund-form submission and timezone-midnight future-limit boundary do not yet have dedicated browser fixtures. This does not implement new operating charts, an all-period backlog, real payment/hardware integration or production acceptance.

### #111 Business performance within Analytics

Analytics now has Device reports and Business performance views. The new /analytics/business entry uses confirmed-flow and historical-readiness calculations without restoring /dealer or adding order/photo/device-history rows to Analytics. It offers period receipts/refunds/net, distinct paid orders, average order value, cohort refund rate, revenue per earning device, location comparisons and historical serviceability/coverage. Filters use the shared modal; Day/Week/Month preserve dates, source, location, currency and timezone. Source remains hidden and report updates are explicit snapshots.

Evidence: backend 323/323, Chromium 32/32, focused installed Chrome 1/1, full build/typecheck and independent whole-branch review. Browser clicks the actual Analytics view link, verifies trend and location chart series, checks partial-refund/distinct-order denominators, changes UTC/Shanghai buckets, filters a real contrasting USD/location fixture, follows location/readiness supporting links, verifies 50% serviceability from recorded busy/blocked intervals, and tests unknown denominators and next-request revocation. The modal has direct Tab/Escape/focus coverage here. Desktop/390px/observed-readiness screenshots were visually inspected; wide tables scroll with keyboard focus. Positive coverage below 0.1% displays <0.1%, not 0.0%.

Four new HTTP tests cover invalid input, physical/simulation distinction, financial omission, foreign/unrelated location rejection, escaped hostile labels and read-only business snapshots; combined focused business/dealer HTTP run passes 6/6. Mixed per-permission scope tests use an isolated scope-resolver override because current fixed roles share location sets; they are not presented as real-role browser evidence. The malicious </script> fixture reproduced and verified the fix for an initial chart-JSON escaping defect.

The first full browser run had initial-load timeouts in existing audit/refund scenarios. Both passed individually and full browser rerun passed 32/32 without changing their code or timeouts. Final presentation changes (wide tables and tiny positive percentages) were then exercised in focused Chrome, not another full suite.

Limits: this is generated/isolated channel evidence and backend simulation, not real provider or hardware acceptance. All-period backlog, remaining role/resource combinations and production acceptance remain open. The page is an aggregate snapshot, not a live financial subscription. Current schema remains 27.
# 2026-09-10 — Business analysis live acceptance follow-up

The local daemon workload exposed unnecessary full-order evidence reads while counting exceptions. A shared status classifier now omits consumable history and detail timelines from counts while retaining full order-detail evidence. On the live data, one workload read improved from 1,249 ms / 1,264 orders to 217 ms / 1,267 orders; this is local evidence only, and cost still grows with order count. Backend 324/324 and build passed. Chrome full suite passed 32/32 with concurrency 2; the unrestricted parallel run first had two initial-navigation timeouts (photo claim/service center), retained in the acceptance record. Real local Chrome navigation from Analytics to Business performance to Week returned 200 throughout, with ECharts initialized and no 390px page overflow, both with and without external-font blocking. Existing daemon/database configuration was preserved and temporary sessions revoked. #38/#47 remain open for outstanding broader acceptance.

# 2026-09-13 — Deterministic installed-Chrome acceptance

The unrestricted installed-Chrome browser run reproduced four initial-navigation/dependent-load timeouts (25/29 passed). Dealer navigation, overview finance, overview map and order responsibility each passed in isolation. A full serial run with the same executable passed 39/39 in 199 seconds. `npm run test:browser` now uses `--test-concurrency=1`; `test:browser:parallel` remains available for diagnosing local resource contention. No product timeout or assertion was changed. This improves repeatability of the browser gate but does not establish physical, provider, public HTTPS/WSS or production recovery acceptance; #38 remains open.

The focused `role-resource-matrix.test.ts` then passed 1/1 in installed Chrome. Across two isolated dealer workspaces it checks all seven assignable roles against device, order, settlement and member paths, visible/hidden location order scope, foreign-dealer isolation and an already-open session after member disable. This strengthens #39 browser evidence but leaves physical connection revocation and the remaining resource combinations open.

After adding that matrix, the default serial installed-Chrome command passed **40/40** in 209 seconds. The earlier 39/39 run remains recorded as the pre-matrix baseline; no failed browser assertion was hidden by the change.

The focused `business-matrix.test.ts` then passed 1/1 in installed Chrome. Two independent owners see only their own Analytics business totals and supporting records; CNY, USD, simulation-source and empty date selections retain their explicit states. A location-scoped finance member can read the report while operations is denied. This strengthens #47 software evidence; real provider reconciliation and production data remain open.

The full default serial installed-Chrome suite after this addition passed **41/41** in 213 seconds. The new test is included in that total; prior 40/40 evidence remains a pre-matrix baseline.

The full default serial installed-Chrome suite after the Service Center matrix passed **42/42** in 219 seconds. This was the pre-follow-up baseline; supplier integration and physical delivery remain outside browser evidence.

The focused `service-center-matrix.test.ts` passed 1/1 in installed Chrome. Two workspaces retain separate warranty, replenishment and repair-ticket records; owner/manager/operations can read their own records, while finance/clerk/viewer/refund approver receive 403, and direct foreign device/ticket/location URLs return 404. This strengthens #48 browser evidence; supplier integration and physical delivery remain open.

### #134 / PR #135 — Go/React print-aware refunds and compensation

PR [#135](https://github.com/qigao/photo-booth-admin/pull/135) brings the controlled refund/compensation path to the preferred `web-backend` + `web-frontend` stack. Normal refunds stay pending for independent approval and are blocked while MQTT print evidence is active or copy totals are unknown. Exceptional refunds require a separate requester/approver and persisted risk acknowledgement. After a processed exceptional refund, one idempotent compensation attempt can be queued through the device outbox; MQTT fulfillment receipts update its terminal status. Go order detail returns the safety reason, fulfillment counts, refund requests and compensation attempts, and the React order detail manages all operations in modal dialogs.

Local evidence: `go test ./...`, `go vet ./...`, `npm run typecheck`, `npm test -- --run` (96/96), and `npm run build`. This closes the implementation parity issue #134. It does not close #38 or #67: provider verification, physical printer behavior, real MQTT deployment, public HTTPS/WSS, external alerting and production recovery remain open.

### Current serial browser revalidation — 2026-09-13

The full `npm run test:browser` command passed **43/43** with installed Chromium in 177 seconds. This includes the current device, location, role/resource, analytics, service-center, settlement, supplies and photo-delivery flows. It is local browser evidence only; physical hardware, provider callbacks, public HTTPS/WSS, external notification delivery and production recovery remain open.

### Leaflet map gesture acceptance — #14 / #16 (2026-09-13)

The focused installed-Chromium pair `overview-map.test.ts` and `map-editing-acceptance.test.ts` passed 2/2. The first keeps Overview read-only and verifies marker/list status, scope revocation, keyboard popup handling and narrow layout. The new scenario exercises the editable Locations map with an address-search failure and success response, draggable pin movement, keyboard latitude/longitude edits, denied browser geolocation feedback, modal discard and no unintended writes. This supplies the previously missing browser evidence for the local map interactions; provider availability and physical deployment remain outside the test.

### Independent deployment artifact smoke — 2026-09-13

A Go server started from `web-backend` with temporary SQLite/content paths;
`GET /health` returned HTTP 200 and unauthenticated
`GET /api/v1/auth/me` returned HTTP 401 with the stable JSON auth error. The
Vite production preview served the SPA index with HTTP 200. The temporary
directory was removed and no production data or credentials were used.
Flowie/MQTT was intentionally unconfigured, so broker/ACL, provider, native
package and public HTTPS/WSS acceptance remain external gates.


