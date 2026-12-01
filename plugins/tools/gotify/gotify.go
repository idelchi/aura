// Package gotify provides HTTP transport for sending Gotify push notifications.
package gotify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/hashicorp/go-retryablehttp"
)

// Send posts a notification to the Gotify REST API.
// The returned ID is the server's receipt, not a locally generated identifier.
func Send(ctx context.Context, baseURL, token string, level Level, title, message string) (int64, error) {
	client := newClient()
	defer client.HTTPClient.CloseIdleConnections()

	return send(ctx, client, baseURL, token, level, title, message)
}

func newClient() *retryablehttp.Client {
	client := retryablehttp.NewClient()
	client.Logger = nil
	client.HTTPClient.Timeout = 10 * time.Second
	client.RetryMax = 12
	client.RetryWaitMin = 2 * time.Second
	client.RetryWaitMax = 30 * time.Second
	client.ErrorHandler = retryablehttp.PassthroughErrorHandler
	return client
}

func send(ctx context.Context, client *retryablehttp.Client, baseURL, token string, level Level, title, message string) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()

	payload, err := json.Marshal(map[string]any{
		"title":    fmt.Sprintf("[%s]: %s", level, title),
		"message":  message,
		"priority": level.Priority(),
	})
	if err != nil {
		return 0, fmt.Errorf("marshaling payload: %w", err)
	}

	endpoint := strings.TrimRight(baseURL, "/") + "/message"

	req, err := retryablehttp.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return 0, fmt.Errorf("creating request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Gotify-Key", token)

	resp, err := client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("sending notification: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, fmt.Errorf("reading notification receipt: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("gotify returned %d: %s", resp.StatusCode, string(body))
	}

	var receipt struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(body, &receipt); err != nil {
		return 0, fmt.Errorf("decoding notification receipt: %w", err)
	}
	if receipt.ID <= 0 {
		return 0, fmt.Errorf("gotify response is missing a message ID")
	}

	return receipt.ID, nil
}
