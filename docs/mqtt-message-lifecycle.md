# MQTT 消息生命周期与实时通知契约

## 范围

本期保持单 backend 架构，不引入 Redis、Kafka、NATS 或多实例协调。MQTT 负责设备上行与命令下行；PostgreSQL 保存业务事实和有限期诊断记录；HTTP 是前端查询真相源；WebSocket 只承担低延迟提醒。

## 消息分层

| 数据 | 用途 | 默认保留期 | 可靠性 |
| --- | --- | ---: | --- |
| `device_topic_traces` | MQTT 原始诊断轨迹 | 7 天 | 尽力记录；过期消息不落库 |
| `device_records` | 已接收的规范设备事件 | 90 天 | `event_id` 幂等；关键事件必须 ACK |
| `operation_notifications` | 可操作告警通知 | 180 天 | 落库后再通过 WS 提醒；HTTP 可补偿 |
| 订单、支付、退款、打印履约、设备当前状态 | 业务事实/投影 | 按业务规则长期保存 | 不由本清理器删除 |

默认值可通过 `MQTT_TRACE_RETENTION`、`DEVICE_RECORD_RETENTION`、`OPERATION_NOTIFICATION_RETENTION`、`MESSAGE_RETENTION_SWEEP_INTERVAL` 和 `MESSAGE_RETENTION_BATCH_SIZE` 调整。保留期必须是正的 Go duration；批大小必须有界。

## 关键事件 ACK

即使旧设备没有发送 `ack_required=true`，backend 也会为以下事件强制生成 ACK：订单、支付、退款、打印结果、设备命令结果，以及 fault/error/failed/offline/rejected/uncertain 类异常事件。心跳和普通状态上报仍可不要求 ACK。

服务端只在规范事件已经幂等落库且业务处理成功后 ACK；相同 `event_id` 与相同内容的重放会再次 ACK，不会重复执行业务副作用。

## 前端通知

运维通知先写入 PostgreSQL。新增成功后，backend 向对应运营商的 WS 客户端发送 `operation.notification` 事件。WS 消息是刷新提示，不是唯一数据源：

- 前端收到提示后刷新通知 HTTP 分页与未读数；
- WS 每次重新连接成功后也刷新一次 HTTP 数据；
- WS 丢包不会导致通知永久丢失；
- 底部状态栏可以立即显示新异常，同时通知弹窗保留完整分页列表。

## 大数据量边界

清理按有界批次执行，每个周期只输出汇总日志，不输出逐条 payload。若单表达到约 1000 万行、持续写入超过约 1000 条/秒，或批量删除产生不可接受的 vacuum/锁压力，再单独迁移为 PostgreSQL 按月分区；该迁移不属于本期。

