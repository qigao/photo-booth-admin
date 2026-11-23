# RustFS API 接入

## 已实现的边界

Go backend 的 `mqttsync.SyncPrincipal` 在 Flowie 创建或确认凭据后调用 RustFS 原生 IAM API。`MQTTPrincipal.Password` 是凭据的唯一事实源：RustFS access key = MQTT username，secret key = MQTT token；不截断、不派生、不另发密码。签名使用 Apache-2.0 的 AWS SDK for Go v2；SDK 类型仅存在于适配层。

配置使用进程环境变量，修改后重启服务。后端只接受 `STORAGE_DRIVER=s3`；缺少 RustFS 配置时启动失败。上传与下载由客户端直接访问 RustFS。后端负责鉴权、元数据、签名 URL 和对象校验。软件 ZIP 入库时后台流式读取对象计算 SHA-256。

```dotenv
RUSTFS_ADMIN_SYNC_ENABLED=true
RUSTFS_ADMIN_ENDPOINT=https://s3.example.com
RUSTFS_ADMIN_ACCESS_KEY=backend-iam-manager
RUSTFS_ADMIN_SECRET_KEY=<server-side-management-secret>
RUSTFS_ADMIN_TIMEOUT=10s

STORAGE_DRIVER=s3
S3_ENDPOINT=https://s3.example.com
S3_ACCESS_KEY=backend-photo-service
S3_SECRET_KEY=<server-side-storage-secret>
S3_BUCKET=gallery
PRESIGNED_GET_TTL=30m
PRESIGNED_PUT_TTL=10m
```

签名 region 读取现有 MQTT business domain。S3_ENDPOINT 必须能被浏览器和小程序访问；小程序需要配置相应下载/图片域名。生产环境使用 HTTPS。管理凭据需具有 CreatePolicy、CreateUser、DeleteUser 权限；数据服务凭据按部署授予所需存储桶读写权限。服务端凭据不返回给前端。

`S3_BUCKET` 仅是现有图库普通 key 的默认桶，不改变 Camera 的 bucket=order_id 约定。存储适配器同时支持显式 `s3://<order_id>/<key>`。Trident 通过 `photo.prepare` 申请订单桶，由 Go 服务的 S3 凭据执行 CreateBucket；普通图库默认桶由部署配置。数据服务凭据只需约定范围内的 CreateBucket、HeadObject、DeleteObject 及签名所需权限，文件 PUT/GET 由客户端使用签名 URL 或自身凭据完成。

## 共用升级包与私有照片

平台应用 ZIP、模板和屏保可由各代理商共用同一个 S3 对象。代理商管理员登录后台后可查看平台已入库的软件 ZIP，并通过短期签名链接下载。模板和屏保由平台以 `visibility_scope=global` 发布，进入 `ready` 后可用于授权设备。后台验证代理商对目标设备的权限及设备支持的操作，再签发下载 URL。共享包的上传和发布按平台权限管理。既有代理商自有包按所属代理商授权，切换媒体包的共享范围沿用现有发布入口，无需迁移对象键。

订单照片的缩略图和原图都从订单 bucket 读取。Trident 的 S3 写权限限定在本机前缀。客户通过已授权相册取得短期读取链接。管理端通过订单权限读取，软件和资源目录只查询对应的包记录。

## 同步顺序和失败状态

```mermaid
sequenceDiagram
    participant API as Go 账号入口
    participant DB as MQTTPrincipal
    participant F as Flowie API
    participant R as RustFS IAM API
    API->>DB: 保存账号及 pending 状态
    API->>F: 确认 MQTT 凭据及 ACL
    F-->>DB: 持久化同一 token
    API->>R: PUT add-canned-policy
    API->>R: PUT add-user（username/token/status）
    API->>R: PUT set-user-or-group-policy（绑定策略）
    alt 两侧成功
        API->>DB: synced
    else 任一步失败
        API->>DB: error，保留账号和 token
        API-->>API: 返回错误，由既有同步入口重试
    end
```

RustFS 账号只允许 `s3:PutObject` 到 `ord-*/<client_id>/*`。不授予全桶读写、删除、建桶或管理员权限。客户端 ID 来自 MQTTPrincipal.ID，与 Camera 上报的 client_id 一致。网页和小程序仍先通过现有业务权限校验，再由后端签发临时 GET URL。

每次同步替换同名策略及账号，失败后通过既有同步入口重放，不生成新的 token。不提供跨 Flowie/RustFS 的原子事务：Flowie 成功、RustFS 失败时，MQTT 可能已可用，但总体状态为 error。删除先撤销 Flowie，再删除 RustFS；失败时保留本地记录以便重试。策略名称按 principal ID 稳定生成；删除账号后保留无绑定策略，不影响对象权限。

## 图片读取与渐进上传

已有图库和客户相册接口依赖 `storage.Storage`，选择 S3 后直接返回 S3 预签名链接，Web 和小程序不持有 S3 secret。Trident 生成独立缩略图，后端分别签发 thumbnail 和 pic 链接。旧图库没有独立缩略图时维持原来的原图展示。

Web 相册列表使用签名缩略图地址直接向 RustFS 加载图片。点击预览时请求 `GET /api/v1/images/:id/view-url`（仅有缩略图时加 `?variant=thumbnail`），点击下载原图时请求 `GET /api/v1/images/:id/download-url`；后者签名 `Content-Disposition: attachment`。两条接口先校验图库读取权限，只返回短期 URL，浏览器直接向 RustFS 发 GET，Go 不接收或转发图片正文。

image-mcp 保存每张生成原图并在返回通知前写入本地 TurboDB 任务库。Trident 独立 worker 生成缩略图，再顺序执行 prepare → 缩略图 PUT → 缩略图登记 → 原图 PUT → 原图登记；每阶段持久化，断线与重启后继续。CameraUploadSession 占用订单 ID，CameraPhoto 保存不可变对象清单；Image 的 ThumbnailStorageKey/StorageKey 仅在 S3 HEAD 核验后填充。

控制面复用 device-v2 `event` 和既有处理后 `record.ack`，不另建 HTTP 上传入口。三个事件为 `photo.prepare`、`photo.thumbnail_uploaded`、`photo.original_uploaded`；data 包含 order_id/photo_id/extension。photo_id 是本地原图文件名去掉扩展名；key 由后端和 Retro 同一规则确定：`<client_id>/<photo_id>/thumbnail.jpg` 与 `<client_id>/<photo_id>/pic<extension>`。客户端不能提交任意其他租户 key。

结算 `order.add_request.data.photo_ids` 是按选择顺序排列的照片 ID 数组，重复项代表多份；有该字段时数量必须匹配；允许缩略图上传前建立选片占位，后续核验后补齐链接。订单重放校验金额和选择不变；旧客户端没有该字段时维持旧路径。新建表及 Image.thumbnail_storage_key 列为追加迁移，不修改已有对象或原图格式。

小程序 `/albums/:id/photos/:index?variant=thumbnail|pic` 分别读取两种对象；默认 pic 保持兼容。只有缩略图时相册可以展示，但原图接口返回未就绪错误，打印 ready=false。Web 使用 thumbnail_url 和 original_ready 展示上传状态。硬删除/保留期清理会删除两种对象；CameraPhoto 保留删除标记，拒绝迟到登记复活图片。

```mermaid
flowchart LR
    C[Camera 生成请求与订单关联] --> I[image-mcp 保存原图]
    I --> J[(TurboDB 交付任务)]
    J --> R[Trident photo worker]
    R -->|prepare / uploaded records| M[MQTT adapter]
    M --> G[Go 认证设备与订单归属]
    G --> DB[上传会话 / 不可变 manifest / Image]
    G -->|CreateBucket / HEAD| S[RustFS]
    G -->|提交后 record ACK| R
    R -->|data plane: thumbnail then pic PUT| S
    W[Web / 小程序] -->|query + 用户权限| Q[图库 / 相册接口]
    Q --> DB
    Q -->|短期签名 URL| W
    W -->|GET| S
```

| 阶段 | 允许输入 | 前置条件/动作 | 失败状态 |
| --- | --- | --- | --- |
| 本地已保存 | photo.prepare | 认证 station、占用 order ID、固定 manifest、建桶 | 未 ACK，保留文件 |
| 桶已准备 | thumbnail PUT + photo.thumbnail_uploaded | HEAD 核验后创建 Image 缩略图视图 | 缩略图不可见 |
| 缩略图可读 | pic PUT + photo.original_uploaded | HEAD 核验后填充原图 key | 缩略图保持可读，原图未就绪 |
| 原图可读 | 同内容重复消息 | 幂等确认，不新增照片 | 不改变选择与身份 |
| 删除终态 | 迟到上传登记 | 拒绝，不复活 | 返回错误，不 ACK |

Retro 最多保留一个待确认阶段，默认在总 timeout_ms 内重发至多 sync_attempts=3 次，重用完全相同的 JSON（包括 timestamp/sequence），符合 DeviceRecord 的字节相等校验。原图 PUT 仍是单次有界请求；没有断电自动补传或历史扫描。超时可留下远端对象，但未登记对象不会向客户签发地址。停止通知唤醒 ACK 等待；S3 请求按配置超时结束。跨进程消息是 at-least-once + 幂等处理，不宣称 exactly-once。

本次仅用于测试环境，不迁移现有文件或业务数据。历史仅存在于数据库正文中的工单附件不会被自动转存；这些附件需另行处理，当前文件直读接口会拒绝它们。媒体包上传完成只校验对象大小和 Content-Type，SHA-256 由客户端声明，Go 不会下载对象复算。

媒体包上传会话同时返回 ZIP 与可选 JPEG 缩略图的签名 PUT 地址；客户端直传缩略图后在完成请求中设置 `thumbnail_uploaded=true`。后端 HEAD 验证缩略图并登记，预览接口仅重定向至 RustFS；未上传缩略图的包返回 404，不再解析 ZIP 自动生成。

## 验证与回滚

本地 HTTP 测试覆盖原生 API、SigV4 请求、完整 MQTT token、权限范围、失败停止、禁用、删除、取消及失败后相同 token 重试。S3 测试覆盖默认桶/订单桶、非 ASCII key、URL 有效期、非法引用、HEAD 与签名。Go API 及启动测试覆盖既有调用点兼容性。

回滚应用版本不自动迁移或撤销 RustFS 中的对象及账号；后端不支持通过 `STORAGE_DRIVER=local` 回退。生产联调需核对 RustFS API 版本、管理员权限、域名，以及浏览器、Trident 和打印设备的直传/直读能力。

接口依据：[RustFS IAM API](https://docs.rustfs.com/en/security-compliance/iam/policies)、[RustFS Go SDK 指南](https://docs.rustfs.com/en/developer/sdk/go)。

## Trident 部署与打印

三个 photo 事件仅接受已鉴权的 trident/event 来源。先升级 backend，再配套部署 image-mcp/Trident/Camera。Trident 从受管 image-mcp 配置读取 storage.output_dir，S3 配置仍来自受管 Camera。共享 storage.output_dir/.trident-delivery.db 由 TurboDB 管理，C++ vcpkg 不直接安装 sqlite3/sqlite-orm；Go GORM 数据库不变。原有历史图片不自动迁移或补传。

Backend 在确认支付成功的同一事务中持久化 print 命令，目标为订单原设备。命令携带订单固定的 image_ids，Trident 从 image-mcp 本地任务解析路径；不再依赖 Camera 发布打印请求。设备结果只在 Trident/Backend 闭环记录；Camera 不订阅或处理打印消息。支付状态、通知去重记录和打印 outbox 同事务提交或回滚；相同通知可在失败后重试，不会重复打印。打印提交不依赖 S3 原图就绪；submitted 不代表实际出纸。未确认命令在原 TTL 内重发；不确定结果禁止自动重印。
