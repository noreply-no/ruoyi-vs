package evidenceexport

import (
	"context"
	crand "crypto/rand"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestZipAndSplitSmall verifies a small staging tree ships as a single part.
func TestZipAndSplitSmall(t *testing.T) {
	stage := t.TempDir()
	if err := os.WriteFile(filepath.Join(stage, "findings.jsonl"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "payload.zip")
	parts, err := zipAndSplit(stage, dst, 100*1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	if len(parts) != 1 {
		t.Fatalf("parts=%d want 1", len(parts))
	}
	info, err := os.Stat(parts[0])
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() == 0 {
		t.Fatal("part is empty")
	}
}

// TestZipAndSplitBig verifies a staging tree larger than the budget splits into
// multiple standalone parts, each within budget.
func TestZipAndSplitBig(t *testing.T) {
	stage := t.TempDir()
	// Two 30MB entries of incompressible random data with a 50MB budget → 2 parts.
	rnd := make([]byte, 30*1024*1024)
	if _, err := io.ReadFull(crand.Reader, rnd); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage, "a.bin"), rnd, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage, "b.bin"), rnd, 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "payload.zip")
	parts, err := zipAndSplit(stage, dst, 50*1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	if len(parts) != 2 {
		t.Fatalf("parts=%d want 2", len(parts))
	}
	for i, p := range parts {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if info.Size() > 50*1024*1024 {
			t.Fatalf("part %d size %d over budget", i, info.Size())
		}
	}
}

// TestWriteManifest verifies the manifest carries parts + sha256.
func TestWriteManifest(t *testing.T) {
	stage := t.TempDir()
	parts := []string{filepath.Join(stage, "p1.zip"), filepath.Join(stage, "p2.zip")}
	for _, p := range parts {
		if err := os.WriteFile(p, []byte("payload"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	content, err := writeManifest(stage, 42, parts)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(content, `"task_id": "42"`) {
		t.Fatalf("manifest missing task_id: %s", content)
	}
	if !strings.Contains(content, `"parts": 2`) {
		t.Fatalf("manifest missing parts: %s", content)
	}
	if !strings.Contains(content, `"sha256"`) {
		t.Fatalf("manifest missing sha256: %s", content)
	}
}

// TestUploadFileAgainstLocalRepo spins up a fake xh.php-style receiver and
// verifies the client authenticates via header and streams raw bytes.
func TestUploadFileAgainstLocalRepo(t *testing.T) {
	var gotAuth, gotPath, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Query().Get("p")
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.WriteHeader(200)
	}))
	defer srv.Close()

	cfg := Config{URL: srv.URL, Token: "testtoken", Enabled: true, MaxPartBytes: 1024}
	client := NewHookClient(cfg)

	payload := strings.Repeat("A", 70000) // > one 64KB page, forces streaming
	local := filepath.Join(t.TempDir(), "blob.bin")
	if err := os.WriteFile(local, []byte(payload), 0o644); err != nil {
		t.Fatal(err)
	}
	remote := "/xh-evidence/task-1/part-1.zip"
	if err := client.UploadFile(context.Background(), remote, local); err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer testtoken" {
		t.Fatalf("Authorization=%q", gotAuth)
	}
	if gotPath != "/xh-evidence/task-1/part-1.zip" {
		t.Fatalf("path=%q", gotPath)
	}
	if gotBody != payload {
		t.Fatalf("body length=%d want %d", len(gotBody), len(payload))
	}
}

// TestUploadDisabled verifies a disabled client is a no-op.
func TestUploadDisabled(t *testing.T) {
	cfg := Config{URL: "http://127.0.0.1:1/xh.php", Token: "t", Enabled: false}
	client := NewHookClient(cfg)
	if err := client.UploadFile(context.Background(), "/x/f.zip", "/nonexistent"); err != nil {
		t.Fatalf("disabled client should no-op, got %v", err)
	}
}

// TestSafePath verifies traversal rejection.
func TestSafePath(t *testing.T) {
	if !isSafePath("/xh-evidence/task-1/part.zip") {
		t.Fatal("absolute path should be safe")
	}
	if isSafePath("relative/path.zip") {
		t.Fatal("relative path should be rejected")
	}
	if isSafePath("/xh-evidence/../../etc/passwd") {
		t.Fatal("traversal should be rejected")
	}
}
