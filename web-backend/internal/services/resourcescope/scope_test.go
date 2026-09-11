package resourcescope

import (
	"testing"

	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestResolveDeviceUsesMQTTClientID(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:resource-scope-device-id?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.Station{}, &models.User{}, &models.PrinterDevice{}, &models.MQTTPrincipal{}))
	require.NoError(t, db.Create(&models.Tenant{
		ID: "tenant-a", Slug: "tenant-a", Name: "Tenant A", RegionID: "beijing", GroupID: "great-wall",
	}).Error)
	require.NoError(t, db.Create(&models.Station{
		ID: "4fc55867-cdb8-4458-9ba7-afca8e4e2867", TenantID: "tenant-a", Name: "Mutianyu Booth",
	}).Error)
	require.NoError(t, db.Create(&models.MQTTPrincipal{
		ID: "generated-client-id", TenantID: "tenant-a",
		OwnerType: models.MQTTPrincipalOwnerStation, OwnerID: "4fc55867-cdb8-4458-9ba7-afca8e4e2867",
		Username: "mutianyu-booth", Enabled: true, SyncStatus: models.MQTTPrincipalSyncSynced,
	}).Error)

	owner, err := ResolveDevice(db, "great-wall", "generated-client-id")
	require.NoError(t, err)
	require.Equal(t, "mutianyu-booth", owner.DeviceName)
	require.Equal(t, "4fc55867-cdb8-4458-9ba7-afca8e4e2867", owner.OwnerID)
	require.Equal(t, "beijing", owner.Scope.RegionID)

	_, err = ResolveDevice(db, "great-wall", "mutianyu-booth")
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
	_, err = ResolveDevice(db, "another-group", "generated-client-id")
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
}

func TestResolveDeviceByClientIDReturnsStoredTenantScope(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:resource-scope-service-topic?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.MQTTPrincipal{}))
	require.NoError(t, db.Create(&models.Tenant{
		ID: "tenant-a", Slug: "tenant-a", Name: "Tenant A", RegionID: "beijing", GroupID: "great-wall",
	}).Error)
	require.NoError(t, db.Create(&models.MQTTPrincipal{
		ID: "client-a", TenantID: "tenant-a", OwnerType: models.MQTTPrincipalOwnerStation,
		OwnerID: "station-a", Username: "station-user", Enabled: true,
	}).Error)

	owner, err := ResolveDeviceByClientID(db, "client-a")
	require.NoError(t, err)
	require.Equal(t, "tenant-a", owner.TenantID)
	require.Equal(t, "station-a", owner.OwnerID)
	require.Equal(t, Scope{RegionID: "beijing", GroupID: "great-wall"}, owner.Scope)
}
