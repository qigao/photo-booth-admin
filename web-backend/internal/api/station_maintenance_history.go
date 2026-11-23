package api

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"sort"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/devicecommand"
	"github.com/besscroft/picimpact/backend/internal/services/mqttprotocol"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const (
	maxStationHistorySamples = 25000 // 7 days at the default 30-second heartbeat is 20160 rows.
	maxStationHistoryEvents  = 40
	stationClockSkewSeconds  = 30
)

type stationHistoryWindow struct {
	duration time.Duration
	step     time.Duration
}

var stationHistoryWindows = map[string]stationHistoryWindow{
	"1h": {time.Hour, time.Minute}, "24h": {24 * time.Hour, 15 * time.Minute}, "7d": {7 * 24 * time.Hour, 2 * time.Hour},
}

type stationHistoryDuration struct {
	Online  int64 `json:"online_seconds"`
	Offline int64 `json:"offline_seconds"`
	Unknown int64 `json:"unknown_seconds"`
}

type stationHistoryBucket struct {
	From int64 `json:"from"`
	stationHistoryDuration
	CPU    *float64 `json:"cpu_percent"`
	RAM    *float64 `json:"memory_used_percent"`
	Disk   *float64 `json:"disk_used_percent"`
	meters [3]stationHistoryMean
}

type stationHistoryMean struct {
	total float64
	count int
}

func (m *stationHistoryMean) value() *float64 {
	if m.count == 0 {
		return nil
	}
	value := math.Round(m.total/float64(m.count)*10) / 10
	return &value
}

type stationHistoryPoint struct {
	observed int64
	received int64
	meters   [3]float64 // Negative marks a missing or invalid observation.
}

type stationHistoryEvent struct {
	ID     string `json:"id"`
	At     int64  `json:"at"`
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Status string `json:"status"`
	Target string `json:"target,omitempty"`
	Code   string `json:"code,omitempty"`
	Basis  string `json:"completion_basis,omitempty"`
}

type stationHistory struct {
	From       int64                  `json:"from"`
	To         int64                  `json:"to"`
	Step       int64                  `json:"step_seconds"`
	Truncated  bool                   `json:"truncated"`
	Summary    stationHistoryDuration `json:"summary"`
	Buckets    []stationHistoryBucket `json:"buckets"`
	Events     []stationHistoryEvent  `json:"events"`
	MoreEvents bool                   `json:"more_events"`
}

func GetStationMaintenanceHistory(c *gin.Context) {
	db := database.DB.WithContext(c.Request.Context())
	station, ok := readStationMaintenance(c, db)
	if !ok {
		return
	}
	window, ok := stationHistoryWindows[c.DefaultQuery("range", "24h")]
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "时间范围须为 1h、24h 或 7d"})
		return
	}
	end := time.Now().Unix()
	from := end - int64(window.duration/time.Second)
	points, earlier, truncated, err := loadStationHistoryPoints(db, station, from, end)
	if err != nil {
		maintenanceLoadError(c, err)
		return
	}
	history := buildStationHistory(points, from, end, int64(window.step/time.Second), earlier, truncated)
	history.Events, history.MoreEvents, err = stationHistoryEvents(db, station, from, end)
	if err != nil {
		maintenanceLoadError(c, err)
		return
	}
	c.JSON(http.StatusOK, history)
}

func loadStationHistoryPoints(db *gorm.DB, station models.Station, from, to int64) ([]stationHistoryPoint, bool, bool, error) {
	source := db.Model(&models.DeviceRecord{}).Select("created_at", "payload").
		Where("tenant_id = ? AND device_id = ? AND event_type = ? AND topic LIKE ?", station.TenantID, station.ID, "device.heartbeat", "%/trident/event")
	created := stationHistoryTimeColumn(db, "created_at")
	start := stationHistoryBoundary(db, from-int64(stationHeartbeatExpiry/time.Second))
	rows, err := source.Session(&gorm.Session{}).Where(created+" >= ? AND "+created+" < ?", start, stationHistoryBoundary(db, to)).
		Order(created + " DESC, id DESC").Limit(maxStationHistorySamples + 1).Rows()
	if err != nil {
		return nil, false, false, err
	}
	points, truncated, err := readStationHistoryRows(rows)
	if err != nil || truncated {
		return points, false, truncated, err
	}
	previous, err := source.Session(&gorm.Session{}).Where(created+" < ?", start).Order(created + " DESC, id DESC").Limit(16).Rows()
	if err != nil {
		return nil, false, false, err
	}
	baseline, _, err := readStationHistoryRows(previous)
	return points, len(baseline) > 0, false, err
}

func stationHistoryTimeColumn(db *gorm.DB, column string) string {
	if db.Dialector.Name() == "sqlite" {
		// SQLite stores times as text, including offsets from the writer.
		return "unixepoch(" + column + ")"
	}
	return column
}

func stationHistoryBoundary(db *gorm.DB, seconds int64) interface{} {
	if db.Dialector.Name() == "sqlite" {
		return seconds
	}
	return time.Unix(seconds, 0).UTC()
}

func readStationHistoryRows(rows *sql.Rows) ([]stationHistoryPoint, bool, error) {
	defer rows.Close()
	points := make([]stationHistoryPoint, 0, 256)
	for count := 0; rows.Next(); count++ {
		if count == maxStationHistorySamples {
			return points, true, nil
		}
		var received time.Time
		var raw []byte
		if err := rows.Scan(&received, &raw); err != nil {
			return nil, false, err
		}
		wire, err := mqttprotocol.Decode(raw)
		if err != nil {
			return nil, false, fmt.Errorf("decode recorded heartbeat: %w", err)
		}
		if wire.Kind != "telemetry" || wire.Name != "device.heartbeat" {
			return nil, false, fmt.Errorf("unexpected recorded heartbeat type %s/%s", wire.Kind, wire.Name)
		}
		at := received.Unix()
		if wire.Time > at+stationClockSkewSeconds || wire.Time+int64(stationHeartbeatExpiry/time.Second) <= at {
			continue
		}
		host, _ := wire.Data["host"].(map[string]interface{})
		points = append(points, stationHistoryPoint{
			observed: wire.Time, received: at,
			meters: [3]float64{stationPercent(host["cpu_usage_percent"]), stationCapacityUsed(host["memory"]), stationCapacityUsed(host["delivery_disk"])},
		})
	}
	return points, false, rows.Err()
}

func stationHistoryNumber(value interface{}) (float64, bool) {
	switch v := value.(type) {
	case json.Number:
		n, err := v.Float64()
		return n, err == nil && !math.IsNaN(n) && !math.IsInf(n, 0)
	case float64:
		return v, !math.IsNaN(v) && !math.IsInf(v, 0)
	default:
		return 0, false
	}
}

func stationPercent(value interface{}) float64 {
	if number, ok := stationHistoryNumber(value); ok && number >= 0 && number <= 100 {
		return number
	}
	return -1
}

func stationCapacityUsed(value interface{}) float64 {
	capacity, _ := value.(map[string]interface{})
	total, haveTotal := stationHistoryNumber(capacity["total_bytes"])
	free, haveFree := stationHistoryNumber(capacity["available_bytes"])
	if !haveTotal || !haveFree || total <= 0 || free < 0 || free > total {
		return -1
	}
	return (1 - free/total) * 100
}

func buildStationHistory(newestFirst []stationHistoryPoint, from, to, step int64, earlier, truncated bool) stationHistory {
	history := stationHistory{From: from, To: to, Step: step, Truncated: truncated, Buckets: make([]stationHistoryBucket, (to-from)/step)}
	for index := range history.Buckets {
		bucket := &history.Buckets[index]
		bucket.From = from + int64(index)*step
		bucket.Unknown = step
	}
	addDuration := func(begin, end int64, online bool) {
		for at := max(begin, from); at < min(end, to); {
			bucket := &history.Buckets[(at-from)/step]
			next := min(end, bucket.From+step)
			span := next - at
			bucket.Unknown -= span
			if online {
				bucket.Online += span
			} else {
				bucket.Offline += span
			}
			at = next
		}
	}
	known := earlier
	onlineUntil := from
	for index := len(newestFirst) - 1; index >= 0; index-- {
		point := newestFirst[index]
		if known && point.received > onlineUntil {
			addDuration(onlineUntil, point.received, false)
		}
		until := min(point.received, point.observed) + int64(stationHeartbeatExpiry/time.Second)
		addDuration(max(point.received, onlineUntil), until, true)
		onlineUntil = max(onlineUntil, until)
		known = true
		// Use the device observation time, clamped to receipt for future skew.
		at := min(point.observed, point.received)
		if at < from || at >= to {
			continue
		}
		bucket := &history.Buckets[(at-from)/step]
		for meter, value := range point.meters {
			if value >= 0 {
				bucket.meters[meter].total += value
				bucket.meters[meter].count++
			}
		}
	}
	if known {
		addDuration(onlineUntil, to, false)
	}
	for index := range history.Buckets {
		bucket := &history.Buckets[index]
		bucket.CPU, bucket.RAM, bucket.Disk = bucket.meters[0].value(), bucket.meters[1].value(), bucket.meters[2].value()
		history.Summary.Online += bucket.Online
		history.Summary.Offline += bucket.Offline
		history.Summary.Unknown += bucket.Unknown
	}
	return history
}

func stationHistoryEvents(db *gorm.DB, station models.Station, from, to int64) ([]stationHistoryEvent, bool, error) {
	start, end := time.Unix(from, 0).UTC(), time.Unix(to, 0).UTC()
	startArg, endArg := stationHistoryBoundary(db, from), stationHistoryBoundary(db, to)
	created, applied := stationHistoryTimeColumn(db, "created_at"), stationHistoryTimeColumn(db, "applied_at")
	scope := func() *gorm.DB { return db.Where("tenant_id = ? AND device_id = ?", station.TenantID, station.ID) }
	var faults []models.DeviceRecord
	if err := scope().Where("event_type = ? AND topic LIKE ? AND "+created+" >= ? AND "+created+" < ?", "maintenance.fault", "%/trident/event", startArg, endArg).
		Order(created + " DESC, id DESC").Limit(maxStationHistoryEvents + 1).Find(&faults).Error; err != nil {
		return nil, false, err
	}
	events := make([]stationHistoryEvent, 0, len(faults))
	for _, record := range faults {
		wire, err := mqttprotocol.Decode(record.Payload)
		if err != nil {
			return nil, false, fmt.Errorf("decode recorded maintenance fault: %w", err)
		}
		if wire.Kind != "event" || wire.Name != "maintenance.fault" {
			return nil, false, fmt.Errorf("unexpected recorded fault type %s/%s", wire.Kind, wire.Name)
		}
		events = append(events, stationHistoryEvent{ID: record.ID, At: record.CreatedAt.Unix(), Kind: "fault", Name: detailString(wire.Data, "component"),
			Status: detailString(wire.Data, "state"), Code: detailString(wire.Data, "code")})
	}
	var commands []models.DeviceCommandOutbox
	if err := scope().Select("id", "kind", "status", "created_at", "applied_at", "result_message_id", "result_json", "last_error", "expires_at", "attempts").
		Where("generation = ?", devicecommand.MaintenanceGeneration).
		Where("("+created+" >= ? AND "+created+" < ?) OR ("+applied+" >= ? AND "+applied+" < ?)", startArg, endArg, startArg, endArg).
		Order("COALESCE(" + applied + ", " + created + ") DESC, id DESC").Limit(maxStationHistoryEvents + 1).Find(&commands).Error; err != nil {
		return nil, false, err
	}
	for _, command := range commands {
		name := mqttprotocol.CommandName(command.Kind)
		if !command.CreatedAt.Before(start) && command.CreatedAt.Before(end) {
			events = append(events, stationHistoryEvent{ID: command.ID + ":start", At: command.CreatedAt.Unix(), Kind: "command", Name: name, Status: "submitted"})
		}
		if at := command.AppliedAt; at != nil && !at.Before(start) && at.Before(end) {
			view := maintenanceCommandView(command)
			result, _ := view["result"].(map[string]interface{})
			events = append(events, stationHistoryEvent{ID: command.ID + ":result", At: at.Unix(), Kind: "command", Name: name, Status: view["status"].(string),
				Target: detailString(result, "target"), Code: detailString(result, "error_code"), Basis: detailString(result, "completion_basis")})
		}
	}
	sort.SliceStable(events, func(i, j int) bool { return events[i].At > events[j].At })
	if len(events) > maxStationHistoryEvents {
		return events[:maxStationHistoryEvents], true, nil
	}
	return events, len(faults) > maxStationHistoryEvents || len(commands) > maxStationHistoryEvents, nil
}
