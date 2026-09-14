package database

import (
	"testing"

	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/stretchr/testify/require"
)

func TestSeedDemoDataIsIdempotentAndCoversAdminLists(t *testing.T) {
	db, err := NewTestConnection()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&models.Tenant{}, &models.User{}, &models.Station{}, &models.Payment{},
		&models.PrintOrder{}, &models.OperationAlert{}, &models.OperationTicket{},
		&models.ServiceRequest{}, &models.SupplyProfile{}, &models.SupplyInventory{},
		&models.SupplyLoad{}, &models.AuditLog{}, &models.ConfigurationDraft{},
		&models.PhotoRetentionPolicy{}, &models.DeviceRecord{},
	))

	first, err := SeedDemoData(db)
	require.NoError(t, err)
	second, err := SeedDemoData(db)
	require.NoError(t, err)
	require.Equal(t, first, second)
	require.Equal(t, DemoSeedSummary{Operators: 2, Users: 3, Devices: 4, Orders: 8, Payments: 8, Alerts: 2, Tickets: 2, ServiceRequests: 2, AuditLogs: 6}, first)

	var tenants, stations, orders, auditLogs int64
	require.NoError(t, db.Model(&models.Tenant{}).Where("id LIKE ?", "demo-%").Count(&tenants).Error)
	require.NoError(t, db.Model(&models.Station{}).Where("id LIKE ?", "demo-%").Count(&stations).Error)
	require.NoError(t, db.Model(&models.PrintOrder{}).Where("id LIKE ?", "demo-%").Count(&orders).Error)
	require.NoError(t, db.Model(&models.AuditLog{}).Where("id LIKE ?", "demo-%").Count(&auditLogs).Error)
	require.EqualValues(t, 2, tenants)
	require.EqualValues(t, 4, stations)
	require.EqualValues(t, 8, orders)
	require.EqualValues(t, 6, auditLogs)

	var seededStations []models.Station
	require.NoError(t, db.Where("id LIKE ?", "demo-device-%").Order("id").Find(&seededStations).Error)
	require.Len(t, seededStations, 4)
	for _, station := range seededStations {
		require.NotNil(t, station.Latitude, "seeded station %s must appear on the map", station.ID)
		require.NotNil(t, station.Longitude, "seeded station %s must appear on the map", station.ID)
		require.InDelta(t, 0, *station.Latitude, 90)
		require.InDelta(t, 0, *station.Longitude, 180)
	}

	var deviceRecords int64
	require.NoError(t, db.Model(&models.DeviceRecord{}).Where("id LIKE ?", "demo-device-record-%").Count(&deviceRecords).Error)
	require.EqualValues(t, 4, deviceRecords)
}
