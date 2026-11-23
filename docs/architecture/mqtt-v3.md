# MQTT v3 接入

三端 MQTT 边界已使用 v3；Topic、MQTT 身份与 ACL 不变。字段契约见设备仓库 `Retro/mqtt-protocol-v3.md` 与 `Retro/mqtt-v3.schema.json`。

`kind/name` 使用封闭注册表，未知名称或名称与 kind 不匹配时直接拒绝。新增名称必须同时更新设备端 C++ codec、后台 Go codec、管理前端 TypeScript parser 和 `docs/architecture/mqtt-fixtures.json`。核心副作用命令还在三端共同校验：`order.create` 要求 `order_id/amount/currency/photo_count`，其可选 `photo_ids` 长度必须等于 `photo_count`；`print.submit` 要求 `order_id` 和非空 `image_ids`。重复图片 ID 表示重复打印份数，不做去重。

- Camera：action 用户操作、command order.create、event 本地应用事实、telemetry 状态观测。
- Backend：result order.create 使用原请求 reply_to；确认支付后在同一事务保存支付事实与 Trident print.submit。固定 order_id/image_ids，重复 ID 表示多份。
- Trident：生成缩略图并上传图片，发布照片清单及上传事实；执行 print.submit 并发布 result。
- Backend：完成业务持久化/S3 检查后 ack。ack 不等于执行成功；uncertain 独立保存，不重印；迟到 accepted 不覆盖终态，冲突终态拒绝。
- 独立打印机履约命令使用 print.fulfill 扩展，接收端也需升级；Camera 不处理它。资源 package_sync/photo_templates.sync 已明确拒绝，不再发送。

内部 outbox、领域快照仍沿用现有结构；发送 adapter 用 outbox CreatedAt/ExpiresAt 生成固定 wire。重试不修改时间、期限与内容。记录表保存 v3 原文，前端 realtime/trace 能显示 v3，也保留历史记录展示。

## Web 设备管理

设备管理、发布包、定价发布与消息记录分别从主导航进入。上传核验和设备下发各自独立，因为同一版本可部署到多台设备。发布包目录只提名版本，设备列表的更新弹框按既有运维权限、型号、平台和目标重新核对后才提交。定价继续用已保存方案生成 `pricing.update`。平台设备视图跨运营商读取，运营商设备视图按登录会话隔离。

后台继续使用已有发布包记录和运维端点。列表按型号先筛选再分页，进入单包下发时只查指定包，避免遍历设备和历史包。背景 ZIP 沿用上传、核验及签名流程，新增 `software-uploads/background/` 前缀。旧媒体包仍可从设备运维选择。回滚可恢复旧 Web/Go 镜像，保留包、对象和 outbox 记录。MQTT 主题、命令名称和消息形状沿用 v3 契约。

设备行的 Windows、应用、打印和更新按钮分别打开操作弹框。机器状态来自持久心跳和最近的成功回执，应用与队列状态保留目标和回执时间。Windows 电源回执与心跳、`os.status` 的 `boot_id` 分别显示，便于人工核对。实际操作由管理员确认后发送。

操作弹框沿用机器运维的参数和授权检查。提交后按操作 ID 查询 outbox 回执，在列表中更新对应图标。列表读取每台设备所属运营商下最近一条持久操作，恢复尚在处理或已结束的状态。运行历史、完整回执、故障和 MQTT 上报在设备数据页查看。

网页「设备资料 → 设备信息」通过 `/api/v1/operator/stations/{id}/maintenance-access` 读取和切换远程运维状态。GET 返回 `enabled` 和 `can_manage`，PUT 接受 `enabled`，并校验同运营商的设备管理权限。写入事务只设置 `config.retro_maintenance_enabled` 并记录审计。缺少该字段时由存量白名单决定是否启用，显式停用暂停全部远程运维命令。

Trident 在 v3 心跳的 `data.maintenance_commands` 中报告执行器和目标，后台使用当前 MQTT 身份对应主题上已持久化的最新心跳。单独维护手填白名单容易与终端配置脱节。直接信任设备上报会绕过运营商限制，因此已有白名单时取二者交集，显式启用且无白名单的设备才使用完整报告。报告为空或无效时暂停运维，缺少报告的旧客户端沿用原白名单或显式启用时的 `os.status`。后台在接收请求和发布前检查当前能力和权限。短暂离线时使用最后已知能力，命令继续受现有过期和回执规则约束。

Web 与现场小程序的运维 GET 增加 `mqtt_ready` 和 `capability_status`，分别表示设备 MQTT 身份同步状态及报告状态。四类设备行入口继续复用现有参数校验和回执。资源更新仍按包类别、型号、平台与权限筛选。新版 Trident 只上报当前已有执行器的资源更新。

升级可先更新后台，再逐台升级 Trident。回滚前暂停新运维并核对在途操作，旧后台和旧终端沿用原白名单，已保存的开关、目标和 outbox 记录可保留。回滚到不识别开关的后台前还需核对已停用设备的有效白名单。

## 部署与回滚

### MQTT 恢复与订阅就绪

MQTTService 拥有当前 client、期望订阅和已应用订阅。连接/订阅操作由同一互斥锁串行执行；
回调只对匹配当前 client 的连接失效生效，不能提交旧连接的状态。业务 readiness 需要
连接和全部期望订阅均确认；仅 TCP/CONNACK 成功不足以宣称消费者可用。

每个服务最多一个恢复 goroutine，容量为 1 的唤醒通道合并重复故障通知，不积压 payload。
网络断开、心跳超时、截断包和服务暂不可用使用 5～30 秒退避；认证、证书、协议与订阅拒绝
保留明确错误，等待配置修复/人工重连。连接及整轮订阅均有 10 秒截止时间；订阅超时淘汰
当前连接，避免迟到 SUBACK 或遗留 token 影响下一轮。Close 取消等待并停止恢复任务，
再释放客户端；不新增跨重启消息队列。

订阅拒绝必须检查 Paho SubscribeToken.Result 的逐主题返回码。替换订阅仅取消移除的主题，
保留期望集合供恢复使用；部分成功不算 ready。只有完整就绪后才通知 outbox 恢复发送。
这保持现有 wire 协议和认证边界；回滚恢复旧镜像即可，保留 outbox/订单去重记录。

### 订单准备失败回传

后台对已认证、通过 v3 校验的 `order.create`，将准备失败保存为持久 outbox 的
`result order.create`：`reply_to` 指向原请求，`data.status=failed`，附带 `order_id`
和 `error.code/message`。`NO_PAYMENT_CHANNEL` 表示没有可用配置，
`ORDER_CREATE_FAILED` 表示订单校验、数据库或支付入口准备失败；内部细节只留后台日志。
选择复用现有失败结果，避免伪造成功但空二维码的结果，也避免客户端只能依赖超时。
已经提交 `order.ready` 后的支付完成故障不再发送互相矛盾的订单失败。

固定失败 ID 为原请求 ID 加 `:failed`。重复命令复用失败结果，即使后来启用 dummy
也不得自动创建购买。新业务应使用新订单和命令 ID。Camera 匹配当前订单后立即停止等待，
走既有失败结束重置并显示原因。dummy 仍先创建正常订单及支付入口，再走正常支付成功事务，
不修改选片、价格、打印或结束规则。

此次不改变 wire schema 或名称注册表。应一起更新后台与 Camera；旧 Camera 会忽略
失败结果并继续等超时。回滚保留订单、支付、outbox 去重记录；只禁用对应 dummy 账户，
不要用早期全库备份覆盖运行后新订单。回归覆盖无渠道、内部错误脱敏、跨设备订单拒绝、
失败重投不变成购买、客户端重复/迟到隔离及 dummy 与真实支付共用成功路径。

跨 MQTT 大版本迁移时，后台、Camera、Trident 必须成组升级，网络入口不猜测版本、不双发新旧打印命令。部署前停止新业务，排空或对账旧 in-flight 消息和设备 journal，保留去重记录。回滚同样先停止新业务并对账，不删除 journal，不重新生成打印 ID。

Camera 跨重启通用 outbox、支付 snapshot/gap 恢复、非打印管理命令统一持久 journal 尚未新增。支付 version 沿用每 payment 的领域版本。打印 claim/replay、照片阶段恢复与后台事务继续有效；不宣称 exactly-once，spooler_submission 只代表提交成功。

Go 测试覆盖 v3 六类消息、严格字段、支付事务、稳定重放、ACK、uncertain/迟到/冲突结果；C++ 覆盖支付解析、命令 ingress、打印 journal 与图片交付；前端先通过 v3 parser 验证 realtime payload，再执行展示及稳定 ID 去重。Go 与 TypeScript 测试读取同一份 `mqtt-fixtures.json`，设备端以同组合法/非法向量验证。现场 broker/RustFS/打印机联调不能由单元测试替代。
