// Package migration contains explicit, non-destructive import primitives for
// moving the legacy Node identity/device core into the Go service.
package migration

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/besscroft/picimpact/backend/internal/models"
	"gorm.io/gorm"
)

const snapshotVersion = 1

var (
	usernamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	slugPattern     = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
)

// Snapshot is the neutral, JSON-serializable input produced by the legacy
// exporter. It intentionally contains no password hashes, device credentials,
// sessions, payment history, uploaded media, or MQTT secrets.
type Snapshot struct {
	Version    int        `json:"version"`
	Source     string     `json:"source"`
	ExportedAt string     `json:"exported_at,omitempty"`
	Operators  []Operator `json:"operators"`
	Users      []User     `json:"users"`
	Locations  []Location `json:"locations"`
	Devices    []Device   `json:"devices"`
}

type Operator struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

type User struct {
	ID          string `json:"id"`
	OperatorID  string `json:"operator_id"`
	Username    string `json:"username"`
	Role        string `json:"role"`
	ContactName string `json:"contact_name,omitempty"`
	Phone       string `json:"phone,omitempty"`
	Address     string `json:"address,omitempty"`
}

type Location struct {
	ID         string   `json:"id"`
	OperatorID string   `json:"operator_id"`
	Name       string   `json:"name"`
	Address    string   `json:"address"`
	Latitude   *float64 `json:"latitude,omitempty"`
	Longitude  *float64 `json:"longitude,omitempty"`
}

type Device struct {
	ID         string `json:"id"`
	OperatorID string `json:"operator_id"`
	LocationID string `json:"location_id"`
	Name       string `json:"name"`
	Serial     string `json:"serial"`
	Model      string `json:"model"`
	Status     string `json:"status,omitempty"`
}

type ImportOptions struct {
	DryRun        bool
	AccountDomain string
}

type ImportReport struct {
	OperatorsCreated  int `json:"operators_created"`
	OperatorsExisting int `json:"operators_existing"`
	UsersCreated      int `json:"users_created"`
	UsersExisting     int `json:"users_existing"`
	LocationsMapped   int `json:"locations_mapped"`
	StationsCreated   int `json:"stations_created"`
	StationsExisting  int `json:"stations_existing"`
}

// ValidateSnapshot checks all references and rejects ambiguous identities
// before any target database is touched.
func ValidateSnapshot(snapshot Snapshot, accountDomain string) error {
	if snapshot.Version != snapshotVersion {
		return fmt.Errorf("unsupported snapshot version %d", snapshot.Version)
	}
	if strings.TrimSpace(snapshot.Source) != "legacy-node" {
		return errors.New("snapshot source must be legacy-node")
	}
	domain := normalizeDomain(accountDomain)
	if domain == "" || strings.Contains(domain, "@") {
		return errors.New("account domain is required")
	}

	operators := make(map[string]Operator, len(snapshot.Operators))
	slugs := make(map[string]string, len(snapshot.Operators))
	for _, operator := range snapshot.Operators {
		id, name, slug := strings.TrimSpace(operator.ID), strings.TrimSpace(operator.Name), strings.ToLower(strings.TrimSpace(operator.Slug))
		if id == "" || name == "" {
			return errors.New("operator id and name are required")
		}
		if !slugPattern.MatchString(slug) {
			return fmt.Errorf("operator %q has invalid slug", id)
		}
		if _, ok := operators[id]; ok {
			return fmt.Errorf("duplicate operator %q", id)
		}
		if previous, ok := slugs[slug]; ok && previous != id {
			return fmt.Errorf("operator slug %q is ambiguous", slug)
		}
		operator.ID, operator.Name, operator.Slug = id, name, slug
		operators[id], slugs[slug] = operator, id
	}

	users := make(map[string]User, len(snapshot.Users))
	userKeys := make(map[string]string, len(snapshot.Users))
	for _, user := range snapshot.Users {
		id, operatorID, username := strings.TrimSpace(user.ID), strings.TrimSpace(user.OperatorID), strings.ToLower(strings.TrimSpace(user.Username))
		if id == "" || operatorID == "" || username == "" {
			return errors.New("user id, operator_id and username are required")
		}
		if _, ok := operators[operatorID]; !ok {
			return fmt.Errorf("user %q references unknown operator %q", id, operatorID)
		}
		if strings.Contains(username, "@") {
			return fmt.Errorf("username %q must not include a domain", username)
		}
		if !usernamePattern.MatchString(username) {
			return fmt.Errorf("username %q is invalid", username)
		}
		role := normalizeRole(user.Role)
		if role == "" {
			return fmt.Errorf("user %q has unsupported role %q", id, user.Role)
		}
		key := operatorID + "\x00" + username
		if previous, ok := userKeys[key]; ok && previous != id {
			return fmt.Errorf("username %q is duplicated in operator %q", username, operatorID)
		}
		user.ID, user.OperatorID, user.Username, user.Role = id, operatorID, username, role
		users[id], userKeys[key] = user, id
	}

	locations := make(map[string]Location, len(snapshot.Locations))
	for _, location := range snapshot.Locations {
		id, operatorID, name := strings.TrimSpace(location.ID), strings.TrimSpace(location.OperatorID), strings.TrimSpace(location.Name)
		if id == "" || operatorID == "" || name == "" {
			return errors.New("location id, operator_id and name are required")
		}
		if _, ok := operators[operatorID]; !ok {
			return fmt.Errorf("location %q references unknown operator %q", id, operatorID)
		}
		if _, ok := locations[id]; ok {
			return fmt.Errorf("duplicate location %q", id)
		}
		if location.Latitude != nil && (*location.Latitude < -90 || *location.Latitude > 90) {
			return fmt.Errorf("location %q has invalid latitude", id)
		}
		if location.Longitude != nil && (*location.Longitude < -180 || *location.Longitude > 180) {
			return fmt.Errorf("location %q has invalid longitude", id)
		}
		location.ID, location.OperatorID, location.Name = id, operatorID, name
		locations[id] = location
	}

	devices := make(map[string]Device, len(snapshot.Devices))
	serials := make(map[string]string, len(snapshot.Devices))
	for _, device := range snapshot.Devices {
		id, operatorID, locationID, name, serial := strings.TrimSpace(device.ID), strings.TrimSpace(device.OperatorID), strings.TrimSpace(device.LocationID), strings.TrimSpace(device.Name), strings.ToUpper(strings.TrimSpace(device.Serial))
		if id == "" || operatorID == "" || locationID == "" || name == "" || serial == "" {
			return errors.New("device id, operator_id, location_id, name and serial are required")
		}
		if _, ok := operators[operatorID]; !ok {
			return fmt.Errorf("device %q references unknown operator %q", id, operatorID)
		}
		location, ok := locations[locationID]
		if !ok || location.OperatorID != operatorID {
			return fmt.Errorf("device %q references an invalid location", id)
		}
		if _, ok := devices[id]; ok {
			return fmt.Errorf("duplicate device %q", id)
		}
		if previous, ok := serials[serial]; ok && previous != id {
			return fmt.Errorf("device serial %q is duplicated", serial)
		}
		if strings.TrimSpace(device.Model) == "" {
			return fmt.Errorf("device %q model is required", id)
		}
		device.ID, device.OperatorID, device.LocationID, device.Name, device.Serial = id, operatorID, locationID, name, serial
		devices[id], serials[serial] = device, id
	}
	return nil
}

// ImportSnapshot applies only the validated core identity/device records. It
// is idempotent by source IDs and refuses conflicting records. DryRun performs
// all validation and conflict checks but never writes.
func ImportSnapshot(db *gorm.DB, snapshot Snapshot, options ImportOptions) (ImportReport, error) {
	if db == nil {
		return ImportReport{}, errors.New("target database is required")
	}
	domain := normalizeDomain(options.AccountDomain)
	if domain == "" {
		domain = "my-photo.xyz"
	}
	if err := ValidateSnapshot(snapshot, domain); err != nil {
		return ImportReport{}, err
	}
	var report ImportReport
	apply := func(tx *gorm.DB) error {
		for _, operator := range snapshot.Operators {
			var current models.Tenant
			err := tx.Unscoped().Where("id = ?", operator.ID).First(&current).Error
			switch {
			case errors.Is(err, gorm.ErrRecordNotFound):
				if err := tx.Where("slug = ?", operator.Slug).First(&models.Tenant{}).Error; err == nil {
					return fmt.Errorf("operator %q conflicts with an existing slug", operator.Slug)
				} else if !errors.Is(err, gorm.ErrRecordNotFound) {
					return err
				}
				report.OperatorsCreated++
				if !options.DryRun {
					if err := tx.Create(&models.Tenant{ID: operator.ID, Name: operator.Name, Slug: operator.Slug}).Error; err != nil {
						return fmt.Errorf("create operator %q: %w", operator.ID, err)
					}
				}
			case err != nil:
				return fmt.Errorf("inspect operator %q: %w", operator.ID, err)
			default:
				if current.Name != operator.Name || current.Slug != operator.Slug {
					return fmt.Errorf("operator %q conflicts with existing identity", operator.ID)
				}
				report.OperatorsExisting++
			}
		}

		for _, user := range snapshot.Users {
			address := user.Username + "@" + domain
			var current models.User
			err := tx.Unscoped().Where("id = ?", user.ID).First(&current).Error
			switch {
			case errors.Is(err, gorm.ErrRecordNotFound):
				var same models.User
				if err := tx.Unscoped().Where("tenant_id = ? AND lower(email) = ?", user.OperatorID, address).First(&same).Error; err == nil {
					return fmt.Errorf("user %q conflicts with existing username", user.Username)
				} else if !errors.Is(err, gorm.ErrRecordNotFound) {
					return err
				}
				report.UsersCreated++
				if !options.DryRun {
					passwordChangeRequired := true
					newUser := models.User{ID: user.ID, Email: address, TenantID: user.OperatorID, Role: normalizeRole(user.Role), ContactName: strings.TrimSpace(user.ContactName), Phone: strings.TrimSpace(user.Phone), Address: strings.TrimSpace(user.Address), PasswordChangeRequired: passwordChangeRequired}
					if err := tx.Create(&newUser).Error; err != nil {
						return fmt.Errorf("create user %q: %w", user.ID, err)
					}
				}
			case err != nil:
				return fmt.Errorf("inspect user %q: %w", user.ID, err)
			default:
				if current.TenantID != user.OperatorID || current.Email != address {
					return fmt.Errorf("user %q conflicts with existing identity", user.ID)
				}
				report.UsersExisting++
			}
		}

		report.LocationsMapped = len(snapshot.Locations)
		for _, device := range snapshot.Devices {
			var current models.Station
			err := tx.Unscoped().Where("id = ?", device.ID).First(&current).Error
			status := strings.TrimSpace(device.Status)
			if status == "" {
				status = "active"
			}
			switch {
			case errors.Is(err, gorm.ErrRecordNotFound):
				var same models.Station
				if err := tx.Unscoped().Where("serial = ?", device.Serial).First(&same).Error; err == nil {
					return fmt.Errorf("device serial %q conflicts with existing device", device.Serial)
				} else if !errors.Is(err, gorm.ErrRecordNotFound) {
					return err
				}
				report.StationsCreated++
				if !options.DryRun {
					station := models.Station{ID: device.ID, TenantID: device.OperatorID, Name: device.Name, Serial: device.Serial, Type: device.Model, Location: device.LocationID, Status: status}
					if err := tx.Create(&station).Error; err != nil {
						return fmt.Errorf("create device %q: %w", device.ID, err)
					}
				}
			case err != nil:
				return fmt.Errorf("inspect device %q: %w", device.ID, err)
			default:
				if current.TenantID != device.OperatorID || current.Serial != device.Serial || current.Location != device.LocationID {
					return fmt.Errorf("device %q conflicts with existing identity", device.ID)
				}
				report.StationsExisting++
			}
		}
		return nil
	}
	if options.DryRun {
		return report, apply(db.Session(&gorm.Session{SkipDefaultTransaction: true}))
	}
	return report, db.Transaction(apply)
}

func normalizeRole(role string) string {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "admin", "owner", "manager":
		return "admin"
	case "viewer", "user", "operations", "finance", "clerk", "refund_approver":
		return "user"
	default:
		return ""
	}
}

func normalizeDomain(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	value = strings.TrimPrefix(strings.TrimPrefix(value, "https://"), "http://")
	return strings.Trim(strings.TrimSuffix(value, "/"), ".")
}
