# Codex 指令

1. 使用第一性原理思考，先确认真实目标、约束和成功标准，不要套用惯例
2. 简单问题的直接回复，复杂的使用answer-me-with-html
3. 把踩过的坑写进项目的HANDOFF.MD文档，执行新任务时先查看HANDOFF.MD避免以前踩过的坑
4. 默认使用codex浏览器和chrome，需要控制vivaldi先问
5. 涉及上线、部署、生产环境的任务，将性能开销纳入设计和验收标准。
6. 涉及UI，Avoid unnecessary secondary labels and descriptions. Let the layout do the explaining

## 项目边界

Admin 负责经营统计、运营商与成员账号、订单与支付历史、结算对账。Go 服务通过 BSI 接收已确认的业务事实，React 工作区读取报表和历史。IoTPortal 管理设备、Flowie 和签名包；独立支付服务处理渠道回调，Portal 经 Flowie 向 Retro 下发支付结果。历史设备标识和门店字段用于旧订单归属。设备状态、GIS、MQTT 订阅、支付回调和设备命令由相应上游负责。

## 开工入口

- 先读 [HANDOFF.MD](HANDOFF.MD) 顶部的现行交接，再读任务所属源码和测试。历史条目用于查证旧版本，当前运行行为以实际入口和验收结果为准。
- 修改 Admin BSI、经营接口、财务入账或迁移时，使用 [frame-admin-business](.agents/skills/frame-admin-business/SKILL.md)。设备和供应商问题先按[系统边界](docs/architecture/independent-deployment.md)定位所有者。
- UI 入口在 [web-frontend/src/App.tsx](web-frontend/src/App.tsx)，旧链接和角色导航分别由 [routes.ts](web-frontend/src/routes.ts) 与 [legacyRoutes.ts](web-frontend/src/legacyRoutes.ts) 管理。改入口时一起核对真实 API、权限和直接访问深链接后的行为。
- 运行中的 Go 路由以 [cmd/server/main.go](web-backend/cmd/server/main.go) 为准。仓库中的旧 MQTT、支付执行和小程序代码含迁移资产与历史测试。测试中存在 handler 或模型只代表有相应的历史代码。

## 开发验证

| 改动 | 在对应目录运行 |
| --- | --- |
| Go 路由、入账、迁移、经营查询 | `web-backend/` 中运行 `go test ./...` 和 `go vet ./...` |
| Web 经营工作区 | `web-frontend/` 中运行 `npm test` 和 `npm run build` |
| 部署配置或仓库工具 | 根目录运行 `npm test`，需 Docker 的测试结果单独记录 |
| 导航、关键页面和废弃入口 | 使用根目录的 `npm run test:browser`，先按 [README](README.md#repository-tools-and-verification) 建立前端预览 |

本地联调使用独立数据库与存储账号。生产切换按 [EU 手册](deploy/eu/README.md) 执行；改到接入、认证、外部接口或历史数据时，在交付中写清兼容性和已实际验证的范围。更新现有 README 或 HANDOFF 中受影响的事实。
