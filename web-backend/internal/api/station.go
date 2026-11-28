package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/devicecommand"
	"github.com/besscroft/picimpact/backend/internal/services/deviceoutbox"
	"github.com/besscroft/picimpact/backend/internal/services/mqttprotocol"
	"github.com/besscroft/picimpact/backend/internal/services/mqttsync"
	"github.com/besscroft/picimpact/backend/internal/services/resourcescope"
	"github.com/besscroft/picimpact/backend/internal/services/rustfsadmin"
	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	publishStationCommand = func(tenantID, nodeID string, envelope devicecommand.Envelope) error {
		scope, err := resourcescope.LoadForTenant(database.DB, tenantID)
		if err != nil {
			return err
		}
		var station models.Station
		if err := database.DB.Select("id").Where("id = ? AND tenant_id = ?", nodeID, tenantID).First(&station).Error; err != nil {
			return err
		}
		clientID, err := mqttsync.ClientIDForOwner(database.DB, models.MQTTPrincipalOwnerStation, station.ID)
		if err != nil {
			return err
		}
		topic := mqttprotocol.DeviceTridentCommandTopic(scope.GroupID, clientID)
		payloadJSON, err := json.Marshal(envelope)
		if err != nil {
			return fmt.Errorf("encode station command: %w", err)
		}
		if _, err := deviceoutbox.Enqueue(nil, deviceoutbox.Message{
			MessageID: envelope.MessageID, OperationID: envelope.OperationID,
			TenantID: tenantID, DeviceID: nodeID, Topic: topic, Kind: envelope.Type,
			PayloadJSON: payloadJSON, CorrelationID: envelope.CorrelationID,
			CausationID: envelope.CausationID, AggregateID: envelope.AggregateID,
			Generation: envelope.Generation, AggregateSequence: envelope.AggregateSequence,
		}); err != nil {
			return err
		}
		requestDeviceCommandFlush()
		return nil
	}
	broadcastStationCommand = func(tenantID, operationID, commandType string, payload map[string]interface{}) error {
		var stations []models.Station
		if err := database.DB.Where("tenant_id = ?", tenantID).Find(&stations).Error; err != nil {
			return err
		}
		scope, err := resourcescope.LoadForTenant(database.DB, tenantID)
		if err != nil {
			return err
		}
		err = database.DB.Transaction(func(tx *gorm.DB) error {
			for _, station := range stations {
				clientID, err := mqttsync.ClientIDForOwner(tx, models.MQTTPrincipalOwnerStation, station.ID)
				if err != nil {
					return err
				}
				envelope, err := devicecommand.NewEnvelope(operationID, station.ID, commandType, payload)
				if err != nil {
					return err
				}
				payloadJSON, err := json.Marshal(envelope)
				if err != nil {
					return fmt.Errorf("encode broadcast station command: %w", err)
				}
				topic := mqttprotocol.DeviceTridentCommandTopic(scope.GroupID, clientID)
				if _, err := deviceoutbox.Enqueue(tx, deviceoutbox.Message{
					MessageID: envelope.MessageID, OperationID: envelope.OperationID,
					TenantID: tenantID, DeviceID: station.ID, Topic: topic, Kind: envelope.Type,
					PayloadJSON: payloadJSON, CorrelationID: envelope.CorrelationID,
					CausationID: envelope.CausationID, AggregateID: envelope.AggregateID,
					Generation: envelope.Generation, AggregateSequence: envelope.AggregateSequence,
				}); err != nil {
					return err
				}
			}
			return nil
		})
		if err == nil {
			requestDeviceCommandFlush()
		}
		return err
	}
)

func canManageStations(role string) bool {
	switch role {
	case "super_admin", "admin":
		return true
	default:
		return false
	}
}

func requireStationManager(c *gin.Context) bool {
	if !canManageStations(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return false
	}
	return true
}

type stationCommandInput struct {
	TenantID string                 `json:"tenant_id"`
	Type     string                 `json:"type" binding:"required"`
	Payload  map[string]interface{} `json:"payload"`
}

var legacyStationSerialPattern = regexp.MustCompile(`^[A-Z0-9][A-Z0-9._-]*$`)

func normalizeLegacyStationSerial(value, fallback string) (string, error) {
	serial := strings.ToUpper(strings.TrimSpace(value))
	if serial == "" {
		serial = strings.ToUpper(strings.TrimSpace(fallback))
	}
	if serial == "" || len(serial) > 64 || !legacyStationSerialPattern.MatchString(serial) {
		return "", fmt.Errorf("serial number may contain letters, digits, periods, hyphens and underscores")
	}
	return serial, nil
}

type stationCommandActor struct {
	UserID   string
	Role     string
	TenantID string
}

type stationCommandDispatchError struct {
	Status  int
	Message string
	Err     error
}

func (e *stationCommandDispatchError) Error() string {
	if e == nil {
		return ""
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	return e.Message
}

func stationCommandActorFromContext(c *gin.Context) stationCommandActor {
	return stationCommandActor{
		UserID:   c.GetString("user_id"),
		Role:     c.GetString("user_role"),
		TenantID: c.GetString("tenant_id"),
	}
}

func stationScopeDB(c *gin.Context, scope string) *gorm.DB {
	// Platform administrators may narrow a fleet read to one explicit
	// operator. The tenant id is ignored for dealer sessions so a client cannot
	// widen its own scope by adding a query parameter.
	if c.GetString("user_role") == "super_admin" {
		if tenantID := strings.TrimSpace(c.Query("tenant_id")); tenantID != "" {
			return database.DB.Where("tenant_id = ?", tenantID)
		}
	}
	return stationScopeDBForActor(stationCommandActorFromContext(c), scope)
}

// stationScopeFromRequest keeps platform-admin reads consistent across the
// fleet list, device detail, credentials and device-history endpoints. A
// platform administrator may explicitly narrow a request to the current
// tenant with scope=tenant; an omitted scope means the platform-wide view.
func stationScopeFromRequest(c *gin.Context) string {
	scope := strings.TrimSpace(c.Query("scope"))
	if scope == "" {
		if c.GetString("user_role") == "super_admin" {
			return "all"
		}
		return "tenant"
	}
	return scope
}

func stationScopeDBForActor(actor stationCommandActor, scope string) *gorm.DB {
	if actor.Role == "super_admin" && scope == "all" {
		return database.DB
	}
	db := database.DB
	if strings.TrimSpace(actor.TenantID) != "" {
		return db.Where("tenant_id = ?", actor.TenantID)
	}
	return db.Where("1 = 0")
}

func isValidStationCommandType(commandType string) bool {
	switch strings.TrimSpace(commandType) {
	case "os.status", "os.restart", "os.shutdown", "printer.status", "printer.start", "printer.stop", "printer.restart",
		"printer.spooler.restart", "print.cancel", "app.update", "photo_templates.update", "background.update", "screensaver.update":
		return false // These operations require the per-device maintenance policy and audit.
	default:
		return devicecommand.SupportedType(commandType)
	}
}

func resolvePersistedPricingCommandPayload(tenantID, commandType string, payload map[string]interface{}) (map[string]interface{}, error) {
	if commandType != "config_update" || payload["config_scope"] != "pricing" {
		return payload, nil
	}
	activePlan, _ := payload["active_plan"].(string)
	activePlan, pricePlan, err := loadPersistedTenantPricePlan(database.DB, tenantID, activePlan)
	if err != nil {
		return nil, err
	}

	resolved := make(map[string]interface{}, len(payload)+1)
	for key, value := range payload {
		resolved[key] = value
	}
	resolved["tenant_id"] = tenantID
	resolved["active_plan"] = activePlan
	resolved["price_plan"] = pricePlan
	return resolved, nil
}

func dispatchStationCommandForActor(actor stationCommandActor, stationID string, input stationCommandInput) (models.Station, devicecommand.Envelope, error) {
	var station models.Station
	if !canManageStations(actor.Role) {
		return station, devicecommand.Envelope{}, &stationCommandDispatchError{Status: http.StatusForbidden, Message: "Access denied"}
	}
	if !isValidStationCommandType(input.Type) {
		return station, devicecommand.Envelope{}, &stationCommandDispatchError{Status: http.StatusBadRequest, Message: "Unsupported station command"}
	}

	db := stationScopeDBForActor(actor, "all")
	if err := db.Where("id = ?", stationID).First(&station).Error; err != nil {
		return station, devicecommand.Envelope{}, &stationCommandDispatchError{Status: http.StatusNotFound, Message: "Station not found", Err: err}
	}
	resolvedPayload, err := resolvePersistedPricingCommandPayload(station.TenantID, input.Type, input.Payload)
	if err != nil {
		return station, devicecommand.Envelope{}, &stationCommandDispatchError{Status: http.StatusBadRequest, Message: "Invalid saved pricing plan", Err: err}
	}

	envelope, err := buildStationCommandEnvelope(station.ID, input.Type, resolvedPayload)
	if err != nil {
		return station, envelope, &stationCommandDispatchError{Status: http.StatusBadRequest, Message: "Invalid station command", Err: err}
	}
	if err := publishStationCommand(station.TenantID, station.ID, envelope); err != nil {
		return station, envelope, &stationCommandDispatchError{Status: http.StatusBadGateway, Message: "Failed to dispatch station command", Err: err}
	}
	return station, envelope, nil
}

func dispatchBroadcastStationCommandForActor(actor stationCommandActor, input stationCommandInput) (string, string, error) {
	if !canManageStations(actor.Role) {
		return "", "", &stationCommandDispatchError{Status: http.StatusForbidden, Message: "Access denied"}
	}
	if !isValidStationCommandType(input.Type) {
		return "", "", &stationCommandDispatchError{Status: http.StatusBadRequest, Message: "Unsupported station command"}
	}

	tenantID := strings.TrimSpace(actor.TenantID)
	if actor.Role == "super_admin" && strings.TrimSpace(input.TenantID) != "" {
		tenantID = strings.TrimSpace(input.TenantID)
	}
	if tenantID == "" {
		return "", "", &stationCommandDispatchError{Status: http.StatusBadRequest, Message: "tenant_id is required"}
	}

	if actor.Role == "super_admin" {
		var tenant models.Tenant
		if err := database.DB.Select("id").Where("id = ?", tenantID).First(&tenant).Error; err != nil {
			return tenantID, "", &stationCommandDispatchError{Status: http.StatusBadRequest, Message: "Unknown operator", Err: err}
		}
	}
	resolvedPayload, err := resolvePersistedPricingCommandPayload(tenantID, input.Type, input.Payload)
	if err != nil {
		return tenantID, "", &stationCommandDispatchError{Status: http.StatusBadRequest, Message: "Invalid saved pricing plan", Err: err}
	}

	operationID := resolveEnvelopeCommandID(resolvedPayload)
	if err := broadcastStationCommand(tenantID, operationID, input.Type, resolvedPayload); err != nil {
		return tenantID, operationID, &stationCommandDispatchError{Status: http.StatusBadGateway, Message: "Failed to dispatch broadcast command", Err: err}
	}
	return tenantID, operationID, nil
}

// GetStationCommandResult returns the authoritative outbox state for one station operation.
func GetStationCommandResult(c *gin.Context) {
	if !requireStationManager(c) {
		return
	}

	stationID := strings.TrimSpace(c.Param("id"))
	operationID := strings.TrimSpace(c.Param("operation_id"))
	if stationID == "" || operationID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "station id and operation_id are required"})
		return
	}

	var command models.DeviceCommandOutbox
	if err := stationScopeDB(c, "all").
		Where("device_id = ? AND operation_id = ?", stationID, operationID).
		First(&command).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Station command not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load station command"})
		return
	}

	var result map[string]interface{}
	if len(command.ResultJSON) > 0 {
		if err := json.Unmarshal(command.ResultJSON, &result); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Station command result is invalid"})
			return
		}
	}
	commandType := command.Kind
	if command.Generation == devicecommand.MaintenanceGeneration {
		commandType = mqttprotocol.CommandName(command.Kind)
	}
	c.JSON(http.StatusOK, gin.H{
		"operation_id":      command.OperationID,
		"message_id":        command.MessageID,
		"device_id":         command.DeviceID,
		"command_type":      commandType,
		"status":            command.Status,
		"receipt_status":    maintenanceCommandView(command)["status"],
		"created_at":        command.CreatedAt,
		"expires_at":        command.ExpiresAt,
		"last_error":        command.LastError,
		"result_message_id": command.ResultMessageID,
		"result":            result,
	})
}

type stationMQTTStatus struct {
	Category   string    `json:"category,omitempty"`
	EventType  string    `json:"event_type,omitempty"`
	Status     string    `json:"status,omitempty"`
	Message    string    `json:"message"`
	ObservedAt time.Time `json:"observed_at"`
}

type stationRecentSale struct {
	Currency    string  `json:"currency"`
	Amount      float64 `json:"amount"`
	OrderCount  int64   `json:"order_count"`
	PrintCopies int64   `json:"print_copies"`
}

type stationListItem struct {
	models.Station
	MQTTStatus      *stationMQTTStatus     `json:"mqtt_status,omitempty"`
	RecentSales     []stationRecentSale    `json:"recent_sales,omitempty"`
	LatestOperation gin.H                  `json:"latest_operation,omitempty"`
	CommandOptions  *stationCommandOptions `json:"command_options,omitempty"`
}

func latestStationOperations(db *gorm.DB, stationIDs []string) (map[string]gin.H, error) {
	result := make(map[string]gin.H)
	if len(stationIDs) == 0 {
		return result, nil
	}
	var rows []models.DeviceCommandOutbox
	err := db.Raw(`
		SELECT recent.* FROM (
			SELECT commands.*, ROW_NUMBER() OVER (
				PARTITION BY commands.device_id ORDER BY commands.created_at DESC, commands.id DESC
			) AS position
			FROM device_command_outboxes AS commands
			JOIN stations ON stations.id = commands.device_id AND stations.tenant_id = commands.tenant_id
			WHERE commands.device_id IN ? AND (commands.generation = ?
				OR (commands.kind = 'config_update' AND commands.payload_json -> 'payload' ->> 'config_scope' = 'pricing'))
		) AS recent WHERE recent.position = 1`, stationIDs, devicecommand.MaintenanceGeneration).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		view := maintenanceCommandView(row)
		summary := gin.H{"operation_id": row.OperationID, "command_type": view["command_type"], "status": view["status"], "created_at": row.CreatedAt}
		if details, ok := view["result"].(map[string]interface{}); ok {
			if basis, ok := details["completion_basis"].(string); ok {
				summary["result"] = gin.H{"completion_basis": basis}
			}
		}
		result[row.DeviceID] = summary
	}
	return result, nil
}

type stationRecentSaleRow struct {
	DeviceID    string
	Currency    string
	Amount      float64
	OrderCount  int64
	PrintCopies int64
}

func stationRecordMessage(record models.DeviceRecord) (string, string) {
	var payload map[string]interface{}
	if err := json.Unmarshal(record.Payload, &payload); err != nil {
		return record.EventType, ""
	}
	lookup := func(values map[string]interface{}, key string) string {
		value, _ := values[key].(string)
		return strings.TrimSpace(value)
	}
	message := lookup(payload, "message")
	status := lookup(payload, "status")
	for _, key := range []string{"payload", "data"} {
		if nested, ok := payload[key].(map[string]interface{}); ok {
			if message == "" {
				message = lookup(nested, "message")
			}
			if status == "" {
				status = lookup(nested, "status")
			}
		}
	}
	if message == "" {
		message = record.EventType
	}
	return message, status
}

func latestStationMQTTStatuses(stationIDs []string) (map[string]stationMQTTStatus, error) {
	statuses := make(map[string]stationMQTTStatus, len(stationIDs))
	if len(stationIDs) == 0 {
		return statuses, nil
	}
	var records []models.DeviceRecord
	err := database.DB.Raw(`
		SELECT * FROM (
			SELECT device_records.*, ROW_NUMBER() OVER (
				PARTITION BY device_id ORDER BY created_at DESC, id DESC
			) AS device_row_number
			FROM device_records
			WHERE status = ? AND device_id IN ?
		) latest_device_records
		WHERE device_row_number = 1`, models.DeviceRecordStatusAccepted, stationIDs).Scan(&records).Error
	if err != nil {
		return nil, err
	}
	for _, record := range records {
		message, status := stationRecordMessage(record)
		statuses[record.DeviceID] = stationMQTTStatus{
			Category: record.Category, EventType: record.EventType, Status: status,
			Message: message, ObservedAt: record.CreatedAt,
		}
	}
	return statuses, nil
}

func recentStationSales(stationIDs []string, cutoff time.Time) (map[string][]stationRecentSale, error) {
	totals := make(map[string][]stationRecentSale, len(stationIDs))
	if len(stationIDs) == 0 {
		return totals, nil
	}
	var rows []stationRecentSaleRow
	err := database.DB.Table("print_orders").
		Select("print_orders.device_id, COALESCE(NULLIF(payments.currency, ''), 'CNY') AS currency, SUM(payments.amount) AS amount, COUNT(DISTINCT print_orders.id) AS order_count, COALESCE(SUM(print_orders.print_copies), 0) AS print_copies").
		Joins("JOIN payments ON payments.order_id = print_orders.id").
		Where("print_orders.deleted_at IS NULL AND payments.deleted_at IS NULL").
		Where("payments.status = ? AND payments.confirmed_at IS NOT NULL AND payments.confirmed_at >= ?", "success", cutoff).
		Where("print_orders.device_id IN ?", stationIDs).
		Group("print_orders.device_id, COALESCE(NULLIF(payments.currency, ''), 'CNY')").
		Order("print_orders.device_id, currency").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		totals[row.DeviceID] = append(totals[row.DeviceID], stationRecentSale{
			Currency: row.Currency, Amount: row.Amount, OrderCount: row.OrderCount, PrintCopies: row.PrintCopies,
		})
	}
	return totals, nil
}

func ListStationLocations(c *gin.Context) {
	if !requireStationManager(c) {
		return
	}
	if c.GetString("user_role") != "super_admin" && strings.TrimSpace(GetTenantID(c)) == "" {
		c.JSON(http.StatusForbidden, gin.H{"error": "Operator scope is required"})
		return
	}
	locations := make([]string, 0)
	db := stationScopeDB(c, stationScopeFromRequest(c)).Model(&models.Station{})
	if err := db.Distinct("TRIM(location)").Where("TRIM(location) <> ''").
		Order("TRIM(location)").Pluck("TRIM(location)", &locations).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load device locations"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"locations": locations})
}

// ListStations returns all stations belonging to the current tenant
func ListStations(c *gin.Context) {
	if !requireStationManager(c) {
		return
	}

	scope := stationScopeFromRequest(c)
	db := stationScopeDB(c, scope).Model(&models.Station{})
	if model := strings.TrimSpace(c.Query("model")); model != "" {
		db = db.Where("stations.type = ?", model)
	}
	var recentSalesCutoff *time.Time
	if rawMinutes := strings.TrimSpace(c.Query("recent_sales_minutes")); rawMinutes != "" {
		minutes, err := strconv.Atoi(rawMinutes)
		if err != nil || minutes < 1 || minutes > 1440 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "recent_sales_minutes must be between 1 and 1440"})
			return
		}
		cutoff := time.Now().UTC().Add(-time.Duration(minutes) * time.Minute)
		recentSalesCutoff = &cutoff
		recentDeviceIDs := database.DB.Model(&models.PrintOrder{}).
			Distinct("print_orders.device_id").
			Joins("JOIN payments ON payments.order_id = print_orders.id").
			Where("print_orders.deleted_at IS NULL").
			Where("payments.deleted_at IS NULL AND payments.status = ?", "success").
			Where("payments.confirmed_at IS NOT NULL AND payments.confirmed_at >= ?", cutoff)
		db = db.Where("stations.id IN (?)", recentDeviceIDs)
	}
	page, pageSize := boundedPageQuery(c, 20, 100)
	var total int64
	if err := db.Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count stations"})
		return
	}
	var stations []models.Station
	if err := db.Order("stations.created_at desc").Order("stations.id desc").Offset((page - 1) * pageSize).Limit(pageSize).Find(&stations).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch stations"})
		return
	}
	if err := mqttsync.AttachStoredPrincipalsToStations(database.DB, stations); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load station MQTT credentials", "details": err.Error()})
		return
	}
	sanitizeStationsMQTT(stations)
	stationIDs := make([]string, 0, len(stations))
	for _, station := range stations {
		stationIDs = append(stationIDs, station.ID)
	}
	mqttStatuses, err := latestStationMQTTStatuses(stationIDs)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load station MQTT status"})
		return
	}
	var latestOperations map[string]gin.H
	if c.Query("latest_operation") == "1" {
		latestOperations, err = latestStationOperations(database.DB.WithContext(c.Request.Context()), stationIDs)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "无法读取设备操作状态"})
			return
		}
	}
	var commandOptions map[string]stationCommandOptions
	if c.Query("command_options") == "1" {
		commandOptions, err = stationListCommandOptions(database.DB.WithContext(c.Request.Context()), stations, c.GetString("user_role"))
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "无法读取设备运维能力"})
			return
		}
	}
	recentSales := map[string][]stationRecentSale{}
	if recentSalesCutoff != nil {
		recentSales, err = recentStationSales(stationIDs, *recentSalesCutoff)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load recent station sales"})
			return
		}
	}
	items := make([]stationListItem, 0, len(stations))
	for _, station := range stations {
		station.FieldQR = deviceQR(station.TenantID, station.ID)
		item := stationListItem{Station: station, RecentSales: recentSales[station.ID], LatestOperation: latestOperations[station.ID]}
		if options, ok := commandOptions[station.ID]; ok {
			item.CommandOptions = &options
		}
		if status, ok := mqttStatuses[station.ID]; ok {
			item.MQTTStatus = &status
		}
		items = append(items, item)
	}
	storageAdmin, storageErr := rustfsadmin.FromEnv(mqttprotocol.DomainID())
	if storageErr != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load storage sync configuration"})
		return
	}
	storageSyncEnabled := storageAdmin != nil
	c.JSON(http.StatusOK, gin.H{"storage_sync_enabled": storageSyncEnabled, "stations": items, "total": total, "page": page, "page_size": pageSize, "pages": paginationPages(total, pageSize)})
}

// GetStation returns one station belonging to the current scope.
func GetStation(c *gin.Context) {
	if !requireStationManager(c) {
		return
	}

	id := strings.TrimSpace(c.Param("id"))
	if id == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "station id is required"})
		return
	}

	var station models.Station
	if err := stationScopeDB(c, stationScopeFromRequest(c)).Where("id = ?", id).First(&station).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Station not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch station"})
		return
	}

	stationList := []models.Station{station}
	if err := mqttsync.AttachStoredPrincipalsToStations(database.DB, stationList); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load station MQTT credentials", "details": err.Error()})
		return
	}
	station = stationList[0]
	station.FieldQR = deviceQR(station.TenantID, station.ID)
	sanitizeStationMQTT(&station)
	c.JSON(http.StatusOK, station)
}

// GetStationMQTTCredentials returns the station MQTT credentials for manual device provisioning.
func GetStationMQTTCredentials(c *gin.Context) {
	if !requireStationManager(c) {
		return
	}

	id := c.Param("id")
	db := stationScopeDB(c, stationScopeFromRequest(c))

	var station models.Station
	if err := db.Where("id = ?", id).First(&station).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Station not found"})
		return
	}

	stationList := []models.Station{station}
	if err := mqttsync.AttachStoredPrincipalsToStations(database.DB, stationList); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load station MQTT credentials", "details": err.Error()})
		return
	}
	station = stationList[0]
	if station.MQTT == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Station MQTT credentials not found"})
		return
	}
	if !station.MQTT.Enabled {
		c.JSON(http.StatusNotFound, gin.H{"error": "Station MQTT credentials not found"})
		return
	}
	if station.MQTT.SyncStatus != models.MQTTPrincipalSyncSynced {
		c.JSON(http.StatusConflict, gin.H{"error": "Station MQTT credentials have not been synchronized"})
		return
	}

	credential, err := newMQTTCredentialResponse(station.MQTT)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Station MQTT credentials are invalid", "details": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"mqtt": credential})
}

// SyncStationMQTTCredentials provisions or retries the MQTT identity of an existing station.
func SyncStationMQTTCredentials(c *gin.Context) {
	if !requireStationManager(c) {
		return
	}

	var principal *models.MQTTPrincipal
	var syncErr error
	err := stationScopeDB(c, stationScopeFromRequest(c)).Transaction(func(tx *gorm.DB) error {
		var station models.Station
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&station, "id = ?", c.Param("id")).Error; err != nil {
			return err
		}
		if station.Status == "disabled" || station.Status == "blocked" {
			return &stationCommandDispatchError{Status: http.StatusConflict, Message: "设备已停用或被阻止"}
		}

		// Start a fresh query on the same transaction so the station scope does
		// not carry across to the principal or tenant tables.
		db := tx.Session(&gorm.Session{NewDB: true})
		var existing models.MQTTPrincipal
		err := db.First(&existing, "owner_type = ? AND owner_id = ?", models.MQTTPrincipalOwnerStation, station.ID).Error
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			principal, err = mqttsync.EnsurePrincipalForStation(db, station)
			if err != nil {
				return err
			}
		case err != nil:
			return err
		case existing.TenantID != station.TenantID:
			return errors.New("station MQTT principal tenant mismatch")
		case !existing.Enabled:
			return &stationCommandDispatchError{Status: http.StatusConflict, Message: "设备 MQTT 凭据已停用"}
		default:
			principal = &existing
		}
		if principal.SyncStatus != models.MQTTPrincipalSyncSynced {
			// The sync service records a newly issued token and failure details
			// for recovery even if Flowie or storage only completed part of it.
			syncErr = mqttsync.SyncPrincipal(c.Request.Context(), db, principal)
		}
		return nil
	})
	var failure *stationCommandDispatchError
	switch {
	case errors.As(err, &failure):
		c.JSON(failure.Status, gin.H{"error": failure.Message})
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "Station not found"})
	case err != nil:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "无法准备设备 MQTT 凭据"})
	case syncErr != nil:
		c.JSON(http.StatusBadGateway, gin.H{"error": "MQTT 凭据同步失败", "details": syncErr.Error(), "mqtt": sanitizeMQTTPrincipal(principal)})
	default:
		c.JSON(http.StatusOK, gin.H{"mqtt": sanitizeMQTTPrincipal(principal)})
	}
}

// CreateStation adds a new station to the tenant
func CreateStation(c *gin.Context) {
	if !requireStationManager(c) {
		return
	}

	tenantID := GetTenantID(c)

	var input struct {
		TenantID  string   `json:"tenant_id"`
		Name      string   `json:"name" binding:"required"`
		Serial    string   `json:"serial"`
		Type      string   `json:"type"`
		Location  string   `json:"location"`
		Latitude  *float64 `json:"latitude"`
		Longitude *float64 `json:"longitude"`
		Config    string   `json:"config"`
	}

	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if c.GetString("user_role") == "super_admin" && strings.TrimSpace(input.TenantID) != "" {
		tenantID = strings.TrimSpace(input.TenantID)
	}
	if tenantID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "tenant_id is required"})
		return
	}
	stationName, err := mqttsync.StationUsername(input.Name)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	serial, err := normalizeLegacyStationSerial(input.Serial, input.Name)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	var serialCount int64
	if err := database.DB.Unscoped().Model(&models.Station{}).Where("serial = ?", serial).Count(&serialCount).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to validate device serial"})
		return
	}
	if serialCount > 0 {
		c.JSON(http.StatusConflict, gin.H{"error": "This serial number is unavailable"})
		return
	}
	var usernameCount int64
	if err := database.DB.Unscoped().Model(&models.MQTTPrincipal{}).
		Where("username = ?", stationName).Count(&usernameCount).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to validate station MQTT username"})
		return
	}
	if usernameCount != 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "A device with this MQTT username already exists"})
		return
	}

	station := models.Station{
		Name:      stationName,
		Serial:    serial,
		TenantID:  tenantID,
		Type:      input.Type,
		Location:  input.Location,
		Latitude:  input.Latitude,
		Longitude: input.Longitude,
		Config:    []byte(input.Config),
	}

	var principal *models.MQTTPrincipal
	if err := database.DB.Transaction(func(tx *gorm.DB) error {
		if createErr := tx.Create(&station).Error; createErr != nil {
			return createErr
		}
		var ensureErr error
		principal, ensureErr = mqttsync.EnsurePrincipalForStation(tx, station)
		return ensureErr
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create station and prepare MQTT credentials"})
		return
	}
	if principal != nil {
		if err := mqttsync.SyncPrincipal(c.Request.Context(), database.DB, principal); err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": "Station created but MQTT sync failed", "details": err.Error(), "station_id": station.ID})
			return
		}
		station.MQTT = principal
	}
	sanitizeStationMQTT(&station)

	c.JSON(http.StatusOK, station)
}

// UpdateStation updates an existing station
func UpdateStation(c *gin.Context) {
	if !requireStationManager(c) {
		return
	}

	db := stationScopeDB(c, "all")
	id := c.Param("id")

	var station models.Station
	if err := db.Where("id = ?", id).First(&station).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Station not found"})
		return
	}
	if _, canManage := resourcePermission(database.DB, station.TenantID, c.GetString("user_role"), "devices"); !canManage {
		c.JSON(http.StatusForbidden, gin.H{"error": "当前角色没有设备管理权限"})
		return
	}

	var input map[string]interface{}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// Prevent updating TenantID or ID via this endpoint
	delete(input, "tenant_id")
	delete(input, "id")

	// If config is provided as string, convert to datatypes.JSON ([]byte)
	if config, ok := input["config"].(string); ok {
		input["config"] = datatypes.JSON([]byte(config))
	}

	if err := db.Model(&station).Updates(input).Error; err != nil {
		log.Printf("Failed to update station %s: %v", id, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update station"})
		return
	}
	if err := db.Where("id = ?", id).First(&station).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to reload updated station"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "Station updated successfully"})
}

// DeleteStation removes a station
func DeleteStation(c *gin.Context) {
	if !requireStationManager(c) {
		return
	}

	var revokeErr error
	err := stationScopeDB(c, "all").Transaction(func(tx *gorm.DB) error {
		var station models.Station
		if err := tx.Select("id").Clauses(clause.Locking{Strength: "UPDATE"}).First(&station, "id = ?", c.Param("id")).Error; err != nil {
			return err
		}
		db := tx.Session(&gorm.Session{NewDB: true})
		revokeErr = mqttsync.DeletePrincipalForOwner(c.Request.Context(), db, models.MQTTPrincipalOwnerStation, station.ID)
		if revokeErr != nil {
			return nil // Keep any sync failure status recorded by the revocation attempt.
		}
		return db.Delete(&station).Error
	})
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "Station not found"})
	case err != nil:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete station"})
	case revokeErr != nil:
		c.JSON(http.StatusBadGateway, gin.H{"error": "Failed to revoke station MQTT credentials", "details": revokeErr.Error()})
	default:
		c.JSON(http.StatusOK, gin.H{"message": "Station deleted successfully"})
	}
}

// SendStationCommand publishes a command to a single station.
func SendStationCommand(c *gin.Context) {
	if !requireStationManager(c) {
		return
	}

	var input stationCommandInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	station, envelope, err := dispatchStationCommandForActor(stationCommandActorFromContext(c), c.Param("id"), input)
	if err != nil {
		status := http.StatusInternalServerError
		message := "Failed to dispatch station command"
		if dispatchErr, ok := err.(*stationCommandDispatchError); ok {
			status = dispatchErr.Status
			message = dispatchErr.Message
		}
		LogSecurityEvent(c, "", "", station.TenantID, "station_command", "failed", fmt.Sprintf("station_id=%s type=%s error=%v", station.ID, input.Type, err))
		c.JSON(status, gin.H{"error": message})
		return
	}

	LogSecurityEvent(c, "", "", station.TenantID, "station_command", "success", fmt.Sprintf("station_id=%s type=%s", station.ID, input.Type))
	c.JSON(http.StatusOK, gin.H{"message": "Station command dispatched", "operation_id": envelope.OperationID,
		"message_id": envelope.MessageID, "command_type": mqttprotocol.CommandName(envelope.Type), "status": "pending"})
}

// BroadcastStationCommand publishes a command to every station in a tenant.
func BroadcastStationCommand(c *gin.Context) {
	if !requireStationManager(c) {
		return
	}

	var input stationCommandInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	tenantID, _, err := dispatchBroadcastStationCommandForActor(stationCommandActorFromContext(c), input)
	if err != nil {
		status := http.StatusInternalServerError
		message := "Failed to dispatch broadcast command"
		if dispatchErr, ok := err.(*stationCommandDispatchError); ok {
			status = dispatchErr.Status
			message = dispatchErr.Message
		}
		LogSecurityEvent(c, "", "", tenantID, "station_broadcast_command", "failed", fmt.Sprintf("type=%s error=%v", input.Type, err))
		c.JSON(status, gin.H{"error": message})
		return
	}

	LogSecurityEvent(c, "", "", tenantID, "station_broadcast_command", "success", fmt.Sprintf("type=%s", input.Type))
	c.JSON(http.StatusOK, gin.H{"message": "Broadcast command dispatched"})
}
