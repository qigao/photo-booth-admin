# 订单异常与退款流程（#41）

> Simulation runtime retired: device simulator services, manual payment/refund simulation endpoints and demo CLIs have been removed. The descriptions below of those paths are historical. Go dummy automatic payment remains supported; test-only fixtures and historical records are retained.

> **Legacy rollback runtime only.** The MQTT examples in this historical
> document use the old Node topic shape. New clients and devices must use the
> canonical Go contract in
> [`architecture/mqtt-upgrade-contract.md`](architecture/mqtt-upgrade-contract.md);
> no Node-topic compatibility bridge is deployed.

实现入口为 `/orders/operations`，订单记录页提供导航。列表用于筛选和阅读；订单审核、补传、重打、退款申请、审批和模拟结果均在独立模态窗口中操作。设备详情的检查历史只展示诊断；订单指令在该订单审核窗口展示。

## 证据与授权

MQTT `order/payment` 仅表示设备上报，不能写入渠道确认收款。`payment_attempts`、`channel_payments`、`refund_requests`、`refund_events` 和出片回执分别保存，金额使用整数最小货币单位。模拟确认仅允许模拟订单，并明确标记，不调用真实支付或退款渠道。

`order.read` 控制列表和详情；`order.manage` 授予负责人和门店管理员，控制订单指令及模拟。退款申请使用 `refund.request`，审批使用 `refund.approve`，每次写入在事务中重新验证历史订单所属门店。申请人不能审批自己的申请。审批人需要订单读取授权与独立退款审批授权；该授权可叠加到财务角色。

退款申请预占可退额度。审核拒绝或执行失败释放额度；失败重试必须在同一事务中重新检查其他退款占用及已退金额。相同请求键只能重放相同请求，不能改变金额、原因或目标。成功状态依据支付处理器结果；当前界面的处理器仅为模拟，不代表资金已退。

## MQTT 出片回执

原有 `v1/{workspace}/devices/{device}/events` 上行主题增加 `fulfillment`：

```json
{
  "v": 1,
  "id": "event UUID",
  "type": "fulfillment",
  "orderId": "order UUID",
  "operationId": "operation UUID",
  "stage": "print",
  "status": "succeeded",
  "sequence": 2,
  "occurredAt": 1788940000000,
  "message": "Print completed"
}
```

示例 UUID 字段需替换为实际 v4 UUID。stage 为 capture/upload/print，status 为 queued/running/succeeded/failed。同一操作的序号递增，阶段不可改变。迟到或重复回执保留幂等语义，不能将终态回退为进行中。订单未到达时拒绝回执，设备须先重放订单再重试回执。

心跳可携带 `capabilities: ["retry-upload", "reprint"]`；旧设备默认无这些能力。补传和重打下行包含 `v/type/id/orderId/reason/expiresAt`，30 秒过期、不保留消息。创建和实际转发均验证操作者权限、设备能力、订单归属及模拟／实体连接类型。设备已迁移门店时拒绝对历史订单执行指令。

模拟器持久化 ack、result 和出片回执，在重连或重复投递时使用相同回执。模拟上传成功不会生成 S3 照片；模拟打印成功不会打印纸张。真实照片是否缺失以订单实际上传记录判断。

## 迁移与验收边界

迁移 14 增加工作流表、设备能力和订单指令元数据；旧诊断指令默认 type=diagnostic，原有订单与金额不被替换。升级前创建一致性 SQLite 备份；旧版本不能直接打开已升级数据库，回滚需停止服务并恢复对应备份。

真实支付仍需确认渠道、商户归属、回调验签、退款接口及对账凭证。模拟通过不能替代这项集成验收。浏览器键盘、焦点与响应式验收，以及物理补传／打印验收单独记录，未验证前保持 Issue 开放。


## Independent dealer payments (simulation only, #121)

The 2026-09-11 scope supports Alipay (`alipay`), WeChat Pay (`wechat`) and PayPal (`paypal`) as simulated channels. Each workspace/provider has a stable non-secret `sim-merchant:` identifier. The application does not collect into a platform merchant account. Existing settlement rules remain accounting rules and do not initiate platform money movement.

The backend daemon selects a stable channel from the order ID; there is no customer payment UI, frontend simulator selector, SDK or merchant secret. `simulatePayment` accepts an optional backend provider override. A confirmed order uses one channel/merchant (split tender is not supported); replay with a conflicting explicit channel returns 409. Currency is inherited unchanged from the order; simulation does not claim real-provider currency availability or exchange conversion.

Schema 28 adds nullable route/reference fields without attributing old records to a provider. New refunds snapshot all original confirmed payment IDs and the common route. Approval remains separate from requesting. Processing requires all original evidence to be simulated, amount coverage, matching dealer/route and printer safety; retries retain the refund reference. Multiple receipts on a single route share the existing order-level refundable balance, rather than simulating individual provider capture allocations. Legacy all-simulation refunds remain usable with an unspecified channel; mixed real/simulated evidence is refused. Legacy payment replays remain idempotent, but adding a newly attributed payment to an unattributed historical order is rejected.

The order-review modal displays channel, dealer merchant and payment/refund references with the evidence source. These are local simulation records, not verified provider callbacks. Health's real-payment adapter status remains `unconfigured`. Real merchant onboarding, payment signatures, callback verification and provider refund reconciliation require a separately authorized integration.
