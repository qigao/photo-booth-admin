# MQTT v3 接入

三端 MQTT 边界已使用 v3；Topic、MQTT 身份与 ACL 不变。字段契约见设备仓库 `Retro/mqtt-protocol-v3.md` 与 `Retro/mqtt-v3.schema.json`。

`kind/name` 使用封闭注册表，未知名称或名称与 kind 不匹配时直接拒绝。新增名称必须同时更新设备端 C++ codec、后台 Go codec、管理前端 TypeScript parser 和 `docs/architecture/mqtt-fixtures.json`。核心副作用命令还在三端共同校验：`order.create` 要求 `order_id/amount/currency/photo_count`，其可选 `photo_ids` 长度必须等于 `photo_count`；`print.submit` 要求 `order_id` 和非空 `image_ids`。重复图片 ID 表示重复打印份数，不做去重。

- Camera：action 用户操作、command order.create、event 本地应用事实、telemetry 状态观测。
- Backend：result order.create 使用原请求 reply_to；确认支付后在同一事务保存支付事实与 Trident print.submit。固定 order_id/image_ids，重复 ID 表示多份。
- Trident：生成缩略图并上传图片，发布照片清单及上传事实；执行 print.submit 并发布 result。
- Backend：完成业务持久化/S3 检查后 ack。ack 不等于执行成功；uncertain 独立保存，不重印；迟到 accepted 不覆盖终态，冲突终态拒绝。
- 独立打印机履约命令使用 print.fulfill 扩展，接收端也需升级；Camera 不处理它。资源 package_sync/photo_templates.sync 已明确拒绝，不再发送。

内部 outbox、领域快照仍沿用现有结构；发送 adapter 用 outbox CreatedAt/ExpiresAt 生成固定 wire。重试不修改时间、期限与内容。记录表保存 v3 原文，前端 realtime/trace 能显示 v3，也保留历史记录展示。

## 部署与回滚

后台、Camera、Trident 必须成组升级，网络入口不猜测版本、不双发新旧打印命令。部署前停止新业务，排空或对账旧 in-flight 消息和设备 journal，保留去重记录。回滚同样先停止新业务并对账，不删除 journal，不重新生成打印 ID。本次没有执行部署或数据迁移。

Camera 跨重启通用 outbox、支付 snapshot/gap 恢复、非打印管理命令统一持久 journal 尚未新增。支付 version 沿用每 payment 的领域版本。打印 claim/replay、照片阶段恢复与后台事务继续有效；不宣称 exactly-once，spooler_submission 只代表提交成功。

Go 测试覆盖 v3 六类消息、严格字段、支付事务、稳定重放、ACK、uncertain/迟到/冲突结果；C++ 覆盖支付解析、命令 ingress、打印 journal 与图片交付；前端先通过 v3 parser 验证 realtime payload，再执行展示及稳定 ID 去重。Go 与 TypeScript 测试读取同一份 `mqtt-fixtures.json`，设备端以同组合法/非法向量验证。现场 broker/RustFS/打印机联调不能由单元测试替代。
