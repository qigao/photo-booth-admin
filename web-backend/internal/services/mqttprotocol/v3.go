package mqttprotocol

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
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

func validIdentity(s string) bool { return strings.TrimSpace(s) != "" && len(s) <= MaxIdentityBytes }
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
	} else if !validIdentity(e.Name) {
		return errors.New("v3 name required")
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
		if e.Error == nil || !validIdentity(e.Error.Code) || strings.TrimSpace(e.Error.Message) == "" {
			return errors.New("failed result requires error")
		}
	} else if e.Error != nil {
		return errors.New("unexpected error")
	}
	return nil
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
		case "app.start", "app.stop", "app.restart", "app.status", "print.submit", "pricing.update", "photo_templates.delete", "screensaver.list", "screensaver.delete", "background.list", "background.delete":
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
		data["status"] = "succeeded"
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
