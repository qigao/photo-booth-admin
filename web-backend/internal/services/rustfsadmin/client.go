// Package rustfsadmin adapts the native RustFS IAM REST API. MQTT owns device credentials.
package rustfsadmin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
)

const defaultTimeout = 10 * time.Second
const adminPrefix = "/rustfs/admin/v3/"

var safeIdentifier = regexp.MustCompile(`^[a-zA-Z0-9_.:@~-]+$`)

type Config struct {
	Endpoint, Region, AccessKey, SecretKey string
	Timeout                                time.Duration
}
type Client struct {
	config Config
	http   *http.Client
}

type managementResponseError struct {
	operation string
	status    int
}

func (err managementResponseError) Error() string {
	return fmt.Sprintf("RustFS %s: HTTP %d", err.operation, err.status)
}

func (err managementResponseError) HTTPStatusCode() int { return err.status }

// FromEnv returns nil only when synchronization is explicitly unconfigured.
// Enabling synchronization requires a separate privileged backend credential.
func FromEnv(region string) (*Client, error) {
	raw := strings.TrimSpace(os.Getenv("RUSTFS_ADMIN_SYNC_ENABLED"))
	if raw == "" || raw == "false" {
		return nil, nil
	}
	enabled, err := strconv.ParseBool(raw)
	if err != nil || !enabled {
		return nil, errors.New("invalid RUSTFS_ADMIN_SYNC_ENABLED")
	}
	timeout := defaultTimeout
	if raw = os.Getenv("RUSTFS_ADMIN_TIMEOUT"); raw != "" {
		timeout, err = time.ParseDuration(raw)
		if err != nil || timeout <= 0 {
			return nil, errors.New("invalid RUSTFS_ADMIN_TIMEOUT")
		}
	}
	return New(Config{Endpoint: os.Getenv("RUSTFS_ADMIN_ENDPOINT"), Region: region,
		AccessKey: os.Getenv("RUSTFS_ADMIN_ACCESS_KEY"), SecretKey: os.Getenv("RUSTFS_ADMIN_SECRET_KEY"), Timeout: timeout})
}

func New(config Config) (*Client, error) {
	u, err := url.Parse(config.Endpoint)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, errors.New("RustFS admin endpoint must be an HTTP(S) origin")
	}
	if strings.TrimSpace(config.Region) == "" || config.AccessKey == "" || config.SecretKey == "" {
		return nil, errors.New("RustFS admin region and credentials are required")
	}
	if config.Timeout <= 0 {
		return nil, errors.New("RustFS admin timeout must be positive")
	}
	config.Endpoint = strings.TrimRight(config.Endpoint, "/")
	return &Client{config: config, http: &http.Client{Timeout: config.Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

// Check reads server information using the management account.
func (c *Client) Check(ctx context.Context) error {
	return c.call(ctx, http.MethodGet, "info", nil, nil)
}

func (c *Client) call(ctx context.Context, method, operation string, query url.Values, body any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("RustFS %s: encode request", operation)
	}
	endpoint := c.config.Endpoint + adminPrefix + operation
	if len(query) != 0 {
		endpoint += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("RustFS %s: create request", operation)
	}
	req.Header.Set("Content-Type", "application/json")
	hash := sha256.Sum256(data)
	digest := hex.EncodeToString(hash[:])
	req.Header.Set("X-Amz-Content-Sha256", digest)
	err = v4.NewSigner().SignHTTP(ctx, aws.Credentials{AccessKeyID: c.config.AccessKey, SecretAccessKey: c.config.SecretKey}, req, digest, "s3", c.config.Region, time.Now())
	if err != nil {
		return fmt.Errorf("RustFS %s: sign request", operation)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("RustFS %s: request failed", operation)
	}
	defer res.Body.Close()
	// Server bodies may echo credential material; never return or log them.
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
	if res.StatusCode < http.StatusOK || res.StatusCode >= http.StatusMultipleChoices {
		return managementResponseError{operation: operation, status: res.StatusCode}
	}
	return nil
}

// Sync grants only writes under the credential owner's client-ID prefix in order buckets.
// Each step is replaceable; a failed operation can be retried with the same credential.
// Other reads (including customer images) must pass through backend authorization.
func (c *Client) Sync(ctx context.Context, username, token, clientID string, enabled bool) error {
	if !safeIdentifier.MatchString(username) || !safeIdentifier.MatchString(clientID) || token == "" || username == c.config.AccessKey {
		return errors.New("RustFS sync requires a valid non-admin identity, token and client ID")
	}
	status := "disabled"
	if enabled {
		status = "enabled"
	}
	policyName := "photo-upload-" + clientID
	policy := map[string]any{"Version": "2012-10-17", "Statement": []any{map[string]any{
		"Effect": "Allow", "Action": []string{"s3:PutObject"},
		"Resource": []string{"arn:aws:s3:::ord-*/" + clientID + "/*"},
	}}}
	if err := c.call(ctx, http.MethodPut, "add-canned-policy", url.Values{"name": {policyName}}, policy); err != nil {
		return err
	}
	if err := c.call(ctx, http.MethodPut, "add-user", url.Values{"accessKey": {username}}, map[string]string{
		"secretKey": token, "status": status,
	}); err != nil {
		return err
	}
	// This RustFS deployment does not bind a policy supplied to add-user.
	// Keep binding explicit so a successful sync also grants the intended scope.
	return c.call(ctx, http.MethodPut, "set-user-or-group-policy", url.Values{
		"isGroup": {"false"}, "policyName": {policyName}, "userOrGroup": {username},
	}, nil)
}

func (c *Client) Delete(ctx context.Context, username string) error {
	if !safeIdentifier.MatchString(username) || username == c.config.AccessKey {
		return errors.New("invalid RustFS identity to delete")
	}
	return c.call(ctx, http.MethodDelete, "remove-user", url.Values{"accessKey": {username}}, nil)
}
