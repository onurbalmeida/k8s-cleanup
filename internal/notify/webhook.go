// Package notify sends the summary of a run to a webhook.
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/onurbalmeida/k8s-cleanup/internal/report"
)

const timeout = 10 * time.Second

// Webhook describes where, how and when to notify. The URL is treated as a
// secret (Slack URLs embed a token) and never appears in returned errors.
type Webhook struct {
	URL    string
	Format string // json | slack
	On     string // always | changes | errors
}

// Validate checks the settings. An empty URL disables notifications.
func (w Webhook) Validate() error {
	switch w.Format {
	case "json", "slack":
	default:
		return fmt.Errorf("invalid webhook format %q (supported: json, slack)", w.Format)
	}
	switch w.On {
	case "always", "changes", "errors":
	default:
		return fmt.Errorf("invalid webhook trigger %q (supported: always, changes, errors)", w.On)
	}
	if w.URL == "" {
		return nil
	}
	u, err := url.Parse(w.URL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return errors.New("invalid webhook URL: an absolute http(s) URL is required")
	}
	return nil
}

// ShouldSend applies the trigger. "changes" also covers failed runs.
func (w Webhook) ShouldSend(s *report.Summary) bool {
	if w.URL == "" {
		return false
	}
	switch w.On {
	case "always":
		return true
	case "errors":
		return s.Failed()
	default:
		return s.Changed() || s.Failed()
	}
}

// Send posts the summary once, without retries or redirects.
func (w Webhook) Send(ctx context.Context, version string, s *report.Summary) error {
	var payload any
	if w.Format == "slack" {
		esc := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
		payload = map[string]string{"text": esc.Replace(s.Text())}
	} else {
		payload = struct {
			Version   string          `json:"version"`
			Timestamp time.Time       `json:"ts"`
			Summary   *report.Summary `json:"summary"`
		}{version, time.Now().UTC(), s}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.URL, bytes.NewReader(body))
	if err != nil {
		return errors.New("invalid webhook URL")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "k8s-cleanup/"+version)

	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err := client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // drop the wrapper: it prints the full URL
		}
		return fmt.Errorf("webhook request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("webhook returned status %d", resp.StatusCode)
	}
	return nil
}
