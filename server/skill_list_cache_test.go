package server

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// writeTestSkill 在 dir 下建一个技能目录，SKILL.md 带最小可用 frontmatter。
func writeTestSkill(t *testing.T, root, name, desc string) {
	t.Helper()
	d := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Join(d, "scripts"), 0o755); err != nil {
		t.Fatalf("mkdir skill: %v", err)
	}
	md := "---\nname: " + name + "\ndescription: " + desc + "\n---\n\n# " + name + "\n"
	if err := os.WriteFile(filepath.Join(d, "SKILL.md"), []byte(md), 0o644); err != nil {
		t.Fatalf("write SKILL.md: %v", err)
	}
	if err := os.WriteFile(filepath.Join(d, "scripts", "run.sh"), []byte("echo hi\n"), 0o644); err != nil {
		t.Fatalf("write script: %v", err)
	}
}

func entryByName(entries []skillFsEntry, name string) *skillFsEntry {
	for i := range entries {
		if entries[i].Name == name {
			return &entries[i]
		}
	}
	return nil
}

// TestBuildSkillFsEntries 验证快照内容：目录、描述、文件树都齐。
func TestBuildSkillFsEntries(t *testing.T) {
	root := t.TempDir()
	writeTestSkill(t, root, "alpha", "第一个技能")
	writeTestSkill(t, root, "beta", "second")

	entries, err := buildSkillFsEntries(root)
	if err != nil {
		t.Fatalf("buildSkillFsEntries: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("want 2 entries, got %d", len(entries))
	}
	a := entryByName(entries, "alpha")
	if a == nil {
		t.Fatal("alpha missing")
	}
	if a.Description != "第一个技能" {
		t.Fatalf("alpha description = %q", a.Description)
	}
	// 文件树必须包含 SKILL.md 与 scripts/ 下的文件（正斜杠、目录带尾斜杠）。
	var hasMD, hasScript, hasDir bool
	for _, f := range a.Files {
		switch f {
		case "SKILL.md":
			hasMD = true
		case "scripts/run.sh":
			hasScript = true
		case "scripts/":
			hasDir = true
		}
	}
	if !hasMD || !hasScript || !hasDir {
		t.Fatalf("alpha files incomplete: %v", a.Files)
	}
}

// TestSkillFsCacheHitAndInvalidate 验证：命中不重扫、失效后立即重建。
func TestSkillFsCacheHitAndInvalidate(t *testing.T) {
	root := t.TempDir()
	writeTestSkill(t, root, "alpha", "first")
	s := &Server{skillDir: root}

	first, err := s.skillFsEntries()
	if err != nil {
		t.Fatalf("first snapshot: %v", err)
	}
	if len(first) != 1 {
		t.Fatalf("want 1 entry, got %d", len(first))
	}

	// 新增技能但不动缓存：应仍是旧快照（缓存生效）。
	writeTestSkill(t, root, "beta", "second")
	cached, err := s.skillFsEntries()
	if err != nil {
		t.Fatalf("cached snapshot: %v", err)
	}
	if len(cached) != 1 {
		t.Fatalf("cache should hide new dir, got %d entries", len(cached))
	}

	// 主动失效后必须看到新技能。
	s.invalidateSkillCache()
	refreshed, err := s.skillFsEntries()
	if err != nil {
		t.Fatalf("refreshed snapshot: %v", err)
	}
	if len(refreshed) != 2 {
		t.Fatalf("after invalidate want 2 entries, got %d", len(refreshed))
	}
}

// TestSkillFsCacheTTL 验证 TTL 兜底：绕过 API 的文件改动在 TTL 后自动可见。
func TestSkillFsCacheTTL(t *testing.T) {
	root := t.TempDir()
	writeTestSkill(t, root, "alpha", "first")
	s := &Server{skillDir: root}

	if _, err := s.skillFsEntries(); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	writeTestSkill(t, root, "beta", "second")

	// 把 loaded 时间推到 TTL 之外，模拟过期。
	s.skillCache.mu.Lock()
	s.skillCache.loaded = time.Now().Add(-2 * skillListTTL)
	s.skillCache.mu.Unlock()

	entries, err := s.skillFsEntries()
	if err != nil {
		t.Fatalf("snapshot after ttl: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("after ttl want 2 entries, got %d", len(entries))
	}
}

// TestSkillFsCacheTracksSkillDir 验证 skillDir 变化时不会返回别的目录的快照。
func TestSkillFsCacheTracksSkillDir(t *testing.T) {
	rootA := t.TempDir()
	rootB := t.TempDir()
	writeTestSkill(t, rootA, "alpha", "a")
	writeTestSkill(t, rootB, "beta", "b")

	s := &Server{skillDir: rootA}
	if e, err := s.skillFsEntries(); err != nil || len(e) != 1 || e[0].Name != "alpha" {
		t.Fatalf("rootA snapshot wrong: %v %v", e, err)
	}
	s.skillDir = rootB
	e, err := s.skillFsEntries()
	if err != nil {
		t.Fatalf("rootB snapshot: %v", err)
	}
	if len(e) != 1 || e[0].Name != "beta" {
		t.Fatalf("rootB snapshot leaked rootA data: %v", e)
	}
}
