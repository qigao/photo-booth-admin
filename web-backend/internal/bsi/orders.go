package bsi

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/models"
	"gorm.io/gorm"
)

const (
	version         = "1.0"
	revision        = "1.0.0"
	serviceID       = "photo-booth-admin"
	modelID         = "orders.daily"
	queryID         = "orders.daily.query"
	maxPayloadBytes = 4096
	maxPageSize     = 31
	maxRange        = 31 * 24 * time.Hour
	queryTimeout    = 3 * time.Second
	cursorLifetime  = 5 * time.Minute
)

const timestampFormat = "2006-01-02T15:04:05.000Z"

var scopeID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,79}$`)
var requestID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}$`)
var tokenFormat = regexp.MustCompile(`^[A-Za-z0-9_-]{43,128}$`)

type Config struct {
	TenantID    string
	GroupID     string
	Token       string
	EventSource string
	EventToken  string
}

func LoadConfig(getenv func(string) string) (Config, error) {
	config := Config{TenantID: getenv("BSI_TENANT_ID"), GroupID: getenv("BSI_GROUP_ID"), Token: getenv("BSI_QUERY_TOKEN"), EventSource: getenv("BSI_EVENT_SOURCE"), EventToken: getenv("BSI_EVENT_TOKEN")}
	if config == (Config{}) {
		return config, nil
	}
	if !scopeID.MatchString(config.TenantID) || !scopeID.MatchString(config.GroupID) || !tokenFormat.MatchString(config.Token) {
		return Config{}, errors.New("BSI requires BSI_TENANT_ID, BSI_GROUP_ID and a 43–128 character base64url BSI_QUERY_TOKEN")
	}
	if !validEventConfig(config) {
		return Config{}, errors.New("BSI event reception requires BSI_EVENT_SOURCE=service:<provider-id> and a distinct 43–128 character base64url BSI_EVENT_TOKEN")
	}
	return config, nil
}

func validEventConfig(config Config) bool {
	if config.EventSource == "" && config.EventToken == "" {
		return true
	}
	id, ok := strings.CutPrefix(config.EventSource, "service:")
	return ok && scopeID.MatchString(id) && tokenFormat.MatchString(config.EventToken) && config.EventToken != config.Token
}

type service struct {
	db                 *gorm.DB
	tenantID           string
	groupID            string
	tokenHash          [sha256.Size]byte
	eventSource        string
	eventTokenHash     [sha256.Size]byte
	descriptorRevision string
	daySQL             string
	pending            chan struct{}
}

// Mount intercepts the BSI routes before the legacy versioned API alias.
func Mount(config Config, db *gorm.DB, next http.Handler) (http.Handler, error) {
	if config == (Config{}) {
		return next, nil
	}
	if db == nil || !scopeID.MatchString(config.TenantID) || !scopeID.MatchString(config.GroupID) || !tokenFormat.MatchString(config.Token) ||
		!validEventConfig(config) {
		return nil, errors.New("invalid BSI mount configuration")
	}
	s := &service{db: db, tenantID: config.TenantID, groupID: config.GroupID,
		eventSource: config.EventSource, eventTokenHash: sha256.Sum256([]byte(config.EventToken)), descriptorRevision: revision,
		tokenHash: sha256.Sum256([]byte(config.Token)), pending: make(chan struct{}, 4)}
	if s.eventSource != "" {
		s.descriptorRevision = eventRevision
	}
	switch db.Dialector.Name() {
	case "postgres":
		s.daySQL = "to_char(created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD')"
	case "sqlite":
		s.daySQL = "strftime('%Y-%m-%d', created_at)"
	default:
		return nil, errors.New("BSI order analytics requires PostgreSQL or SQLite")
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			if len(r.Header.Values("BSI-Version")) != 0 {
				s.serve(w, r)
				return
			}
		case "/api/v1/service/descriptor", "/api/v1/query":
			s.serve(w, r)
			return
		case "/api/v1/events":
			if s.eventSource != "" {
				s.serve(w, r)
				return
			}
		}
		next.ServeHTTP(w, r)
	}), nil
}

type field struct {
	Name   string `json:"name"`
	Type   string `json:"type"`
	Format string `json:"format,omitempty"`
	Unit   string `json:"unit,omitempty"`
}

var columns = []field{{Name: "groupId", Type: "string"}, {Name: "day", Type: "string", Format: "date"},
	{Name: "orderCount", Type: "string", Format: "int64", Unit: "orders"}}

func (s *service) descriptor() any {
	date := map[string]string{"type": "string", "format": "date-time"}
	params := map[string]any{
		"type": "object", "additionalProperties": false, "required": []string{"groupIds", "start", "end"},
		"properties": map[string]any{"groupIds": map[string]any{"type": "array", "items": map[string]string{"type": "string"}},
			"start": date, "end": date},
	}
	capabilities := []string{"query"}
	if s.eventSource != "" {
		capabilities = append(capabilities, "eventReceive")
	}
	body := map[string]any{
		"bsiVersion": version, "serviceId": serviceID, "revision": s.descriptorRevision, "name": "Photo Booth 经营后台",
		"capabilities": capabilities, "limits": map[string]int{"maxPageSize": maxPageSize, "maxPayloadBytes": maxPayloadBytes},
		"models":  []any{map[string]any{"id": modelID, "revision": revision, "fields": columns}},
		"queries": []any{map[string]any{"id": queryID, "model": modelID, "modelRevision": revision, "parametersSchema": params}},
	}
	if s.eventSource != "" {
		body["events"] = eventDescriptors()
	}
	return body
}

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func fail(w http.ResponseWriter, status int, code string) {
	reply(w, status, map[string]string{"code": code})
}

type auditResponse struct {
	http.ResponseWriter
	status int
}

func (w *auditResponse) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *auditResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (s *service) serve(w http.ResponseWriter, r *http.Request) {
	if len(r.Header.Values("Authorization")) != 1 || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
		fail(w, http.StatusUnauthorized, "UNAUTHENTICATED")
		return
	}
	key := sha256.Sum256([]byte(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")))
	expected := s.tokenHash
	if r.URL.Path == "/api/v1/events" {
		expected = s.eventTokenHash
	}
	if subtle.ConstantTimeCompare(key[:], expected[:]) != 1 {
		fail(w, http.StatusUnauthorized, "UNAUTHENTICATED")
		return
	}
	id := r.Header.Get("X-Request-ID")
	if len(r.Header.Values("X-Request-ID")) != 1 || !requestID.MatchString(id) {
		fail(w, http.StatusBadRequest, "INVALID_REQUEST_ID")
		return
	}
	w.Header().Set("X-Request-ID", id)
	observed := &auditResponse{ResponseWriter: w}
	w = observed
	started := time.Now()
	defer func() {
		log.Printf("BSI service=%s tenant=%s group=%s rev=%s request_id=%s method=%s path=%s status=%d duration_ms=%d",
			serviceID, s.tenantID, s.groupID, s.descriptorRevision, id, r.Method, r.URL.Path, observed.status, time.Since(started).Milliseconds())
	}()
	if len(r.Header.Values("BSI-Version")) != 1 || r.Header.Get("BSI-Version") != version {
		fail(w, http.StatusBadRequest, "UNSUPPORTED_VERSION")
		return
	}
	method := http.MethodGet
	if r.URL.Path == "/api/v1/query" || r.URL.Path == "/api/v1/events" {
		method = http.MethodPost
	}
	if r.Method != method {
		w.Header().Set("Allow", method)
		fail(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED")
		return
	}
	if r.URL.RawQuery != "" {
		fail(w, http.StatusBadRequest, "INVALID_PARAMETERS")
		return
	}
	if r.URL.Path == "/api/v1/service/descriptor" {
		reply(w, http.StatusOK, s.descriptor())
		return
	}
	select {
	case s.pending <- struct{}{}:
		defer func() { <-s.pending }()
	default:
		w.Header().Set("Retry-After", "1")
		fail(w, http.StatusTooManyRequests, "RATE_LIMITED")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), queryTimeout)
	defer cancel()
	if r.URL.Path == "/health" {
		var count int64
		err := s.db.WithContext(ctx).Model(&models.Tenant{}).Where("id = ?", s.tenantID).Count(&count).Error
		if err != nil || count != 1 {
			reply(w, http.StatusServiceUnavailable, map[string]string{"status": "not_ready"})
			return
		}
		reply(w, http.StatusOK, map[string]string{"status": "ready"})
		return
	}
	if len(r.Header.Values("BSI-Revision")) != 1 || r.Header.Get("BSI-Revision") != s.descriptorRevision {
		fail(w, http.StatusPreconditionFailed, "REVISION_MISMATCH")
		return
	}
	deadline, _ := ctx.Deadline()
	connection := http.NewResponseController(w)
	if err := connection.SetReadDeadline(deadline); err == nil {
		defer connection.SetReadDeadline(time.Time{})
	} else if !errors.Is(err, http.ErrNotSupported) {
		fail(w, http.StatusServiceUnavailable, "UNAVAILABLE")
		return
	}
	if r.URL.Path == "/api/v1/events" {
		s.receive(ctx, w, r)
		return
	}
	s.query(ctx, w, r)
}

type query struct {
	ID     string `json:"queryId"`
	Params struct {
		Groups []string `json:"groupIds"`
		Start  string   `json:"start"`
		End    string   `json:"end"`
	} `json:"parameters"`
	Page struct {
		Limit  int    `json:"limit"`
		Cursor string `json:"cursor"`
	} `json:"page"`
}

type queryCursor struct {
	Query [sha256.Size]byte
	AsOf  time.Time
	Day   string
}

func (s *service) encodeCursor(cursor queryCursor) string {
	data, _ := json.Marshal(cursor)
	mac := hmac.New(sha256.New, s.tokenHash[:])
	mac.Write(data)
	return base64.RawURLEncoding.EncodeToString(append(data, mac.Sum(nil)...))
}

func (s *service) decodeCursor(encoded string, signature [sha256.Size]byte, now time.Time) (queryCursor, bool) {
	var cursor queryCursor
	data, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil || len(data) <= sha256.Size {
		return cursor, false
	}
	payload, sum := data[:len(data)-sha256.Size], data[len(data)-sha256.Size:]
	mac := hmac.New(sha256.New, s.tokenHash[:])
	mac.Write(payload)
	if !hmac.Equal(mac.Sum(nil), sum) || json.Unmarshal(payload, &cursor) != nil {
		return cursor, false
	}
	return cursor, cursor.Query == signature && !cursor.AsOf.After(now) && now.Sub(cursor.AsOf) < cursorLifetime
}

func (s *service) query(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		fail(w, http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA_TYPE")
		return
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxPayloadBytes))
	dec.DisallowUnknownFields()
	var q query
	err = dec.Decode(&q)
	if err == nil {
		if trailing := dec.Decode(new(any)); trailing != io.EOF {
			err = errors.New("trailing JSON")
			var tooLarge *http.MaxBytesError
			if errors.As(trailing, &tooLarge) {
				err = trailing
			}
		}
	}
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			fail(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE")
		} else {
			fail(w, http.StatusBadRequest, "INVALID_PARAMETERS")
		}
		return
	}
	start, startError := time.Parse(time.RFC3339Nano, q.Params.Start)
	end, endError := time.Parse(time.RFC3339Nano, q.Params.End)
	if q.ID != queryID || len(q.Params.Groups) != 1 || q.Page.Limit < 1 || q.Page.Limit > maxPageSize ||
		startError != nil || endError != nil || !start.Before(end) || end.Sub(start) > maxRange {
		fail(w, http.StatusBadRequest, "INVALID_PARAMETERS")
		return
	}
	if q.Params.Groups[0] != s.groupID {
		fail(w, http.StatusForbidden, "FORBIDDEN")
		return
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	signature := sha256.Sum256([]byte(strings.Join([]string{s.tenantID, s.groupID, q.ID, q.Params.Start, q.Params.End, strconv.Itoa(q.Page.Limit)}, "|")))
	cursor := queryCursor{Query: signature, AsOf: now}
	if q.Page.Cursor != "" {
		var valid bool
		if cursor, valid = s.decodeCursor(q.Page.Cursor, signature, now); !valid {
			fail(w, http.StatusGone, "CURSOR_EXPIRED")
			return
		}
	}
	type dayRow struct {
		Day        string
		OrderCount int64
	}
	var counts []dayRow
	db := s.db.WithContext(ctx)
	dbQuery := db.Model(&models.PrintOrder{}).
		Select(s.daySQL+" AS day, COUNT(*) AS order_count").
		Where("tenant_id = ? AND created_at >= ? AND created_at < ? AND created_at <= ?",
			s.tenantID, start.UTC(), end.UTC(), cursor.AsOf).
		Where("EXISTS (?)", db.Model(&models.Tenant{}).Select("1").Where("id = ?", s.tenantID))
	switch db.Dialector.Name() {
	case "sqlite":
		// SQLite stores timestamps with offsets. Compare normalized numeric instants.
		dbQuery = db.Model(&models.PrintOrder{}).
			Select(s.daySQL+" AS day, COUNT(*) AS order_count").
			Where("tenant_id = ? AND julianday(created_at) >= julianday(?) AND julianday(created_at) < julianday(?) AND julianday(created_at) <= julianday(?)",
				s.tenantID, start.UTC().Format(time.RFC3339Nano), end.UTC().Format(time.RFC3339Nano), cursor.AsOf.Format(time.RFC3339Nano)).
			Where("EXISTS (?)", db.Model(&models.Tenant{}).Select("1").Where("id = ?", s.tenantID))
	}
	if cursor.Day != "" {
		dbQuery = dbQuery.Where(s.daySQL+" > ?", cursor.Day)
	}
	if err := dbQuery.Group(s.daySQL).Order("day ASC").Limit(q.Page.Limit + 1).Scan(&counts).Error; err != nil {
		fail(w, http.StatusServiceUnavailable, "UNAVAILABLE")
		return
	}
	var nextCursor *string
	if len(counts) > q.Page.Limit {
		counts = counts[:q.Page.Limit]
		cursor.Day = counts[len(counts)-1].Day
		next := s.encodeCursor(cursor)
		nextCursor = &next
	}
	rows := make([]map[string]string, 0, len(counts))
	for _, row := range counts {
		rows = append(rows, map[string]string{"groupId": s.groupID, "day": row.Day, "orderCount": strconv.FormatInt(row.OrderCount, 10)})
	}
	reply(w, http.StatusOK, map[string]any{
		"model": modelID, "modelRevision": revision, "columns": columns, "rows": rows,
		"page": map[string]any{"nextCursor": nextCursor}, "meta": map[string]any{
			"dataAsOf": cursor.AsOf.Format(timestampFormat), "partial": false, "groupOverlap": "none",
			"scope": map[string]any{"groupIds": q.Params.Groups, "tenantId": s.tenantID},
		},
	})
}
