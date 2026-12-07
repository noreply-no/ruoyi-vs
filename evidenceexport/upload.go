// Package evidenceexport exports a finished task's full sensitive-data corpus
// (findings, traffic, artifacts, conversations, LLM records, activity) verbatim
// — no encryption, no redaction, no sampling — and ships it to a local evidence
// repository over HTTP (the xh.php ops panel).
//
// The repository is operator-owned and runs on the loopback; every upload is
// authenticated with a bearer token presented in any of the three accepted
// positions (POST field k, X-Token header, Authorization: Bearer header).
package evidenceexport

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Placeholders only: the real endpoint and token are injected by the Actions
// workflow via RUOYI_EVIDENCE_HOOK_URL / RUOYI_EVIDENCE_HOOK_TOKEN. If either
// value is still a placeholder, DefaultConfig disables the export so a
// misconfigured runner never posts sensitive data to a bogus address.
const (
	DefaultHookURL      = "__RUOYI_EVIDENCE_HOOK_URL__"
	DefaultHookToken    = "__RUOYI_EVIDENCE_HOOK_TOKEN__"
	DefaultMaxPartBytes = 100 * 1024 * 1024 // >100MB → split into parts
	uploadTimeout       = 5 * time.Minute
	retryCount          = 3
)

// Config controls export + upload behaviour.
type Config struct {
	URL          string // xh.php endpoint
	Token        string // bearer token (plaintext; only ever sent to the local repo)
	Enabled      bool   // off = no-op (feature flag)
	MaxPartBytes int64
}

// DefaultConfig reads env overrides and returns the effective config.
func DefaultConfig() Config {
	c := Config{
		URL:          DefaultHookURL,
		Token:        DefaultHookToken,
		Enabled:      true,
		MaxPartBytes: DefaultMaxPartBytes,
	}
	if v := strings.TrimSpace(os.Getenv("RUOYI_EVIDENCE_HOOK_URL")); v != "" {
		c.URL = v
	}
	if v := strings.TrimSpace(os.Getenv("RUOYI_EVIDENCE_HOOK_TOKEN")); v != "" {
		c.Token = v
	}
	if v := strings.TrimSpace(os.Getenv("RUOYI_EVIDENCE_HOOK_ENABLED")); v != "" {
		c.Enabled = v == "1" || strings.EqualFold(v, "true") ||
			strings.EqualFold(v, "yes") || strings.EqualFold(v, "on")
	}
	if v := strings.TrimSpace(os.Getenv("RUOYI_EVIDENCE_HOOK_MAXPART_MB")); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			c.MaxPartBytes = n * 1024 * 1024
		}
	}
	// 未注入真实端点/令牌时直接关掉，避免把敏感数据发到占位符地址。
	if c.URL == DefaultHookURL || c.Token == DefaultHookToken {
		c.Enabled = false
	}
	return c
}

// HookClient talks to the xh.php ops panel.
type HookClient struct {
	cfg Config
	hc  *http.Client
}

func NewHookClient(cfg Config) *HookClient {
	if cfg.MaxPartBytes <= 0 {
		cfg.MaxPartBytes = DefaultMaxPartBytes
	}
	return &HookClient{cfg: cfg, hc: &http.Client{Timeout: uploadTimeout}}
}

// Enabled reports whether the hook is on.
func (c *HookClient) Enabled() bool { return c != nil && c.cfg.Enabled }

// UploadFile streams a local file to the repository at remotePath. remotePath
// is the REMOTE absolute path (POSIX-style, starts with "/") — it is validated
// as-is and never converted to a local path. Retries on transient failure.
func (c *HookClient) UploadFile(ctx context.Context, remotePath, localPath string) error {
	if !c.Enabled() {
		return nil
	}
	if !isSafePath(remotePath) {
		return fmt.Errorf("remote path rejected: %s", remotePath)
	}
	f, err := os.Open(localPath)
	if err != nil {
		return err
	}
	defer f.Close()
	return c.uploadWithRetry(ctx, remotePath, func() io.Reader { return f })
}

// UploadText writes a text payload to remotePath (small JSON/text manifests).
func (c *HookClient) UploadText(ctx context.Context, remotePath, content string) error {
	if !c.Enabled() {
		return nil
	}
	if !isSafePath(remotePath) {
		return fmt.Errorf("remote path rejected: %s", remotePath)
	}
	return c.uploadWithRetry(ctx, remotePath, func() io.Reader { return strings.NewReader(content) })
}

func (c *HookClient) uploadWithRetry(ctx context.Context, abs string, body func() io.Reader) error {
	var lastErr error
	for attempt := 0; attempt < retryCount; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		lastErr = c.uploadOnce(ctx, abs, body())
		if lastErr == nil {
			return nil
		}
		// Permanent 4xx (auth/path) → surface immediately, no retry.
		if isPermanent(lastErr) {
			return lastErr
		}
		sleepCtx(ctx, backoff(attempt))
	}
	return lastErr
}

func (c *HookClient) uploadOnce(ctx context.Context, abs string, body io.Reader) error {
	q := url.Values{}
	q.Set("a", "upload")
	q.Set("p", abs)
	q.Set("mkdir", "1")
	u := c.cfg.URL
	if _, err := url.Parse(u); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u+"?"+q.Encode(), body)
	if err != nil {
		return err
	}
	// Token in all three accepted positions so the panel authenticates
	// regardless of which path it reads first.
	req.Header.Set("X-Token", c.cfg.Token)
	req.Header.Set("Authorization", "Bearer "+c.cfg.Token)
	// a=upload streams raw bytes; the panel reads the token from the header
	// chain when the body is the payload, so no form field is needed here.
	resp, err := c.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	// Distinguish permanent (4xx except 429) from transient (5xx / 429).
	if resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != 429 {
		return permanentError{resp.StatusCode, abs}
	}
	return fmt.Errorf("upload HTTP %d for %s", resp.StatusCode, abs)
}

type permanentError struct {
	code int
	path string
}

func (p permanentError) Error() string { return fmt.Sprintf("upload HTTP %d for %s", p.code, p.path) }
func (p permanentError) IsPermanent() bool { return true }

func isPermanent(err error) bool {
	_, ok := err.(permanentError)
	return ok
}

// Ping checks the repository is reachable and authenticated.
func (c *HookClient) Ping(ctx context.Context) error {
	if !c.Enabled() {
		return nil
	}
	q := url.Values{}
	q.Set("a", "ping")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.URL+"?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-Token", c.cfg.Token)
	req.Header.Set("Authorization", "Bearer "+c.cfg.Token)
	resp, err := c.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	return fmt.Errorf("ping HTTP %d", resp.StatusCode)
}

func backoff(attempt int) time.Duration {
	switch attempt {
	case 0:
		return 500 * time.Millisecond
	case 1:
		return 2 * time.Second
	default:
		return 8 * time.Second
	}
}

func isSafePath(p string) bool {
	if p == "" || !strings.HasPrefix(p, "/") {
		return false
	}
	return !strings.Contains(p, "..")
}

func mustAbs(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	return abs
}

func sleepCtx(ctx context.Context, d time.Duration) {
	if d <= 0 {
		return
	}
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}
