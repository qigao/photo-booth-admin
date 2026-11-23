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

## 接收执行隔离

相机业务和 Trident 上传使用两个独立 worker。相机 worker 有普通事件与结算两个队列，结算包含完整选片快照，不依赖先前 `ui.transition` 或 `photo.select` 已被处理，因此优先处理 `kind=command/name=order.create`；每个队列保持 FIFO，连续 8 条结算后给普通队列一次机会。已经执行的任务不被抢占。上传保持 FIFO。

Paho 的有序回调只做有限的信封解析、复制和提交，不执行数据库、S3 或等待下行 PUBACK；否则一个上传超时或回调中的同步发布会阻塞支付方式回复。三个队列各最多 64 条，每条 payload 上限 256 KiB、topic 上限 65535 字节，最多两个正在执行的消息；不创建逐消息 goroutine。业务一致性仍由既有事务、事件 ID 和订单 ID 保证。

MQTT 传输 ACK 不等同于业务 ACK：业务处理成功后仍由现有处理器确认。队列满、消息过大或关闭时不发送业务 ACK，拒绝计数并限频记录；Trident 持久 outbox 重试，相机结算仍按现有超时失败路径返回，不声称相机具有持久重试。普通 telemetry 允许被后续状态替代。停止服务时关闭接纳，等待正在执行的处理器返回，释放未执行任务；这些任务没有业务 ACK。S3 和发布均保留有限超时。

该调整不改变 V3 wire 格式、配置或业务 ACK；回滚旧二进制即可，但旧版会重新出现上传阻塞结算的风险。验证覆盖阻塞上传时结算仍收到真实 Paho PUBACK、队列满、payload 所有权、FIFO 和关闭不执行待处理任务。

结算计时日志记录接收排队、业务处理、记录落库、支付方式准备、业务 ACK 和下行发布的等待时间；只记消息/订单 ID，不记录二维码内容或认证信息。支付方式准备与发送确认分别计时，不能把整个 handler 时长视为数据库耗时。

## 前端通知

运维通知先写入 PostgreSQL。新增成功后，backend 向对应运营商的 WS 客户端发送 `operation.notification` 事件。WS 消息是刷新提示，不是唯一数据源：

- 前端收到提示后刷新通知 HTTP 分页与未读数；
- WS 每次重新连接成功后也刷新一次 HTTP 数据；
- WS 丢包不会导致通知永久丢失；
- 底部状态栏可以立即显示新异常，同时通知弹窗保留完整分页列表。

## 大数据量边界

清理按有界批次执行，每个周期只输出汇总日志，不输出逐条 payload。若单表达到约 1000 万行、持续写入超过约 1000 条/秒，或批量删除产生不可接受的 vacuum/锁压力，再单独迁移为 PostgreSQL 按月分区；该迁移不属于本期。
