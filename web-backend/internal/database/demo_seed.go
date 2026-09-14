package database

import (
	"fmt"
	"time"

	"github.com/besscroft/picimpact/backend/internal/models"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// DemoSeedSummary reports the stable records made available to admin list views.
type DemoSeedSummary struct {
	Operators       int `json:"operators"`
	Users           int `json:"users"`
	Devices         int `json:"devices"`
	Orders          int `json:"orders"`
	Payments        int `json:"payments"`
	Alerts          int `json:"alerts"`
	Tickets         int `json:"tickets"`
	ServiceRequests int `json:"service_requests"`
	AuditLogs       int `json:"audit_logs"`
}

// SeedDemoData upserts deterministic, non-login demonstration records. It is
// deliberately not called by server startup; the guarded seed-demo command is
// the only production entry point.
func SeedDemoData(db *gorm.DB) (DemoSeedSummary, error) {
	if db == nil {
		return DemoSeedSummary{}, fmt.Errorf("demo seed database is required")
	}
	now := time.Now().UTC().Truncate(time.Second)
	yesterday := now.Add(-24 * time.Hour)
	retentionDays := 30
	operators := []models.Tenant{
		{ID: "demo-operator-east", Name: "演示运营商·华东", Slug: "demo-east", Description: "用于平台管理界面评审的华东演示数据", RegionID: "cn-east", GroupID: "demo", BillingPlan: "growth", SubscriptionStatus: "active", SiteTitle: "华东影像站", BrandColor: "#2f5d50", CreatedAt: yesterday, UpdatedAt: now},
		{ID: "demo-operator-south", Name: "演示运营商·华南", Slug: "demo-south", Description: "用于平台管理界面评审的华南演示数据", RegionID: "cn-south", GroupID: "demo", BillingPlan: "starter", SubscriptionStatus: "active", SiteTitle: "华南欢乐拍", BrandColor: "#8a674a", CreatedAt: yesterday, UpdatedAt: now},
	}
	users := []models.User{
		{ID: "demo-user-east-admin", Email: "east_admin@demo-east.invalid", TenantID: operators[0].ID, Role: "admin", ContactName: "华东演示管理员", CreatedAt: yesterday, UpdatedAt: now},
		{ID: "demo-user-east-finance", Email: "east_finance@demo-east.invalid", TenantID: operators[0].ID, Role: "accountant", ContactName: "华东演示财务", CreatedAt: yesterday, UpdatedAt: now},
		{ID: "demo-user-south-admin", Email: "south_admin@demo-south.invalid", TenantID: operators[1].ID, Role: "admin", ContactName: "华南演示管理员", CreatedAt: yesterday, UpdatedAt: now},
	}
	lastSeen := now.Add(-2 * time.Minute)
	offlineSeen := now.Add(-3 * time.Hour)
	eastLobbyLatitude, eastLobbyLongitude := 31.2304, 121.4737
	eastGardenLatitude, eastGardenLongitude := 31.2352, 121.4810
	southMallLatitude, southMallLongitude := 23.1291, 113.2644
	southEventLatitude, southEventLongitude := 23.1375, 113.2735
	devices := []models.Station{
		{ID: "demo-device-east-lobby", TenantID: operators[0].ID, Name: "华东大堂拍照机", Serial: "DEMO-E-001", Type: "booth", Location: "一楼大堂", Latitude: &eastLobbyLatitude, Longitude: &eastLobbyLongitude, Status: "active", Group: "east-public", LastSeen: &lastSeen, CreatedAt: yesterday, UpdatedAt: now},
		{ID: "demo-device-east-garden", TenantID: operators[0].ID, Name: "华东花园拍照机", Serial: "DEMO-E-002", Type: "booth", Location: "空中花园", Latitude: &eastGardenLatitude, Longitude: &eastGardenLongitude, Status: "active", Group: "east-public", LastSeen: &offlineSeen, CreatedAt: yesterday, UpdatedAt: now},
		{ID: "demo-device-south-mall", TenantID: operators[1].ID, Name: "华南商场拍照机", Serial: "DEMO-S-001", Type: "booth", Location: "中庭", Latitude: &southMallLatitude, Longitude: &southMallLongitude, Status: "active", Group: "south-mall", LastSeen: &lastSeen, CreatedAt: yesterday, UpdatedAt: now},
		{ID: "demo-device-south-event", TenantID: operators[1].ID, Name: "华南活动拍照机", Serial: "DEMO-S-002", Type: "portable", Location: "活动区", Latitude: &southEventLatitude, Longitude: &southEventLongitude, Status: "maintenance", Group: "south-event", LastSeen: &offlineSeen, CreatedAt: yesterday, UpdatedAt: now},
	}
	deviceRecords := []models.DeviceRecord{
		{ID: "demo-device-record-east-lobby", TenantID: operators[0].ID, DeviceID: devices[0].ID, Topic: "devices/demo-device-east-lobby/runtime", EventID: "demo-event-east-lobby-ready", Schema: "device.runtime.v1", Kind: "status", Source: "device", Category: "runtime", EventType: "device.ready", Status: models.DeviceRecordStatusAccepted, Payload: datatypes.JSON(`{"status":"ready","message":"设备在线，等待拍摄"}`), CreatedAt: lastSeen, UpdatedAt: lastSeen},
		{ID: "demo-device-record-east-garden", TenantID: operators[0].ID, DeviceID: devices[1].ID, Topic: "devices/demo-device-east-garden/runtime", EventID: "demo-event-east-garden-offline", Schema: "device.runtime.v1", Kind: "status", Source: "device", Category: "network", EventType: "device.offline", Status: models.DeviceRecordStatusAccepted, Payload: datatypes.JSON(`{"status":"offline","message":"设备离线，等待网络恢复"}`), CreatedAt: offlineSeen, UpdatedAt: offlineSeen},
		{ID: "demo-device-record-south-mall", TenantID: operators[1].ID, DeviceID: devices[2].ID, Topic: "devices/demo-device-south-mall/runtime", EventID: "demo-event-south-mall-ready", Schema: "device.runtime.v1", Kind: "status", Source: "device", Category: "runtime", EventType: "device.ready", Status: models.DeviceRecordStatusAccepted, Payload: datatypes.JSON(`{"status":"ready","message":"设备在线，打印服务正常"}`), CreatedAt: lastSeen, UpdatedAt: lastSeen},
		{ID: "demo-device-record-south-event", TenantID: operators[1].ID, DeviceID: devices[3].ID, Topic: "devices/demo-device-south-event/runtime", EventID: "demo-event-south-event-error", Schema: "device.runtime.v1", Kind: "status", Source: "device", Category: "printer", EventType: "printer.error", Status: models.DeviceRecordStatusAccepted, Payload: datatypes.JSON(`{"status":"error","message":"打印机故障，需要现场处理"}`), CreatedAt: offlineSeen, UpdatedAt: offlineSeen},
	}
	payments := make([]models.Payment, 0, 8)
	orders := make([]models.PrintOrder, 0, 8)
	for index := 0; index < 8; index++ {
		tenantIndex := index / 4
		device := devices[tenantIndex*2+index%2]
		orderID := fmt.Sprintf("demo-order-%02d", index+1)
		paymentID := fmt.Sprintf("demo-payment-%02d", index+1)
		created := now.Add(-time.Duration(index+1) * 75 * time.Minute)
		status := "paid"
		if index == 2 || index == 6 {
			status = "processing"
		}
		if index == 3 {
			status = "printed"
		}
		amount := float64(29 + index*5)
		payments = append(payments, models.Payment{ID: paymentID, OrderID: orderID, TenantID: operators[tenantIndex].ID, Provider: []string{"wechat", "alipay", "paypal", "dummy"}[index%4], Amount: amount, Currency: "CNY", PaymentEnvironment: "sandbox", Status: "success", ExternalID: fmt.Sprintf("DEMO-TXN-%02d", index+1), ConfirmedAt: &created, CreatedAt: created, UpdatedAt: created})
		orders = append(orders, models.PrintOrder{ID: orderID, DeviceID: device.ID, TenantID: operators[tenantIndex].ID, PaymentID: paymentID, Status: status, PrintMode: "immediate", PrintCopies: index%3 + 1, TotalAmount: amount, CreatedAt: created, UpdatedAt: created})
	}
	alerts := []models.OperationAlert{
		{ID: "demo-alert-paper-low", TenantID: operators[0].ID, LocationID: "一楼大堂", LocationName: "一楼大堂", DeviceID: devices[0].ID, DeviceName: devices[0].Name, Kind: "supplies_low", Source: "device", Status: "open", Reason: "相纸余量低于 20%", CreatedAt: now.Add(-35 * time.Minute), UpdatedAt: now},
		{ID: "demo-alert-offline", TenantID: operators[1].ID, LocationID: "活动区", LocationName: "活动区", DeviceID: devices[3].ID, DeviceName: devices[3].Name, Kind: "device_offline", Source: "device", Status: "acknowledged", Reason: "设备超过两小时未上报心跳", CreatedAt: now.Add(-2 * time.Hour), UpdatedAt: now},
	}
	alertID := alerts[0].ID
	tickets := []models.OperationTicket{
		{ID: "demo-ticket-paper", TenantID: operators[0].ID, LocationID: "一楼大堂", LocationName: "一楼大堂", DeviceID: devices[0].ID, DeviceName: devices[0].Name, Source: "device", Title: "补充相纸并检查色带", Description: "处理低耗材告警，完成后记录装载量。", AlertID: &alertID, Status: "open", CreatedByID: users[0].ID, CreatedAt: now.Add(-30 * time.Minute), UpdatedAt: now},
		{ID: "demo-ticket-network", TenantID: operators[1].ID, LocationID: "活动区", LocationName: "活动区", DeviceID: devices[3].ID, DeviceName: devices[3].Name, Source: "device", Title: "排查活动区设备离线", Description: "核对供电、网络和 Flowie 连接状态。", Status: "in_progress", CreatedByID: users[2].ID, CreatedAt: now.Add(-90 * time.Minute), UpdatedAt: now},
	}
	deviceEast := devices[0].ID
	deviceSouth := devices[3].ID
	serviceRequests := []models.ServiceRequest{
		{ID: "demo-service-paper", TenantID: operators[0].ID, LocationID: "一楼大堂", DeviceID: &deviceEast, CustodyID: "demo-custody-east", Model: "booth", Source: "device", Paper: 4, Ribbon: 2, Reason: "周末活动前补给", Status: "requested", Revision: 1, CreatedByID: users[0].ID, CreatedAt: now.Add(-4 * time.Hour), UpdatedAt: now},
		{ID: "demo-service-repair", TenantID: operators[1].ID, LocationID: "活动区", DeviceID: &deviceSouth, CustodyID: "demo-custody-south", Model: "portable", Source: "device", Paper: 0, Ribbon: 0, Reason: "离线设备现场检查", Status: "accepted", Revision: 2, CreatedByID: users[2].ID, CreatedAt: now.Add(-6 * time.Hour), UpdatedAt: now},
	}
	profiles := []models.SupplyProfile{
		{ID: "demo-profile-east-booth", TenantID: operators[0].ID, Model: "booth", Source: "device", PaperCapacity: 400, RibbonCapacity: 400, PaperPerCopy: 1, RibbonPerCopy: 1, LowThresholdPercent: 20, Revision: 1, ActorID: users[0].ID, Reason: "演示机型容量", CreatedAt: yesterday, UpdatedAt: now},
		{ID: "demo-profile-south-portable", TenantID: operators[1].ID, Model: "portable", Source: "device", PaperCapacity: 200, RibbonCapacity: 200, PaperPerCopy: 1, RibbonPerCopy: 1, LowThresholdPercent: 25, Revision: 1, ActorID: users[2].ID, Reason: "演示便携机容量", CreatedAt: yesterday, UpdatedAt: now},
	}
	inventories := []models.SupplyInventory{
		{ID: "demo-inventory-east", TenantID: operators[0].ID, LocationID: "一楼大堂", Model: "booth", Source: "device", Paper: 12, Ribbon: 8, Revision: 2, ActorID: users[0].ID, Reason: "演示库存", CreatedAt: yesterday, UpdatedAt: now},
		{ID: "demo-inventory-south", TenantID: operators[1].ID, LocationID: "活动区", Model: "portable", Source: "device", Paper: 3, Ribbon: 1, Revision: 1, ActorID: users[2].ID, Reason: "演示库存", CreatedAt: yesterday, UpdatedAt: now},
	}
	loads := []models.SupplyLoad{
		{ID: "demo-load-east", TenantID: operators[0].ID, LocationID: "一楼大堂", DeviceID: devices[0].ID, Model: "booth", Source: "device", Paper: 62, Ribbon: 58, Revision: 2, Provenance: "manual", Confidence: "confirmed", ObservedAt: now.Add(-20 * time.Minute), ActorID: users[0].ID, Reason: "演示装载记录", CreatedAt: now.Add(-20 * time.Minute)},
		{ID: "demo-load-south", TenantID: operators[1].ID, LocationID: "活动区", DeviceID: devices[3].ID, Model: "portable", Source: "device", Paper: 8, Ribbon: 6, Revision: 1, Provenance: "device", Confidence: "reported", ObservedAt: now.Add(-3 * time.Hour), ActorID: users[2].ID, Reason: "演示设备上报", CreatedAt: now.Add(-3 * time.Hour)},
	}
	auditLogs := make([]models.AuditLog, 0, 6)
	for index, action := range []string{"operator.create", "station.register", "configuration.draft", "configuration.publish", "ticket.update", "retention.policy"} {
		tenant := operators[index%2]
		actor := users[index%len(users)]
		auditLogs = append(auditLogs, models.AuditLog{ID: fmt.Sprintf("demo-audit-%02d", index+1), UserID: actor.ID, UserEmail: actor.Email, TenantID: tenant.ID, Action: action, IPAddress: "192.0.2.10", UserAgent: "Frame demo seed", Resource: fmt.Sprintf("demo-resource-%02d", index+1), Status: "success", Metadata: `{"source":"seed-demo"}`, CreatedAt: now.Add(-time.Duration(index) * time.Hour)})
	}
	drafts := []models.ConfigurationDraft{
		{ID: "demo-config-east", TenantID: operators[0].ID, ScopeKey: "default", Source: "device", Config: datatypes.JSON(`{"currency":"CNY","capture_countdown_seconds":5,"print_enabled":true}`), Revision: 1, Reason: "演示默认配置草稿", CreatedBy: users[0].ID, UpdatedBy: users[0].ID, CreatedAt: yesterday, UpdatedAt: now},
		{ID: "demo-config-south", TenantID: operators[1].ID, ScopeKey: "default", Source: "device", Config: datatypes.JSON(`{"currency":"CNY","capture_countdown_seconds":3,"print_enabled":true}`), Revision: 2, Reason: "演示活动配置草稿", CreatedBy: users[2].ID, UpdatedBy: users[2].ID, CreatedAt: yesterday, UpdatedAt: now},
	}
	policies := []models.PhotoRetentionPolicy{
		{TenantID: operators[0].ID, Revision: 2, ClaimTTLSeconds: 86400, SignedTTLSeconds: 60, RetentionDays: &retentionDays, UpdatedBy: users[0].ID, CreatedAt: yesterday, UpdatedAt: now},
		{TenantID: operators[1].ID, Revision: 1, ClaimTTLSeconds: 43200, SignedTTLSeconds: 90, RetentionDays: &retentionDays, UpdatedBy: users[2].ID, CreatedAt: yesterday, UpdatedAt: now},
	}

	err := db.Transaction(func(tx *gorm.DB) error {
		for _, records := range []any{&operators, &users, &devices, &deviceRecords, &payments, &orders, &alerts, &tickets, &serviceRequests, &profiles, &inventories, &loads, &auditLogs, &drafts, &policies} {
			if err := tx.Omit(clause.Associations).Clauses(clause.OnConflict{UpdateAll: true}).Create(records).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return DemoSeedSummary{}, fmt.Errorf("seed demo data: %w", err)
	}
	return DemoSeedSummary{Operators: len(operators), Users: len(users), Devices: len(devices), Orders: len(orders), Payments: len(payments), Alerts: len(alerts), Tickets: len(tickets), ServiceRequests: len(serviceRequests), AuditLogs: len(auditLogs)}, nil
}
