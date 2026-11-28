package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/devicecommand"
	"github.com/besscroft/picimpact/backend/internal/services/deviceoutbox"
	"github.com/besscroft/picimpact/backend/internal/services/mqttprotocol"
	"github.com/besscroft/picimpact/backend/internal/services/mqttsync"
	"github.com/besscroft/picimpact/backend/internal/services/resourcescope"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const maintenanceCommandTTL = 2 * time.Minute
const stationHeartbeatExpiry = 2 * time.Minute

type maintenanceInput struct {
	Type       string `json:"type" binding:"required,max=64"`
	RequestKey string `json:"request_key" binding:"required,max=128"`
	Target     string `json:"target" binding:"max=128"`
	PackageID  string `json:"package_id" binding:"max=128"`
	JobID      string `json:"job_id" binding:"max=512"`
	OrderID    string `json:"order_id" binding:"max=128"`
	ReprintOf  string `json:"reprint_of" binding:"max=512"`
	Reason     string `json:"reason" binding:"max=512"`
	QR         string `json:"qr" binding:"max=1024"`
}

type maintenancePolicy map[string][]string

type stationMaintenanceConfig struct {
	Enabled *bool             `json:"retro_maintenance_enabled"`
	Policy  maintenancePolicy `json:"retro_maintenance"`
}

func readStationMaintenanceConfig(raw []byte) (stationMaintenanceConfig, error) {
	var config stationMaintenanceConfig
	if len(raw) == 0 {
		return config, nil
	}
	err := json.Unmarshal(raw, &config)
	return config, err
}

func (config stationMaintenanceConfig) enabled() bool {
	if config.Enabled != nil {
		return *config.Enabled
	}
	return len(supportedMaintenancePolicy(config.Policy)) > 0
}

type maintenanceAudit struct {
	Fingerprint string `json:"fingerprint"`
	Source      string `json:"source"`
	Type        string `json:"type"`
	Target      string `json:"target"`
	OperationID string `json:"operation_id"`
	MessageID   string `json:"message_id"`
	Reason      string `json:"reason,omitempty"`
}

func grantedFieldStation(station models.Station, userID string) bool {
	var grants struct {
		Users []string `json:"retro_maintenance_users"`
	}
	if userID == "" || json.Unmarshal(station.Config, &grants) != nil {
		return false
	}
	for _, id := range grants.Users {
		if id == userID {
			return true
		}
	}
	return false
}

func allowsMaintenanceTarget(policy maintenancePolicy, name, target string) bool {
	targets, enabled := policy[name]
	for _, allowed := range targets {
		if allowed == target {
			return true
		}
	}
	return enabled && len(targets) == 0 && target == ""
}

func stationMaintenancePolicy(station models.Station) maintenancePolicy {
	config, err := readStationMaintenanceConfig(station.Config)
	if err != nil || station.Status == "disabled" || station.Status == "blocked" || config.Enabled != nil && !*config.Enabled {
		return maintenancePolicy{}
	}
	policy := supportedMaintenancePolicy(config.Policy)
	if config.Enabled != nil && *config.Enabled && len(policy) == 0 {
		policy["os.status"] = []string{}
	}
	return policy
}

func supportedMaintenancePolicy(configured maintenancePolicy) maintenancePolicy {
	policy := maintenancePolicy{}
	for name, targets := range configured {
		targeted, supported := maintenanceCommandTarget(name)
		if !supported {
			continue
		}
		if !targeted {
			policy[name] = []string{}
			continue
		}
		for _, target := range targets {
			if len(target) <= 128 && strings.TrimSpace(target) != "" {
				policy[name] = append(policy[name], target)
			}
		}
	}
	return policy
}

func maintenanceCommandTarget(name string) (targeted, supported bool) {
	switch name {
	case "os.status", "os.restart", "os.shutdown", "printer.spooler.restart":
		return false, true
	case "app.status", "app.start", "app.stop", "app.restart", "printer.status", "printer.start", "printer.stop", "printer.restart",
		"print.cancel", "print.submit", "app.update", "photo_templates.update", "background.update", "screensaver.update":
		return true, true
	default:
		return false, false
	}
}

func latestMaintenanceHeartbeat(db *gorm.DB, station models.Station, topic string) (models.DeviceRecord, error) {
	var record models.DeviceRecord
	query := db.Where("tenant_id = ? AND device_id = ? AND status = ? AND event_type = ?",
		station.TenantID, station.ID, models.DeviceRecordStatusAccepted, "device.heartbeat").
		Where("CAST(payload ->> 'time' AS BIGINT) <= ?", time.Now().Unix()+stationClockSkewSeconds)
	if topic == "" {
		query = query.Where("topic LIKE ?", "%/trident/event")
	} else {
		query = query.Where("topic = ?", topic)
	}
	err := query.Order("CAST(payload ->> 'time' AS BIGINT) DESC, created_at DESC, id DESC").Take(&record).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = nil
	}
	return record, err
}

func effectiveMaintenancePolicy(station models.Station, heartbeat models.DeviceRecord) (maintenancePolicy, string) {
	legacy := stationMaintenancePolicy(station)
	if len(heartbeat.Payload) == 0 {
		return legacy, "not_reported"
	}
	event, err := mqttprotocol.Decode(heartbeat.Payload)
	if err != nil || event.Kind != "telemetry" || event.Name != "device.heartbeat" {
		return maintenancePolicy{}, "invalid"
	}
	raw, present := event.Data["maintenance_commands"]
	if !present {
		return legacy, "not_reported"
	}
	report, ok := raw.(map[string]interface{})
	if !ok {
		return maintenancePolicy{}, "invalid"
	}
	policy := maintenancePolicy{}
	for name, rawTargets := range report {
		targeted, supported := maintenanceCommandTarget(name)
		if !supported {
			continue
		}
		targets, valid := rawTargets.([]interface{})
		if !valid || (len(targets) > 0) != targeted {
			return maintenancePolicy{}, "invalid"
		}
		policy[name] = []string{}
		seen := make(map[string]bool, len(targets))
		for _, rawTarget := range targets {
			target, valid := rawTarget.(string)
			if !valid || len(target) > 128 || strings.TrimSpace(target) == "" {
				return maintenancePolicy{}, "invalid"
			}
			if !seen[target] {
				policy[name] = append(policy[name], target)
				seen[target] = true
			}
		}
	}

	config, err := readStationMaintenanceConfig(station.Config)
	if err != nil || !config.enabled() || station.Status == "disabled" || station.Status == "blocked" {
		return maintenancePolicy{}, "reported"
	}
	if config.Policy == nil {
		return policy, "reported"
	}
	configured := supportedMaintenancePolicy(config.Policy)
	allowed := maintenancePolicy{}
	for name, targets := range policy {
		if len(targets) == 0 && allowsMaintenanceTarget(configured, name, "") {
			allowed[name] = []string{}
		}
		for _, target := range targets {
			if allowsMaintenanceTarget(configured, name, target) {
				allowed[name] = append(allowed[name], target)
			}
		}
	}
	return allowed, "reported"
}

type stationCommandOptions struct {
	CanManage          bool              `json:"can_manage"`
	Disabled           bool              `json:"disabled"`
	MaintenanceEnabled bool              `json:"maintenance_enabled"`
	MQTTReady          bool              `json:"mqtt_ready"`
	CapabilityStatus   string            `json:"capability_status"`
	Commands           maintenancePolicy `json:"commands"`
}

func stationListCommandOptions(db *gorm.DB, stations []models.Station, role string) (map[string]stationCommandOptions, error) {
	options := make(map[string]stationCommandOptions, len(stations))
	permissions := make(map[string]bool)
	var identities [][]interface{}
	for _, station := range stations {
		permitted, checked := permissions[station.TenantID]
		if !checked && role != "super_admin" {
			_, permitted = resourcePermission(db, station.TenantID, role, "devices")
			permissions[station.TenantID] = permitted
		}
		config, err := readStationMaintenanceConfig(station.Config)
		entry := stationCommandOptions{CanManage: permitted, Commands: maintenancePolicy{},
			Disabled:           station.Status == "disabled" || station.Status == "blocked",
			MaintenanceEnabled: err == nil && config.enabled(), CapabilityStatus: "not_reported"}
		principal := station.MQTT
		if permitted && principal != nil && principal.TenantID == station.TenantID && principal.Enabled &&
			principal.SyncStatus == models.MQTTPrincipalSyncSynced {
			clientID, err := mqttsync.ClientIDForPrincipal(principal)
			if err != nil {
				return nil, err
			}
			if topic := mqttprotocol.ServiceTridentEventTopic(clientID); topic != "" {
				entry.MQTTReady = true
				identities = append(identities, []interface{}{station.TenantID, station.ID, topic})
			}
		}
		options[station.ID] = entry
	}
	records := make(map[string]models.DeviceRecord)
	if len(identities) != 0 {
		var rows []models.DeviceRecord
		err := db.Raw(`
			SELECT latest.* FROM (
				SELECT device_records.*, ROW_NUMBER() OVER (
					PARTITION BY tenant_id, device_id, topic
					ORDER BY CAST(payload ->> 'time' AS BIGINT) DESC, created_at DESC, id DESC
				) AS position FROM device_records
				WHERE (tenant_id, device_id, topic) IN ? AND status = ? AND event_type = 'device.heartbeat'
					AND CAST(payload ->> 'time' AS BIGINT) <= ?
			) latest WHERE latest.position = 1`, identities, models.DeviceRecordStatusAccepted,
			time.Now().Unix()+stationClockSkewSeconds).Scan(&rows).Error
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			records[row.DeviceID] = row
		}
	}
	for _, station := range stations {
		entry := options[station.ID]
		if entry.MQTTReady {
			entry.Commands, entry.CapabilityStatus = effectiveMaintenancePolicy(station, records[station.ID])
			options[station.ID] = entry
		}
	}
	return options, nil
}

func maintenanceStationQuery(c *gin.Context, tx *gorm.DB) *gorm.DB {
	query := tx.Where("id = ?", c.Param("id"))
	return query.Where("tenant_id = ?", GetTenantID(c))
}

func maintenanceCommandView(command models.DeviceCommandOutbox) gin.H {
	status := command.Status
	var result map[string]interface{}
	if json.Unmarshal(command.ResultJSON, &result) == nil {
		if value := detailString(result, "result"); value != "" {
			status = value
		}
	}
	if command.Status == models.DeviceCommandOutboxFailed && command.ResultMessageID == "" && command.LastError == deviceoutbox.MaintenanceAuthorizationRevoked {
		status = "rejected"
		message := "设备运维授权已撤销"
		if command.Attempts != 0 {
			status = "awaiting_verification"
			message = "停止重发，待核对已投递的操作"
		}
		result = map[string]interface{}{"error": message}
	}
	if (status == "pending" || status == "sent" || status == "accepted") && time.Now().After(command.ExpiresAt) ||
		status == "failed" && command.LastError == deviceoutbox.CommandExpiredError && command.ResultMessageID == "" {
		status = "awaiting_verification"
	}
	view := gin.H{"command_type": mqttprotocol.CommandName(command.Kind), "operation_id": command.OperationID,
		"message_id": command.MessageID, "status": status, "result": result, "created_at": command.CreatedAt, "expires_at": command.ExpiresAt}
	if command.AppliedAt != nil {
		view["completed_at"] = command.AppliedAt
	}
	if command.Kind == "config_update" {
		var envelope devicecommand.Envelope
		if json.Unmarshal(command.PayloadJSON, &envelope) == nil {
			if activePlan, ok := envelope.Payload["active_plan"].(string); ok && activePlan != "" {
				view["active_plan"] = activePlan
			}
		}
	}
	return view
}

func GetStationMaintenance(c *gin.Context) {
	db := database.DB.WithContext(c.Request.Context())
	station, ok := readStationMaintenance(c, db)
	if !ok {
		return
	}
	role, resource := c.GetString("user_role"), "devices"
	if fieldQRRequired(c) {
		role, resource = c.GetString("principal_role"), "operations"
	}
	_, canManage := resourcePermission(db, station.TenantID, role, resource)
	if role == "super_admin" {
		canManage = false
	}
	scoped := func() *gorm.DB { return db.Where("tenant_id = ? AND device_id = ?", station.TenantID, station.ID) }
	var commands []models.DeviceCommandOutbox
	commandFilter := db.Where("generation = ? OR (kind = ? AND result_message_id <> '')", devicecommand.MaintenanceGeneration, "print")
	if !fieldQRRequired(c) {
		commandFilter = commandFilter.Or("kind = ? AND payload_json -> 'payload' ->> 'config_scope' = ?", "config_update", "pricing")
	}
	if err := scoped().Where(commandFilter).Order("created_at DESC, id DESC").Limit(30).Find(&commands).Error; err != nil {
		maintenanceLoadError(c, err)
		return
	}
	operations := make([]gin.H, 0, len(commands))
	for _, command := range commands {
		operations = append(operations, maintenanceCommandView(command))
	}
	route, err := maintenanceStationRoute(db, station)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		maintenanceLoadError(c, err)
		return
	}
	mqttReady := err == nil
	observation, err := latestMaintenanceHeartbeat(db, station, route.event)
	if err != nil {
		maintenanceLoadError(c, err)
		return
	}
	var heartbeat map[string]interface{}
	var heartbeatAt *time.Time
	var receivedAt *time.Time
	status := "unknown"
	if len(observation.Payload) != 0 {
		if event, err := mqttprotocol.Decode(observation.Payload); err == nil {
			observed := time.Unix(event.Time, 0).UTC()
			heartbeatAt, receivedAt = &observed, &observation.CreatedAt
			heartbeat, _ = event.Data["host"].(map[string]interface{})
			status = "offline"
			if time.Since(observed) <= stationHeartbeatExpiry && time.Since(*receivedAt) <= stationHeartbeatExpiry {
				status = "online"
			}
		}
	}
	if station.Status == "disabled" || station.Status == "blocked" {
		status = "disabled"
	}
	var faultRecords []models.DeviceRecord
	if err := scoped().Where("event_type = ? AND topic LIKE ?", "maintenance.fault", "%/trident/event").
		Order("CAST(payload -> 'data' ->> 'observed_at' AS BIGINT) DESC, created_at DESC").Limit(30).Find(&faultRecords).Error; err != nil {
		maintenanceLoadError(c, err)
		return
	}
	faults := make([]map[string]interface{}, 0, len(faultRecords))
	for _, record := range faultRecords {
		if event, err := mqttprotocol.Decode(record.Payload); err == nil {
			faults = append(faults, event.Data)
		}
	}
	packageID := strings.TrimSpace(c.Query("package_id"))
	findPackage := func(query *gorm.DB) *gorm.DB {
		if packageID != "" {
			return query.Where("id = ?", packageID)
		}
		return query.Limit(50)
	}
	var packages []models.MediaPackage
	if err := findPackage(mediaPackagesVisibleTo(db, station.TenantID).Select("id", "name", "version", "manifest").Where("status = ?", "ready")).
		Order("created_at DESC").Find(&packages).Error; err != nil {
		maintenanceLoadError(c, err)
		return
	}
	capabilityRecord := observation
	if !mqttReady {
		capabilityRecord = models.DeviceRecord{}
	}
	policy, capabilityStatus := effectiveMaintenancePolicy(station, capabilityRecord)
	media := make([]gin.H, 0, len(packages))
	for _, pkg := range packages {
		kind := mediaPackageDispatchResourceType(mediaPackageKind(&pkg))
		if _, available := policy[kind+".update"]; available {
			media = append(media, gin.H{"id": pkg.ID, "name": pkg.Name, "version": pkg.Version, "kind": kind})
		}
	}
	for _, kind := range []string{"app", "screensaver", "photo_templates", "background"} {
		targets := policy[kind+".update"]
		if len(targets) == 0 {
			continue
		}
		var uploads []models.SoftwareUpload
		query := maintenanceUploadQuery(db, station, kind)
		if kind == "app" {
			query = query.Where("component IN ?", targets)
		}
		if err := findPackage(query).Order("created_at DESC, id DESC").Find(&uploads).Error; err != nil {
			maintenanceLoadError(c, err)
			return
		}
		for _, upload := range uploads {
			media = append(media, gin.H{"id": upload.ID, "name": upload.Filename, "version": upload.Version,
				"kind": kind, "target": upload.Component, "platform": upload.Platform})
		}
	}
	config, configErr := readStationMaintenanceConfig(station.Config)
	c.JSON(http.StatusOK, gin.H{"status": status, "last_seen": heartbeatAt, "received_at": receivedAt, "host": heartbeat,
		"maintenance_enabled": configErr == nil && config.enabled(), "mqtt_ready": mqttReady, "capability_status": capabilityStatus,
		"faults": faults, "commands": policy, "operations": operations, "packages": media, "can_manage": canManage})
}

func readStationMaintenance(c *gin.Context, db *gorm.DB) (models.Station, bool) {
	var station models.Station
	query := maintenanceStationQuery(c, db)
	if c.GetString("user_role") == "super_admin" && !fieldQRRequired(c) {
		query = stationScopeDB(c, stationScopeFromRequest(c)).WithContext(c.Request.Context()).Where("id = ?", c.Param("id"))
	}
	if err := query.First(&station).Error; err != nil {
		maintenanceLoadError(c, err)
		return station, false
	}
	if fieldQRRequired(c) && !grantedFieldStation(station, c.GetString("user_id")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "当前账号未获此设备的运维授权"})
		return station, false
	}
	return station, true
}

func maintenanceLoadError(c *gin.Context, err error) {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "设备未找到"})
		return
	}
	c.JSON(http.StatusInternalServerError, gin.H{"error": "无法读取设备运维记录"})
}

func (h *MediaPackageHandler) SendStationMaintenance(c *gin.Context) {
	var input maintenanceInput
	if c.ShouldBindJSON(&input) != nil || strings.TrimSpace(input.RequestKey) == "" || c.GetString("user_id") == "" || GetTenantID(c) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "运维请求参数无效"})
		return
	}
	if err := ValidateFieldDeviceQR(c, c.Param("id"), input.QR); err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		return
	}
	input.QR = ""
	raw, _ := json.Marshal(input)
	digest := sha256.Sum256(raw)
	fingerprint := hex.EncodeToString(digest[:])
	actorID := c.GetString("user_id")
	identity, _ := json.Marshal([]string{GetTenantID(c), c.Param("id"), actorID, input.RequestKey})
	operationID := uuid.NewSHA1(uuid.NameSpaceOID, identity).String()
	var command models.DeviceCommandOutbox
	err := database.DB.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var station models.Station
		if err := maintenanceStationQuery(c, tx).Clauses(clause.Locking{Strength: "UPDATE"}).First(&station).Error; err != nil {
			return err
		}
		if fieldQRRequired(c) && !grantedFieldStation(station, actorID) {
			return &stationCommandDispatchError{Status: http.StatusForbidden, Message: "当前账号未获此设备的运维授权"}
		}
		var audit models.AuditLog
		if err := tx.First(&audit, "id = ? AND action = ?", operationID, "station.maintenance").Error; err == nil {
			var metadata maintenanceAudit
			if json.Unmarshal([]byte(audit.Metadata), &metadata) != nil || metadata.Fingerprint != fingerprint {
				return &stationCommandDispatchError{Status: http.StatusConflict, Message: "同一请求键已用于其他操作"}
			}
			return tx.Where("operation_id = ? AND tenant_id = ? AND device_id = ?", operationID, station.TenantID, station.ID).First(&command).Error
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		route, err := maintenanceStationRoute(tx, station)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return &stationCommandDispatchError{Status: http.StatusConflict, Message: "设备 MQTT 身份待同步"}
		}
		if err != nil {
			return err
		}
		observation, err := latestMaintenanceHeartbeat(tx, station, route.event)
		if err != nil {
			return err
		}
		policy, _ := effectiveMaintenancePolicy(station, observation)
		if !allowsMaintenanceTarget(policy, input.Type, input.Target) {
			return &stationCommandDispatchError{Status: http.StatusConflict, Message: "设备尚未启用此操作或目标"}
		}
		if err := checkMaintenanceAvailability(tx, station, input.Type); err != nil {
			return err
		}
		payload, err := h.maintenancePayload(c, tx, station, input)
		if err != nil {
			return err
		}
		envelope, err := devicecommand.NewEnvelope(operationID, station.ID, mqttprotocol.CommandType(input.Type), payload)
		if err != nil {
			return err
		}
		envelope.Generation = devicecommand.MaintenanceGeneration
		if orderID, ok := payload["order_id"].(string); ok && input.Type == "print.submit" {
			envelope.AggregateID = orderID
		}
		body, err := json.Marshal(envelope)
		if err != nil {
			return err
		}
		now := time.Now()
		if _, err := mqttprotocol.EncodeOutbound(body, now, now.Add(maintenanceCommandTTL)); err != nil {
			return &stationCommandDispatchError{Status: http.StatusBadRequest, Message: "运维命令参数无效"}
		}
		if _, err := deviceoutbox.Enqueue(tx, deviceoutbox.Message{MessageID: envelope.MessageID, OperationID: operationID,
			TenantID: station.TenantID, DeviceID: station.ID, Topic: route.command,
			Kind: envelope.Type, PayloadJSON: body, CorrelationID: envelope.CorrelationID, CausationID: envelope.CausationID,
			AggregateID: envelope.AggregateID, Generation: envelope.Generation, AggregateSequence: envelope.AggregateSequence,
			ExpiresAt: now.Add(maintenanceCommandTTL)}); err != nil {
			return err
		}
		source := "web"
		if fieldQRRequired(c) {
			source = "field-miniapp"
		}
		metadata, _ := json.Marshal(maintenanceAudit{Fingerprint: fingerprint, Source: source, Type: input.Type, Target: input.Target,
			OperationID: operationID, MessageID: envelope.MessageID, Reason: input.Reason})
		if err := tx.Create(&models.AuditLog{ID: operationID, TenantID: station.TenantID, UserID: actorID,
			Action: "station.maintenance", Resource: station.ID, Status: "success", Metadata: string(metadata)}).Error; err != nil {
			return err
		}
		return tx.First(&command, "message_id = ?", envelope.MessageID).Error
	})
	if err != nil {
		var failure *stationCommandDispatchError
		if errors.As(err, &failure) {
			c.JSON(failure.Status, gin.H{"error": failure.Message})
			return
		}
		maintenanceLoadError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, maintenanceCommandView(command))
}

// AuthorizeStationMaintenance rechecks a persisted operation just before MQTT dispatch.
func AuthorizeStationMaintenance(ctx context.Context, record models.DeviceCommandOutbox) (bool, error) {
	db := database.DB.WithContext(ctx)
	var station models.Station
	if err := db.First(&station, "id = ? AND tenant_id = ?", record.DeviceID, record.TenantID).Error; err != nil {
		return false, maintenanceLookupError(err)
	}
	var audit models.AuditLog
	if err := db.First(&audit, "id = ? AND tenant_id = ? AND resource = ? AND action = ?", record.OperationID, record.TenantID, record.DeviceID, "station.maintenance").Error; err != nil {
		return false, maintenanceLookupError(err)
	}
	var user models.User
	if err := db.First(&user, "id = ? AND tenant_id = ?", audit.UserID, record.TenantID).Error; err != nil {
		return false, maintenanceLookupError(err)
	}
	var metadata maintenanceAudit
	if json.Unmarshal([]byte(audit.Metadata), &metadata) != nil || metadata.MessageID != record.MessageID {
		return false, nil
	}
	resource := "devices"
	if metadata.Source == "field-miniapp" {
		if !isFieldOperatorRole(user.Role) || !grantedFieldStation(station, user.ID) {
			return false, nil
		}
		resource = "operations"
	} else if !canManageStations(user.Role) {
		return false, nil
	}
	_, manage := resourcePermission(db, station.TenantID, user.Role, resource)
	if !manage {
		return false, nil
	}
	route, err := maintenanceStationRoute(db, station)
	if err != nil {
		return false, maintenanceLookupError(err)
	}
	if record.Topic != route.command {
		return false, nil
	}
	observation, err := latestMaintenanceHeartbeat(db, station, route.event)
	if err != nil {
		return false, err
	}
	policy, _ := effectiveMaintenancePolicy(station, observation)
	return allowsMaintenanceTarget(policy, metadata.Type, metadata.Target), nil
}

type maintenanceRoute struct {
	command string
	event   string
}

func maintenanceStationRoute(db *gorm.DB, station models.Station) (maintenanceRoute, error) {
	var principal models.MQTTPrincipal
	if err := db.Where("tenant_id = ? AND owner_type = ? AND owner_id = ? AND enabled = ? AND sync_status = ?",
		station.TenantID, models.MQTTPrincipalOwnerStation, station.ID, true, models.MQTTPrincipalSyncSynced).First(&principal).Error; err != nil {
		return maintenanceRoute{}, err
	}
	clientID, err := mqttsync.ClientIDForPrincipal(&principal)
	if err != nil {
		return maintenanceRoute{}, err
	}
	scope, err := resourcescope.LoadForTenant(db, station.TenantID)
	if err != nil {
		return maintenanceRoute{}, err
	}
	command, event := mqttprotocol.DeviceTridentCommandTopic(scope.GroupID, clientID), mqttprotocol.ServiceTridentEventTopic(clientID)
	if command == "" || event == "" {
		return maintenanceRoute{}, errors.New("invalid station maintenance MQTT topic")
	}
	return maintenanceRoute{command: command, event: event}, nil
}

func maintenanceLookupError(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	return err
}

func checkMaintenanceAvailability(tx *gorm.DB, station models.Station, command string) error {
	switch command {
	case "os.restart", "os.shutdown", "app.stop", "app.restart", "app.update", "printer.stop", "printer.restart", "printer.spooler.restart", "photo_templates.update":
	default:
		return nil
	}
	var active int64
	if err := tx.Model(&models.DeviceCommandOutbox{}).Where("tenant_id = ? AND device_id = ? AND kind IN ? AND status IN ?",
		station.TenantID, station.ID, []string{"print", "print.fulfillment.requested", "os.restart", "os.shutdown", "printer.spooler.restart", "app.update"},
		[]string{models.DeviceCommandOutboxPending, models.DeviceCommandOutboxSent, models.DeviceCommandOutboxUncertain}).Count(&active).Error; err != nil {
		return err
	}
	if active > 0 {
		return &stationCommandDispatchError{Status: http.StatusConflict, Message: "设备有尚未完成的打印、软件更新或电源操作"}
	}
	return nil
}

func maintenanceUploadQuery(db *gorm.DB, station models.Station, kind string) *gorm.DB {
	var config struct {
		Platform string `json:"retro_update_platform"`
	}
	_ = json.Unmarshal(station.Config, &config)
	query := filterSoftwarePackageKind(visibleSoftwareUploads(db.Model(&models.SoftwareUpload{}), station.TenantID), kind).
		Where("status = ? AND model = ?", softwareUploadStored, station.Type)
	if kind == "app" {
		query = query.Where("signature <> '' AND size_bytes <= ? AND platform IN ?",
			softwareSignedZIPMaxBytes, []string{"windows-x64", "windows-arm64"})
	}
	if config.Platform != "" {
		return query.Where("platform = ?", config.Platform)
	}
	if kind == "app" {
		return query.Where("1 = 0") // A software binary requires a known architecture.
	}
	return query
}

func (h *MediaPackageHandler) maintenanceUploadPayload(c *gin.Context, tx *gorm.DB, station models.Station, input maintenanceInput) (map[string]interface{}, error) {
	kind := strings.TrimSuffix(input.Type, ".update")
	query := maintenanceUploadQuery(tx, station, kind).Where("id = ?", input.PackageID)
	targetKey := "resource_id"
	if kind == "app" {
		query = query.Where("component = ?", input.Target)
		targetKey = "target"
	}
	var upload models.SoftwareUpload
	if err := query.First(&upload).Error; err != nil {
		return nil, err
	}
	url, err := h.signPackageDownloadURL(c.Request.Context(), softwarePackageKey(upload))
	if err != nil {
		return nil, err
	}
	artifact := map[string]interface{}{"url": url, "size_bytes": upload.SizeBytes, "sha256": upload.SHA256}
	if kind == "app" {
		artifact["signature"] = upload.Signature
	}
	return map[string]interface{}{targetKey: input.Target, "version": upload.Version, "artifact": artifact}, nil
}

func (h *MediaPackageHandler) maintenancePayload(c *gin.Context, tx *gorm.DB, station models.Station, input maintenanceInput) (map[string]interface{}, error) {
	invalid := &stationCommandDispatchError{Status: http.StatusBadRequest, Message: "运维命令参数无效或记录不可用"}
	payload := map[string]interface{}{}
	if input.Target != "" {
		payload["target"] = input.Target
	}
	switch input.Type {
	case "app.update":
		result, err := h.maintenanceUploadPayload(c, tx, station, input)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, invalid
		}
		return result, err
	case "photo_templates.update", "background.update", "screensaver.update":
		var pkg models.MediaPackage
		if err := mediaPackagesVisibleTo(tx, station.TenantID).Where("id = ? AND status = ?", input.PackageID, "ready").First(&pkg).Error; err != nil {
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, err
			}
			result, err := h.maintenanceUploadPayload(c, tx, station, input)
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, invalid
			}
			return result, err
		}
		if mediaPackageDispatchResourceType(mediaPackageKind(&pkg))+".update" != input.Type {
			return nil, invalid
		}
		url, err := h.buildMediaPackageDownloadURL(c.Request.Context(), &pkg)
		if err != nil {
			return nil, err
		}
		return map[string]interface{}{"resource_id": input.Target, "version": pkg.Version,
			"artifact": map[string]interface{}{"url": url, "size_bytes": pkg.ZipSize, "sha256": pkg.SHA256}}, nil
	case "print.cancel":
		var record models.DeviceCommandOutbox
		if err := tx.Where("tenant_id = ? AND device_id = ? AND kind = ? AND result_json ->> 'job_id' = ? AND result_json ->> 'target' = ?",
			station.TenantID, station.ID, "print", input.JobID, input.Target).First(&record).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, invalid
			}
			return nil, err
		}
		payload["job_id"] = input.JobID
	case "print.submit":
		if input.ReprintOf == "" {
			if input.OrderID == "" || input.Reason != "" {
				return nil, invalid
			}
			var order models.PrintOrder
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&order, "id = ? AND tenant_id = ? AND device_id = ? AND status = ?",
				input.OrderID, station.TenantID, station.ID, "paid").Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return nil, invalid
				}
				return nil, err
			}
			var payments, existing int64
			if err := tx.Model(&models.Payment{}).Where("tenant_id = ? AND order_id = ? AND status = ?", order.TenantID, order.ID, "success").Count(&payments).Error; err != nil {
				return nil, err
			}
			if order.PrinterDeviceID != nil || payments == 0 {
				return nil, invalid
			}
			if err := tx.Model(&models.DeviceCommandOutbox{}).Where("tenant_id = ? AND device_id = ? AND kind = ? AND aggregate_id = ?",
				order.TenantID, station.ID, "print", order.ID).Count(&existing).Error; err != nil {
				return nil, err
			}
			if existing > 0 {
				return nil, &stationCommandDispatchError{Status: http.StatusConflict, Message: "该订单已有打印记录，请核对后选择重印"}
			}
			images, err := paidCameraPrintImages(tx, order.ID)
			if err != nil || len(images) == 0 {
				return nil, invalid
			}
			payload["source"], payload["order_id"], payload["image_ids"] = "operator", order.ID, images
			break
		}
		if input.OrderID != "" {
			return nil, invalid
		}
		if strings.TrimSpace(input.Reason) == "" || strings.TrimSpace(input.ReprintOf) == "" {
			return nil, invalid
		}
		var original models.DeviceCommandOutbox
		if err := tx.Where("tenant_id = ? AND device_id = ? AND kind = ? AND message_id = ? AND result_message_id <> ''",
			station.TenantID, station.ID, "print", input.ReprintOf).First(&original).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, invalid
			}
			return nil, err
		}
		var previous devicecommand.Envelope
		if json.Unmarshal(original.PayloadJSON, &previous) != nil {
			return nil, invalid
		}
		payload["source"], payload["order_id"], payload["image_ids"] = "operator", previous.Payload["order_id"], previous.Payload["image_ids"]
		payload["reprint_of"], payload["reason"] = original.MessageID, input.Reason
	}
	return payload, nil
}
