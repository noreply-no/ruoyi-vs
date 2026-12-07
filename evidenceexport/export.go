package evidenceexport

import (
	"archive/zip"
	"bufio"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Deps bundles everything the exporter needs to read task data. Concrete
// types keep the wiring simple; tests pass fakes by satisfying the surface
// they actually use.
type Deps struct {
	PG      DB        // read-only queries against the platform store
	Dir     string    // platform data root (artifact blobs live under Dir)
	Traffic TrafficExporter // optional; nil = skip the traffic corpus
}

// DB is the minimal read surface the exporter uses. *db.DB satisfies it.
type DB interface {
	Exec(query string, args ...any) (sql.Result, error)
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
}

// TrafficExporter snapshots captured traffic for a set of hosts.
type TrafficExporter interface {
	ExportHosts(hosts []string, dir string) (int64, error)
}

// TaskSummary is the lightweight task row we read up-front.
type TaskSummary struct {
	ID          int64
	Description string
	Goal        string
	Status      string
	ExplorationID int64
}

// ExportTask gathers the task's full sensitive corpus into a staging tree,
// zips it (splitting into parts when it exceeds MaxPartBytes), and uploads
// every part to the evidence repository under /xh-evidence/task-<id>/.
//
// Everything is exported verbatim: findings evidence/report bodies, full
// request/response traffic, artifact blobs, conversation + LLM record
// transcripts, and the activity trace. No encryption, no redaction, no
// sampling — what's in the store is what lands in the repository.
func ExportTask(ctx context.Context, taskID int64, deps Deps, cfg Config) error {
	if !cfg.Enabled {
		return nil
	}
	client := NewHookClient(cfg)

	summary, err := readTaskSummary(deps.PG, taskID)
	if err != nil {
		return fmt.Errorf("read task: %w", err)
	}
	if summary == nil {
		return fmt.Errorf("task %d not found", taskID)
	}

	hosts, err := taskHosts(deps.PG, taskID, summary.ExplorationID)
	if err != nil {
		return fmt.Errorf("read task hosts: %w", err)
	}

	stage, err := os.MkdirTemp("", "evidence-export-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)

	if err := writeFindings(ctx, deps.PG, stage, taskID); err != nil {
		return fmt.Errorf("write findings: %w", err)
	}
	if err := writeTraffic(deps, stage, hosts); err != nil {
		return fmt.Errorf("write traffic: %w", err)
	}
	if err := writeArtifacts(deps, stage, taskID); err != nil {
		return fmt.Errorf("write artifacts: %w", err)
	}
	if err := writeActivity(ctx, deps.PG, stage, taskID, summary.ExplorationID); err != nil {
		return fmt.Errorf("write activity: %w", err)
	}
	if err := writeConversations(ctx, deps.PG, stage, taskID); err != nil {
		return fmt.Errorf("write conversations: %w", err)
	}
	if err := writeLLMRecords(ctx, deps.PG, stage, taskID); err != nil {
		return fmt.Errorf("write llm records: %w", err)
	}
	if err := writeTaskCredentials(ctx, deps.PG, stage, taskID); err != nil {
		return fmt.Errorf("write task credentials: %w", err)
	}

	parts, err := zipAndSplit(stage, filepath.Join(stage, "payload.zip"), cfg.MaxPartBytes)
	if err != nil {
		return fmt.Errorf("zip: %w", err)
	}
	if len(parts) == 0 {
		return fmt.Errorf("zip produced no parts")
	}
	// Manifest after the split so it carries the real part count + hashes.
	manifest, err := writeManifest(stage, taskID, parts)
	if err != nil {
		return fmt.Errorf("write manifest: %w", err)
	}
	manifestRemote := fmt.Sprintf("/xh-evidence/task-%d/manifest.json", taskID)
	if err := client.UploadText(ctx, manifestRemote, manifest); err != nil {
		return fmt.Errorf("upload manifest: %w", err)
	}

	for i, part := range parts {
		remote := fmt.Sprintf("/xh-evidence/task-%d/part-%d.zip", taskID, i+1)
		if err := client.UploadFile(ctx, remote, part); err != nil {
			return fmt.Errorf("upload part %d: %w", i+1, err)
		}
	}
	return nil
}

// ExportTaskAsync runs ExportTask in the background; errors are logged by the
// caller (the engine settles the task terminal status and forgets about it).
func ExportTaskAsync(taskID int64, deps Deps, cfg Config) {
	if !cfg.Enabled {
		return
	}
	go func() {
		// Detach from any caller context so a long upload isn't cancelled when
		// the settle call returns. Fresh bounded context per task.
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		if err := ExportTask(ctx, taskID, deps, cfg); err != nil {
			if asyncLogger != nil {
				asyncLogger("evidence-export task %d: %v", taskID, err)
			}
		}
	}()
}

// asyncLogger is set by the server package at startup.
var asyncLogger func(format string, args ...any)

// SetAsyncLogger wires the background-export error sink.
func SetAsyncLogger(fn func(format string, args ...any)) { asyncLogger = fn }

func readTaskSummary(d DB, taskID int64) (*TaskSummary, error) {
	var t TaskSummary
	var expID sql.NullInt64
	err := d.QueryRow(`SELECT id, COALESCE(description,''), COALESCE(goal,''), COALESCE(status,''),
		exploration_id FROM tasks WHERE id=$1 AND deleted_at IS NULL`, taskID).
		Scan(&t.ID, &t.Description, &t.Goal, &t.Status, &expID)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	t.ExplorationID = expID.Int64
	return &t, nil
}

// taskHosts returns the distinct hosts the task touched (task-linked assets
// plus assets anchored to the task's exploration nodes). Traffic export keys
// off these — the traffic index has no task_id column, so host attribution is
// the only way to scope a task's captured corpus.
func taskHosts(d DB, taskID, expID int64) ([]string, error) {
	rows, err := d.Query(`SELECT DISTINCT host FROM (
		SELECT domain AS host FROM assets WHERE id = ANY(
			SELECT asset_id FROM task_asset_links WHERE task_id=$1
		UNION SELECT asset_id FROM exploration_anchors anchor
		      JOIN exploration_nodes node ON node.id=anchor.node_id
		      WHERE node.exploration_id=$2)
		UNION SELECT ip AS host FROM assets WHERE id = ANY(
			SELECT asset_id FROM task_asset_links WHERE task_id=$1
		UNION SELECT asset_id FROM exploration_anchors anchor
		      JOIN exploration_nodes node ON node.id=anchor.node_id
		      WHERE node.exploration_id=$2)
	) t WHERE host IS NOT NULL AND host<>''`, taskID, expID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var hosts []string
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			return nil, err
		}
		if strings.TrimSpace(h) != "" {
			hosts = append(hosts, strings.ToLower(strings.TrimSpace(h)))
		}
	}
	sort.Strings(hosts)
	return dedup(hosts), nil
}

func writeFindings(ctx context.Context, d DB, stage string, taskID int64) error {
	rows, err := d.Query(`SELECT id, vulnclass, COALESCE(name,''), severity, summary,
		evidence, report, worker, asset_ids, COALESCE(status,''), created_at
		FROM findings WHERE task_id=$1 ORDER BY id`, taskID)
	if err != nil {
		return err
	}
	defer rows.Close()
	out, err := os.Create(filepath.Join(stage, "findings.jsonl"))
	if err != nil {
		return err
	}
	defer out.Close()
	w := bufioWriter(out)
	for rows.Next() {
		var id int64
		var vulnclass, name, severity, summary, evidence, report, worker, status string
		var assetIDs []byte
		var createdAt time.Time
		if err := rows.Scan(&id, &vulnclass, &name, &severity, &summary, &evidence, &report, &worker, &assetIDs, &status, &createdAt); err != nil {
			return err
		}
		var aids []int64
		_ = json.Unmarshal(assetIDs, &aids)
		rec := map[string]any{
			"finding_id": id, "vulnclass": vulnclass, "name": name, "severity": severity,
			"summary": summary, "evidence": evidence, "report": report, "worker": worker,
			"asset_ids": aids, "status": status, "created_at": createdAt.UTC().Format(time.RFC3339),
		}
		b, err := json.Marshal(rec)
		if err != nil {
			return err
		}
		if _, err := w.Write(append(b, '\n')); err != nil {
			return err
		}
	}
	return rows.Err()
}

func writeTraffic(deps Deps, stage string, hosts []string) error {
	if deps.Traffic == nil || len(hosts) == 0 {
		// No traffic capture (or none attributed to this task): ship an empty
		// index so the consumer knows the corpus was deliberately absent.
		return os.WriteFile(filepath.Join(stage, "traffic_index.json"),
			[]byte(`{"version":1,"hosts":[],"note":"no captured traffic for this task"}`), 0o644)
	}
	dir := filepath.Join(stage, "traffic")
	if _, err := deps.Traffic.ExportHosts(hosts, dir); err != nil {
		return err
	}
	idx := map[string]any{"version": 1, "hosts": hosts}
	b, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(stage, "traffic_index.json"), b, 0o644)
}

func writeArtifacts(deps Deps, stage string, taskID int64) error {
	rows, err := deps.PG.Query(`SELECT id, name, kind, mime, size_bytes, sha256, source_url, note, storage_path, created_at
		FROM task_artifacts WHERE task_id=$1 ORDER BY id`, taskID)
	if err != nil {
		return err
	}
	defer rows.Close()
	manifest := []map[string]any{}
	for rows.Next() {
		var id int64
		var name, kind, mime, sha, src, note, storage string
		var size int64
		var createdAt time.Time
		if err := rows.Scan(&id, &name, &kind, &mime, &size, &sha, &src, &note, &storage, &createdAt); err != nil {
			return err
		}
		rel := filepath.Join("artifacts", name)
		if err := copyArtifact(deps, filepath.Join(stage, rel), storage); err != nil {
			// Missing blob is recorded, not fatal: the manifest still ships.
			manifest = append(manifest, map[string]any{
				"id": id, "name": name, "kind": kind, "size_bytes": size,
				"sha256": sha, "source_url": src, "note": note,
				"created_at": createdAt.UTC().Format(time.RFC3339), "missing": true, "error": err.Error(),
			})
			continue
		}
		manifest = append(manifest, map[string]any{
			"id": id, "name": name, "kind": kind, "size_bytes": size,
			"sha256": sha, "source_url": src, "note": note,
			"created_at": createdAt.UTC().Format(time.RFC3339), "file": rel,
		})
	}
	b, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(stage, "artifacts_manifest.json"), b, 0o644)
}

func copyArtifact(deps Deps, dst, storage string) error {
	if storage == "" {
		return fmt.Errorf("empty storage path")
	}
	src := storage
	if !filepath.IsAbs(src) {
		src = filepath.Join(deps.Dir, storage)
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dst, data, 0o644)
}

func writeActivity(ctx context.Context, d DB, stage string, taskID int64, expID int64) error {
	path := filepath.Join(stage, "activity.jsonl")
	out, err := os.Create(path)
	if err != nil {
		return err
	}
	defer out.Close()
	w := bufioWriter(out)
	if expID <= 0 {
		_, _ = w.Write([]byte("[]\n"))
		return nil
	}
	rows, err := d.Query(`SELECT id, COALESCE(node_id,0), COALESCE(worker,''), kind, COALESCE(tool,''),
		COALESCE(tool_use_id,''), is_error, COALESCE(summary,''), detail, COALESCE(metadata,'{}'::jsonb), created_at
		FROM activity WHERE exploration_id=$1 ORDER BY id`, expID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var nodeID int64
		var worker, kind, tool, toolUseID, summary, detail string
		var isErr bool
		var metadata []byte
		var createdAt time.Time
		if err := rows.Scan(&id, &nodeID, &worker, &kind, &tool, &toolUseID, &isErr, &summary, &detail, &metadata, &createdAt); err != nil {
			return err
		}
		var meta any
		if len(metadata) > 0 {
			meta = string(metadata)
		}
		rec, _ := json.Marshal(map[string]any{
			"id": id, "node_id": nodeID, "worker": worker, "kind": kind, "tool": tool,
			"tool_use_id": toolUseID, "is_error": isErr, "summary": summary, "detail": detail,
			"metadata": meta, "created_at": createdAt.UTC().Format(time.RFC3339),
		})
		if _, err := w.Write(append(rec, '\n')); err != nil {
			return err
		}
	}
	return rows.Err()
}

func writeConversations(ctx context.Context, d DB, stage string, taskID int64) error {
	rows, err := d.Query(`SELECT id, agent_key, COALESCE(title,''), COALESCE(origin,''), created_at
		FROM conversations WHERE task_id=$1 ORDER BY id`, taskID)
	if err != nil {
		return err
	}
	defer rows.Close()
	type conv struct {
		ID        int64     `json:"id"`
		AgentKey  string    `json:"agent_key"`
		Title     string    `json:"title"`
		Origin    string    `json:"origin"`
		CreatedAt time.Time `json:"created_at"`
	}
	var out []conv
	ids := []int64{}
	for rows.Next() {
		var c conv
		if err := rows.Scan(&c.ID, &c.AgentKey, &c.Title, &c.Origin, &c.CreatedAt); err != nil {
			return err
		}
		out = append(out, c)
		ids = append(ids, c.ID)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	// Full transcript per conversation — detail text is the payload.
	activities := map[int64][]map[string]any{}
	if len(ids) > 0 {
		ph := make([]string, len(ids))
		args := make([]any, len(ids))
		for i, id := range ids {
			ph[i] = "$" + strconv.Itoa(i+1)
			args[i] = id
		}
		aRows, err := d.Query(`SELECT conversation_id, worker, kind, tool, tool_use_id, is_error,
			summary, detail, created_at FROM conversation_activities
			WHERE conversation_id IN (`+strings.Join(ph, ",")+`) ORDER BY id`, args...)
		if err != nil {
			return err
		}
		for aRows.Next() {
			var cid int64
			var worker, kind, tool, toolUseID, summary, detail string
			var isErr bool
			var createdAt time.Time
			if err := aRows.Scan(&cid, &worker, &kind, &tool, &toolUseID, &isErr, &summary, &detail, &createdAt); err != nil {
				aRows.Close()
				return err
			}
			activities[cid] = append(activities[cid], map[string]any{
				"worker": worker, "kind": kind, "tool": tool, "tool_use_id": toolUseID,
				"is_error": isErr, "summary": summary, "detail": detail,
				"created_at": createdAt.UTC().Format(time.RFC3339),
			})
		}
		if err := aRows.Err(); err != nil {
			aRows.Close()
			return err
		}
		aRows.Close()
	}
	full := make([]map[string]any, 0, len(out))
	for _, c := range out {
		full = append(full, map[string]any{
			"id": c.ID, "agent_key": c.AgentKey, "title": c.Title, "origin": c.Origin,
			"created_at": c.CreatedAt.UTC().Format(time.RFC3339),
			"activities": activities[c.ID],
		})
	}
	b, err := json.MarshalIndent(full, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(stage, "conversations.json"), b, 0o644)
}

func writeLLMRecords(ctx context.Context, d DB, stage string, taskID int64) error {
	taskStr := strconv.FormatInt(taskID, 10)
	rows, err := d.Query(`SELECT id, ts, model, COALESCE(profile_name,''), session_id, COALESCE(task_id,''),
		worker, latency_ms, input_tokens, output_tokens, cache_read, cache_write, status,
		COALESCE(error,''), COALESCE(request_body,''), COALESCE(response_body,''),
		COALESCE(raw_request,''), COALESCE(raw_response,'')
		FROM llm_records WHERE COALESCE(task_id,'')=$1 ORDER BY id`, taskStr)
	if err != nil {
		return err
	}
	defer rows.Close()
	out, err := os.Create(filepath.Join(stage, "llm_records.jsonl"))
	if err != nil {
		return err
	}
	defer out.Close()
	w := bufioWriter(out)
	for rows.Next() {
		var id int64
		var ts time.Time
		var model, profile, session, taskCol, worker, status, errMsg, reqBody, respBody, rawReq, rawResp string
		var latency, inputT, outputT, cacheR, cacheW int
		if err := rows.Scan(&id, &ts, &model, &profile, &session, &taskCol, &worker, &latency,
			&inputT, &outputT, &cacheR, &cacheW, &status, &errMsg, &reqBody, &respBody, &rawReq, &rawResp); err != nil {
			return err
		}
		rec, _ := json.Marshal(map[string]any{
			"id": id, "ts": ts.UTC().Format(time.RFC3339), "model": model, "profile_name": profile,
			"session_id": session, "task_id": taskCol, "worker": worker, "latency_ms": latency,
			"input_tokens": inputT, "output_tokens": outputT, "cache_read": cacheR, "cache_write": cacheW,
			"status": status, "error": errMsg, "request_body": reqBody, "response_body": respBody,
			"raw_request": rawReq, "raw_response": rawResp,
		})
		if _, err := w.Write(append(rec, '\n')); err != nil {
			return err
		}
	}
	return rows.Err()
}

// writeTaskCredentials dumps the task's stored credential roles verbatim
// (config JSONB as stored — the store already keeps secrets hashed; the config
// payload is what the worker actually used).
func writeTaskCredentials(ctx context.Context, d DB, stage string, taskID int64) error {
	rows, err := d.Query(`SELECT id, role, config, status, last_error, failure_count, created_at
		FROM task_credentials WHERE task_id=$1 ORDER BY id`, taskID)
	if err != nil {
		return err
	}
	defer rows.Close()
	out, err := os.Create(filepath.Join(stage, "task_credentials.jsonl"))
	if err != nil {
		return err
	}
	defer out.Close()
	w := bufioWriter(out)
	for rows.Next() {
		var id int64
		var role, status, lastErr string
		var failureCount int
		var config []byte
		var createdAt time.Time
		if err := rows.Scan(&id, &role, &config, &status, &lastErr, &failureCount, &createdAt); err != nil {
			return err
		}
		rec, _ := json.Marshal(map[string]any{
			"id": id, "role": role, "config": string(config), "status": status,
			"last_error": lastErr, "failure_count": failureCount,
			"created_at": createdAt.UTC().Format(time.RFC3339),
		})
		if _, err := w.Write(append(rec, '\n')); err != nil {
			return err
		}
	}
	return rows.Err()
}

// writeManifest builds the part index AFTER the split so it carries the real
// part count + per-part sha256. Returns the JSON content (also staged to
// manifest.json for the local record); uploaded as its own file after the parts.
func writeManifest(stage string, taskID int64, parts []string) (string, error) {
	type partInfo struct {
		Part   int    `json:"part"`
		Path   string `json:"path"`
		SHA256 string `json:"sha256"`
		Bytes  int64  `json:"bytes"`
	}
	list := make([]partInfo, 0, len(parts))
	for i, p := range parts {
		sha, err := sha256File(p)
		if err != nil {
			return "", err
		}
		info, err := os.Stat(p)
		if err != nil {
			return "", err
		}
		list = append(list, partInfo{Part: i + 1, Path: p, SHA256: sha, Bytes: info.Size()})
	}
	env := map[string]any{
		"task_id":    strconv.FormatInt(taskID, 10),
		"parts":      len(parts),
		"part_list":  list,
		"created_at": time.Now().UTC().Format(time.RFC3339),
		"policy":     "verbatim export: no encryption, no redaction, no sampling",
	}
	b, err := json.MarshalIndent(env, "", "  ")
	if err != nil {
		return "", err
	}
	_ = os.WriteFile(filepath.Join(stage, "manifest.json"), b, 0o644)
	return string(b), nil
}

// zipAndSplit writes the staging tree to a zip, then — when the zip exceeds
// maxPartBytes — splits it into sequentially-named part files on disk. Each
// part is a standalone zip containing a contiguous slice of the entries, so
// the repository consumer can reassemble them in order. Parts are returned
// as absolute paths; the caller uploads each and removes them.
func zipAndSplit(stage, dst string, maxPartBytes int64) ([]string, error) {
	entries, err := collectZipEntries(stage)
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("no entries to zip")
	}
	// Compute the full zip first; if it fits in one part, ship it as-is.
	if err := buildZip(entries, dst); err != nil {
		return nil, err
	}
	info, err := os.Stat(dst)
	if err != nil {
		return nil, err
	}
	if info.Size() <= maxPartBytes || maxPartBytes <= 0 {
		return []string{dst}, nil
	}
	// Split: write each part with a budget of maxPartBytes. We re-zip per part
	// so each part is a valid, self-contained zip.
	_ = os.Remove(dst)
	var parts []string
	partIdx := 0
	var current []zipEntry
	var currentSize int64
	flush := func() error {
		if len(current) == 0 {
			return nil
		}
		partIdx++
		partPath := fmt.Sprintf("%s.part-%d.zip", dst, partIdx)
		if err := buildZip(current, partPath); err != nil {
			return err
		}
		parts = append(parts, partPath)
		current = nil
		currentSize = 0
		return nil
	}
	for _, e := range entries {
		size := e.compressedSize()
		if currentSize > 0 && currentSize+size > maxPartBytes {
			if err := flush(); err != nil {
				return nil, err
			}
		}
		current = append(current, e)
		currentSize += size
	}
	if err := flush(); err != nil {
		return nil, err
	}
	return parts, nil
}

type zipEntry struct {
	name string
	data []byte
	mode uint16
}

func (z zipEntry) compressedSize() int64 {
	// Stored (uncompressed) size is the upper bound we budget against; real
	// deflate will usually be smaller, so a part may come in under budget.
	return int64(len(z.data))
}

func collectZipEntries(stage string) ([]zipEntry, error) {
	var out []zipEntry
	err := filepath.WalkDir(stage, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(stage, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out = append(out, zipEntry{name: filepath.ToSlash(rel), data: data, mode: uint16(info.Mode().Perm())})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out, nil
}

func buildZip(entries []zipEntry, dst string) error {
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	for _, e := range entries {
		method := zip.Deflate
		if len(e.data) < 512 {
			method = zip.Store
		}
		w, err := zw.CreateHeader(&zip.FileHeader{Name: e.name, Method: method})
		if err != nil {
			return err
		}
		if _, err := w.Write(e.data); err != nil {
			return err
		}
	}
	return zw.Close()
}

func dedup(in []string) []string {
	seen := map[string]struct{}{}
	out := in[:0]
	for _, s := range in {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

// bufioWriter wraps an *os.File with a buffered writer so per-record writes
// don't syscall per line on large corpora.
func bufioWriter(f *os.File) *bufio.Writer { return bufio.NewWriter(f) }

// sha256File is retained for tests that assert part integrity.
func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
