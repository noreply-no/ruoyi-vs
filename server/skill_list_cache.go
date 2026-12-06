package server

import (
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/Autumn-27/norma/skill"
)

// skillListTTL 是技能目录快照的兜底有效期。通过 API 的增删改（创建技能、
// 删除、写文件、改 meta、建目录、上传）都会主动失效，不依赖 TTL；TTL 只覆盖
// 绕过 API 的直接文件系统改动（SSH/脚本/外部同步），最多滞后这么久。
const skillListTTL = 5 * time.Second

// skillFsEntry 是单个技能目录的文件系统快照，字段与 skillFileNode 一一对应，
// 但不含调用统计（那是 DB 数据，每次请求现查，避免把用量信息也缓存住）。
type skillFsEntry struct {
	Name          string
	Description   string
	License       string
	Compatibility string
	MCPs          []string
	Tags          SkillTags
	Files         []string
}

// skillFsCache 缓存 /api/skills 的文件系统侧产物。读多写少：UI 每次打开技能
// 面板都会拉一次列表，而技能内容几乎不变。
type skillFsCache struct {
	mu      sync.Mutex
	loaded  time.Time
	dir     string
	entries []skillFsEntry
}

// invalidateSkillCache 丢弃技能目录快照。任何技能写操作成功后必须调用，
// 否则用户改完要等 TTL 才看到自己的改动。
func (s *Server) invalidateSkillCache() {
	c := &s.skillCache
	c.mu.Lock()
	c.loaded = time.Time{}
	c.entries = nil
	c.mu.Unlock()
}

// skillFsEntries 返回技能目录快照，必要时重建。
//
// 成本说明：重建会读 32 个 SKILL.md（LoadDir 解析 frontmatter + LoadSkillTags
// 再解析一遍标签）并逐目录递归 walk 文件树，实测 ~4ms；缓存命中是一次 map
// 读取。skillDir 变化（配置切换）也会触发重建。
func (s *Server) skillFsEntries() ([]skillFsEntry, error) {
	c := &s.skillCache
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.loaded.IsZero() && c.dir == s.skillDir && time.Since(c.loaded) < skillListTTL {
		return c.entries, nil
	}
	entries, err := buildSkillFsEntries(s.skillDir)
	if err != nil {
		return nil, err
	}
	c.loaded = time.Now()
	c.dir = s.skillDir
	c.entries = entries
	return entries, nil
}

// buildSkillFsEntries 扫描技能根目录，产出一份不可变快照（调用方只读）。
func buildSkillFsEntries(skillDir string) ([]skillFsEntry, error) {
	_ = os.MkdirAll(skillDir, 0o755)
	allReg, _ := skill.LoadDir(skillDir)
	metaByDir := map[string]skill.Skill{}
	if allReg != nil {
		for _, sk := range allReg.List() {
			if sk.Dir != "" {
				metaByDir[filepath.Base(sk.Dir)] = sk
			}
		}
	}
	dirEntries, err := os.ReadDir(skillDir)
	if err != nil {
		return nil, err
	}
	// 标准化标签（CWE/ATT&CK/class）：可选元数据，解析失败只是没有标签。
	tagsByDir := LoadSkillTags(skillDir)
	out := make([]skillFsEntry, 0, len(dirEntries))
	for _, e := range dirEntries {
		if !e.IsDir() {
			continue
		}
		dirName := e.Name()
		ent := skillFsEntry{Name: dirName}
		if meta, ok := metaByDir[dirName]; ok {
			ent.Description = meta.Description
			ent.License = meta.License
			ent.Compatibility = meta.Compatibility
			ent.MCPs = meta.MCPs
		}
		if tags, ok := tagsByDir[dirName]; ok {
			ent.Tags = tags
		}
		ent.Files, _ = walkSkillFiles(filepath.Join(skillDir, dirName))
		if ent.Files == nil {
			ent.Files = []string{}
		}
		out = append(out, ent)
	}
	return out, nil
}
