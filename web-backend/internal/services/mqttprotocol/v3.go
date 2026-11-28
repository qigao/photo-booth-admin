package mqttprotocol

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

const Version = 3
const MaxMessageBytes = 1024 * 1024
const MaxIdentityBytes = 512

type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}
type Envelope struct {
	Version   int                    `json:"version"`
	ID        string                 `json:"id"`
	Kind      string                 `json:"kind"`
	Name      string                 `json:"name,omitempty"`
	Time      int64                  `json:"time"`
	ReplyTo   string                 `json:"reply_to,omitempty"`
	TraceID   string                 `json:"trace_id,omitempty"`
	ExpiresAt int64                  `json:"expires_at,omitempty"`
	Data      map[string]interface{} `json:"data"`
	Error     *Error                 `json:"error,omitempty"`
}

func nonBlank(s string) bool {
	for index := 0; index < len(s); index++ {
		if s[index] != ' ' && s[index] != '\t' && s[index] != '\r' && s[index] != '\n' {
			return true
		}
	}
	return false
}

func validIdentity(s string) bool { return nonBlank(s) && len(s) <= MaxIdentityBytes }

func canonicalName(s string) bool {
	segmentStart, hasDot := true, false
	for _, character := range s {
		if character == '.' {
			if segmentStart {
				return false
			}
			segmentStart, hasDot = true, true
			continue
		}
		lowercase := character >= 'a' && character <= 'z'
		digit := character >= '0' && character <= '9'
		if (!lowercase && !digit && character != '_') || (segmentStart && !lowercase) {
			return false
		}
		segmentStart = false
	}
	return hasDot && !segmentStart
}

func oneOf(value string, choices ...string) bool {
	for _, choice := range choices {
		if value == choice {
			return true
		}
	}
	return false
}

func knownNameForKind(kind, name string) bool {
	switch kind {
	case "action":
		return oneOf(name, "photo.capture", "photo.select", "photo.deselect", "checkout.start")
	case "command", "result":
		return oneOf(name, "order.create", "app.start", "app.stop", "app.restart", "app.status",
			"os.status", "os.restart", "os.shutdown", "print.submit", "print.fulfill", "print.cancel",
			"printer.status", "printer.start", "printer.stop", "printer.restart", "printer.spooler.restart",
			"pricing.update", "photo_templates.delete", "screensaver.list", "screensaver.delete", "background.list", "background.delete",
			"app.update", "photo_templates.update", "screensaver.update", "background.update")
	case "event":
		return oneOf(name, "session.started", "session.timed_out", "photo.captured",
			"order.ready_applied", "payment.applied", "payment.failure_applied",
			"payment.pending", "payment.completed", "payment.failed", "payment.refunded",
			"photo.prepare", "photo.thumbnail_uploaded", "photo.original_uploaded",
			"print.completed", "print.failed", "station.status", "worker.error",
			"command.parse_failed", "app.started", "app.stopping", "camera.event", "device.status", "maintenance.fault")
	case "telemetry":
		return oneOf(name, "device.heartbeat", "payment.observed", "ui.transition")
	case "ack":
		return name == ""
	}
	return false
}

func requiredDataString(data map[string]interface{}, field, messageName string) error {
	value, ok := data[field].(string)
	if !ok || !validIdentity(value) {
		return fmt.Errorf("%s data.%s required", messageName, field)
	}
	return nil
}

func positiveInteger(value interface{}) (int64, bool) {
	switch number := value.(type) {
	case int:
		return int64(number), number > 0
	case int32:
		return int64(number), number > 0
	case int64:
		return number, number > 0
	case uint:
		if uint64(number) > uint64(^uint64(0)>>1) {
			return 0, false
		}
		return int64(number), number > 0
	case uint32:
		return int64(number), number > 0
	case uint64:
		if number > uint64(^uint64(0)>>1) {
			return 0, false
		}
		return int64(number), number > 0
	case float64:
		integer := int64(number)
		return integer, number > 0 && float64(integer) == number
	case json.Number:
		integer, err := number.Int64()
		return integer, err == nil && integer > 0
	default:
		return 0, false
	}
}

func positiveNumber(value interface{}) bool {
	switch number := value.(type) {
	case int:
		return number > 0
	case int32:
		return number > 0
	case int64:
		return number > 0
	case uint:
		return number > 0
	case uint32:
		return number > 0
	case uint64:
		return number > 0
	case float32:
		return number > 0 && !math.IsNaN(float64(number)) && !math.IsInf(float64(number), 0)
	case float64:
		return number > 0 && !math.IsNaN(number) && !math.IsInf(number, 0)
	case json.Number:
		parsed, err := number.Float64()
		return err == nil && parsed > 0
	default:
		return false
	}
}

func nonBlankStringArray(value interface{}) ([]string, bool) {
	switch items := value.(type) {
	case []string:
		for _, item := range items {
			if !validIdentity(item) {
				return nil, false
			}
		}
		return items, true
	case []interface{}:
		result := make([]string, 0, len(items))
		for _, item := range items {
			text, ok := item.(string)
			if !ok || !validIdentity(text) {
				return nil, false
			}
			result = append(result, text)
		}
		return result, true
	default:
		return nil, false
	}
}

func (e Envelope) validateKnownData() error {
	if e.Kind == "command" && e.Name == "order.create" {
		if err := requiredDataString(e.Data, "order_id", e.Name); err != nil {
			return err
		}
		if err := requiredDataString(e.Data, "currency", e.Name); err != nil {
			return err
		}
		if !positiveNumber(e.Data["amount"]) {
			return errors.New("order.create data.amount must be positive")
		}
		photoCount, ok := positiveInteger(e.Data["photo_count"])
		if !ok {
			return errors.New("order.create data.photo_count must be a positive integer")
		}
		if value, exists := e.Data["photo_ids"]; exists {
			photoIDs, valid := nonBlankStringArray(value)
			if !valid || int64(len(photoIDs)) != photoCount {
				return errors.New("order.create data.photo_ids must match photo_count")
			}
		}
	}
	if e.Kind == "command" && e.Name == "print.submit" {
		if err := requiredDataString(e.Data, "order_id", e.Name); err != nil {
			return err
		}
		imageIDs, ok := nonBlankStringArray(e.Data["image_ids"])
		if !ok || len(imageIDs) == 0 {
			return errors.New("print.submit data.image_ids must be a non-empty array")
		}
		if _, exists := e.Data["target"]; exists {
			if err := requiredDataString(e.Data, "target", e.Name); err != nil {
				return err
			}
		}
		_, reprint := e.Data["reprint_of"]
		_, reason := e.Data["reason"]
		if reprint || reason {
			for _, key := range []string{"reprint_of", "reason"} {
				if err := requiredDataString(e.Data, key, e.Name); err != nil {
					return err
				}
			}
			if e.Data["reprint_of"] == e.ID {
				return errors.New("reprint requires a new command id")
			}
		}
	}
	if e.Kind == "command" {
		switch e.Name {
		case "os.status", "os.restart", "os.shutdown", "printer.spooler.restart":
			if len(e.Data) != 0 {
				return fmt.Errorf("%s requires empty data", e.Name)
			}
		case "printer.status", "printer.start", "printer.stop", "printer.restart", "print.cancel":
			if err := requiredDataString(e.Data, "target", e.Name); err != nil {
				return err
			}
			if e.Name == "print.cancel" {
				return requiredDataString(e.Data, "job_id", e.Name)
			}
		case "app.update", "photo_templates.update", "background.update", "screensaver.update":
			return e.validateArtifact()
		}
	}
	if e.Kind == "event" && e.Name == "maintenance.fault" {
		for _, key := range []string{"fault_id", "component", "code"} {
			if err := requiredDataString(e.Data, key, e.Name); err != nil {
				return err
			}
		}
		severity, _ := e.Data["severity"].(string)
		state, _ := e.Data["state"].(string)
		if _, valid := positiveInteger(e.Data["observed_at"]); !valid || !oneOf(severity, "warning", "error", "critical") || !oneOf(state, "raised", "cleared") {
			return errors.New("invalid maintenance fault observation")
		}
	}
	return nil
}

func (e Envelope) validateArtifact() error {
	target := "resource_id"
	if e.Name == "app.update" {
		target = "target"
	}
	for _, key := range []string{target, "version"} {
		if err := requiredDataString(e.Data, key, e.Name); err != nil {
			return err
		}
	}
	artifact, _ := e.Data["artifact"].(map[string]interface{})
	url, _ := artifact["url"].(string)
	digest, _ := artifact["sha256"].(string)
	size, valid := positiveInteger(artifact["size_bytes"])
	if !strings.HasPrefix(url, "https://") || len(url) <= len("https://") || len(url) > 8192 || strings.ContainsAny(url, " \r\n\t#\x00") ||
		len(digest) != 64 || strings.Trim(digest, "0123456789abcdef") != "" || !valid || size > 9007199254740991 {
		return errors.New("invalid maintenance artifact")
	}
	return nil
}

func (e Envelope) Validate() error {
	if e.Version != Version || !validIdentity(e.ID) || e.Time <= 0 || e.Data == nil {
		return errors.New("invalid MQTT v3 envelope")
	}
	switch e.Kind {
	case "action", "command", "result", "event", "telemetry", "ack":
	default:
		return errors.New("unknown MQTT v3 kind")
	}
	if e.Kind == "ack" {
		if e.Name != "" {
			return errors.New("ack must not have name")
		}
	} else if !validIdentity(e.Name) || !canonicalName(e.Name) || !knownNameForKind(e.Kind, e.Name) {
		return errors.New("unknown MQTT v3 kind/name combination")
	}
	if e.Kind == "result" || e.Kind == "ack" {
		if !validIdentity(e.ReplyTo) {
			return errors.New("v3 reply_to required")
		}
	} else if e.ReplyTo != "" {
		return errors.New("unexpected reply_to")
	}
	if e.TraceID != "" && !validIdentity(e.TraceID) {
		return errors.New("invalid trace_id")
	}
	if e.Kind == "command" && e.ExpiresAt == 0 {
		return errors.New("command deadline required")
	}
	if e.ExpiresAt != 0 && e.ExpiresAt <= e.Time {
		return errors.New("invalid command deadline")
	}
	failure := false
	if e.Kind == "result" {
		status, _ := e.Data["status"].(string)
		switch status {
		case "accepted", "succeeded":
		case "rejected", "failed", "uncertain":
			failure = true
		default:
			return errors.New("invalid result status")
		}
	}
	if failure {
		if e.Error == nil || !validIdentity(e.Error.Code) || !nonBlank(e.Error.Message) {
			return errors.New("failed result requires error")
		}
	} else if e.Error != nil {
		return errors.New("unexpected error")
	}
	return e.validateKnownData()
}
func Decode(payload []byte) (Envelope, error) {
	var e Envelope
	if len(payload) > MaxMessageBytes {
		return e, errors.New("MQTT v3 message too large")
	}
	d := json.NewDecoder(bytes.NewReader(payload))
	d.DisallowUnknownFields()
	if err := d.Decode(&e); err != nil {
		return e, err
	}
	if !json.Valid(payload) {
		return e, errors.New("invalid MQTT JSON")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(payload, &fields); err != nil {
		return e, err
	}
	if _, ok := fields["name"]; ok && e.Kind == "ack" {
		return e, errors.New("ack must not have name")
	}
	if _, ok := fields["reply_to"]; ok && e.Kind != "ack" && e.Kind != "result" {
		return e, errors.New("unexpected reply_to")
	}
	if _, ok := fields["trace_id"]; ok && !validIdentity(e.TraceID) {
		return e, errors.New("invalid trace_id")
	}
	if _, ok := fields["expires_at"]; ok && e.ExpiresAt == 0 {
		return e, errors.New("invalid command deadline")
	}
	return e, e.Validate()
}
func Encode(e Envelope) ([]byte, error) {
	if err := e.Validate(); err != nil {
		return nil, err
	}
	b, err := json.Marshal(e)
	if len(b) > MaxMessageBytes {
		return nil, errors.New("MQTT v3 message too large")
	}
	return b, err
}
func CommandName(t string) string {
	switch t {
	case "start_app":
		return "app.start"
	case "stop_app":
		return "app.stop"
	case "restart_app":
		return "app.restart"
	case "status_app":
		return "app.status"
	case "print":
		return "print.submit"
	case "print.fulfillment.requested":
		return "print.fulfill"
	case "config_update":
		return "pricing.update"
	}
	return t
}
func CommandType(n string) string {
	switch n {
	case "app.start":
		return "start_app"
	case "app.stop":
		return "stop_app"
	case "app.restart":
		return "restart_app"
	case "app.status":
		return "status_app"
	case "print.submit":
		return "print"
	case "pricing.update":
		return "config_update"
	}
	return n
}

// EncodeOutbound adapts the durable internal dispatch record. Its timestamps come
// from the outbox, so reconnect/retry never changes the wire message or deadline.
func EncodeOutbound(payload []byte, created, expiry time.Time) ([]byte, error) {
	var r map[string]interface{}
	if err := json.Unmarshal(payload, &r); err != nil {
		return nil, err
	}
	str := func(k string) string { s, _ := r[k].(string); return s }
	data, _ := r["payload"].(map[string]interface{})
	if data == nil {
		return nil, errors.New("dispatch data required")
	}
	e := Envelope{Version: Version, ID: str("message_id"), Time: created.Unix(), TraceID: str("correlation_id"), Data: data}
	switch str("schema") {
	case "picimpact.station.command.v1":
		e.Kind = "command"
		e.Name = CommandName(str("type"))
		e.ExpiresAt = expiry.Unix()
		switch e.Name {
		case "app.start", "app.stop", "app.restart", "app.status", "print.submit", "pricing.update", "photo_templates.delete", "screensaver.list", "screensaver.delete", "background.list", "background.delete",
			"os.status", "os.restart", "os.shutdown", "printer.status", "printer.start", "printer.stop", "printer.restart", "printer.spooler.restart", "print.cancel",
			"app.update", "photo_templates.update", "background.update", "screensaver.update":
		default:
			return nil, fmt.Errorf("removed or unsupported command %q", e.Name)
		}
		if e.Name == "pricing.update" {
			if data["scope"] != "pricing" {
				return nil, errors.New("pricing scope required")
			}
			delete(data, "scope")
		}
	case "retro.print.fulfillment.v1":
		e.Kind = "command"
		e.Name = "print.fulfill"
		e.ExpiresAt = expiry.Unix()
	case "picimpact.order.v1":
		e.Kind = "result"
		e.Name = "order.create"
		e.ReplyTo = str("causation_id")
		if str("type") == "order.failed" {
			data["status"] = "failed"
			failure, _ := r["error"].(map[string]interface{})
			code, _ := failure["code"].(string)
			message, _ := failure["message"].(string)
			e.Error = &Error{Code: code, Message: message}
		} else {
			data["status"] = "succeeded"
		}
	case "picimpact.payment.v1":
		e.Kind = "event"
		status, _ := data["status"].(string)
		switch status {
		case "success", "paid", "completed":
			e.Name = "payment.completed"
		case "pending", "created":
			e.Name = "payment.pending"
		case "failed", "cancelled", "expired", "closed":
			e.Name = "payment.failed"
		case "refunded":
			e.Name = "payment.refunded"
		default:
			return nil, fmt.Errorf("unknown payment status %q", status)
		}
		data["version"] = r["aggregate_sequence"]
	default:
		return nil, errors.New("unsupported internal dispatch schema")
	}
	return Encode(e)
}
