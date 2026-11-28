---
name: frame-admin-business
description: 维护 Frame Admin 的 BSI 业务入账、订单与支付历史、经营分析、运营商权限和结算数据库迁移。用于修改 Admin API、业务报表或 Portal 到 Admin 的业务事件交付。
---

# Frame Admin 经营系统

先读 [Admin AGENTS.md](../../../AGENTS.md)、[交接记录](../../../HANDOFF.MD) 和 [BSI 提供方契约](../../../web-backend/README.md#bsi-provider-for-iotportal)。

## 定位改动

- 外部事件和报表契约从 [BSI 服务](../../../web-backend/internal/bsi/orders.go) 与 [事件写入](../../../web-backend/internal/bsi/events.go) 查起。BSI 在 Gin `/api/v1` 别名之前接管其路由，普通 `/health` 仍走进程存活探针。Portal 按 API HTTPS origin 发现服务。
- 经营和账号权限核对 [运行路由](../../../web-backend/cmd/server/main.go)。后台报表使用本地经营表，普通订单页面只读。当前 Go 运行时拥有 PostgreSQL 业务数据，使用历史设备和门店标识时只读归属字段。设备状态、支付执行与 MQTT 走各自所有者。
- UI 修改从 [路由入口](../../../web-frontend/src/App.tsx) 对照 API 和角色可见性。按 [前端说明](../../../web-frontend/README.md) 验证页面。不要从旧设备页面或旧小程序测试推导生产路由。

## 维持 BSI 与财务约束

1. 区分查询键与写事件键，校验来源、租户、分组、描述符修订、事件 schema 和金额小数单位。新增或修改对外字段时同步 Provider 描述符和 Portal 发布的源及目标 schema。已发布描述符修订保持不可变。
2. 在同一事务写入业务事实和事件接收凭据，提交后返回 `204`。同事件同内容可重放，冲突返回 `409`。确认支付先关联订单，退款先关联支付，并核对金额、币种和上限；事实先后倒置按契约返回可重试的 `503`。
3. 新字段需要覆盖已有 PostgreSQL 表的显式启动迁移。检查 [迁移入口](../../../web-backend/internal/database/db.go) 和旧表测试，避免只用从零 `AutoMigrate` 来证明升级正确。
4. 改动读、写或统计时运行 `web-backend` 的 BSI/相关业务测试，随后运行 `go test ./...` 和 `go vet ./...`。若同时改 Portal 源描述符和投递，验收真实描述符发现、匹配发布、HTTPS 投递与 Admin 查询。说明测试使用 SQLite 夹具还是实际 PostgreSQL。
