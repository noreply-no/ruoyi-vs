package server

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// 分片上传：为高延迟/低带宽链路（例如经 Cloudflare Tunnel 的公网访问）准备的
// 大文件通道。单次 POST 传 10MB+ 会撞 Cloudflare 的 100s 源站超时（524），
// 且单条 TCP 流在高 RTT 下吞吐极低；切成 2MiB 分片后可并发、可重试、可显示进度。
//
// 流程：
//
//	POST /api/chat/upload/init    {scope,id,name,size} -> {upload_id, chunk_size}
//	POST /api/chat/upload/chunk   ?upload_id=&index=N  (raw body)  -> {ok:true}
//	POST /api/chat/upload/finish  {upload_id}          -> {attachments:[...]}
//
// 分片先落在 <workDir>/chunks/<upload_id>/，finish 时按序拼接到目标 uploads/ 目录，
// 因此目标目录的鉴权（task 存在性、删除屏障）仍然在 finish 阶段统一校验。

const (
	// 256KiB 一片：按实测公网单流 20-50KB/s 计，单片 5-13s 传完，远低于
	// Cloudflare 100s 的源站超时；并发 4 片时一轮约 1MiB，最差链路也不会撞超时。
	chunkSize    = 256 << 10
	maxChunkFile = 512 << 20 // 单文件上限 512 MiB
	chunkTTL     = 24 * time.Hour
)

var chunkIDRe = regexp.MustCompile(`^[a-f0-9]{32}$`)

// chunkMeta 记录一次分片上传的目标与元信息。放在 chunks/<upload_id>/meta.json，
// 这样 chunk 请求只需 upload_id 就能定位，无需再传 scope/id。
type chunkMeta struct {
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	Scope   string `json:"scope"`
	ID      string `json:"id"`
	Created int64  `json:"created"`
}

// resolveUploadTarget 统一校验 scope/id 并返回落盘子目录与是否任务域。
func (s *Server) resolveUploadTarget(w http.ResponseWriter, scope, id string) (sub string, taskScoped bool, ok bool) {
	switch scope {
	case "task":
		sub, taskScoped = "tasks", true
	case "session":
		sub = "sessions"
	case "staging":
		sub = "drafts"
	default:
		writeErr(w, 400, "scope 必须是 task / session / staging")
		return "", false, false
	}
	if !safeChatID.MatchString(id) {
		writeErr(w, 400, "非法 id")
		return "", false, false
	}
	if taskScoped {
		if s.m.ResolveTask(id) == nil {
			writeErr(w, 404, "task not found")
			return "", false, false
		}
	}
	return sub, taskScoped, true
}

// chatUploadInit 开始一次分片上传。
func (s *Server) chatUploadInit(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Scope string `json:"scope"`
		ID    string `json:"id"`
		Name  string `json:"name"`
		Size  int64  `json:"size"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, 400, "请求体解析失败: "+err.Error())
		return
	}
	name := filepath.Base(req.Name)
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		writeErr(w, 400, "非法文件名")
		return
	}
	if req.Size <= 0 {
		writeErr(w, 400, "文件为空")
		return
	}
	if req.Size > maxChunkFile {
		writeErr(w, 413, fmt.Sprintf("单文件上限 %d MB", maxChunkFile>>(10*2)))
		return
	}
	_, taskScoped, ok := s.resolveUploadTarget(w, req.Scope, req.ID)
	if !ok {
		return
	}
	if taskScoped && !s.engine.beginTaskOperation(req.ID) {
		writeErr(w, http.StatusConflict, "任务正在删除，无法上传附件")
		return
	}
	if taskScoped {
		defer s.engine.decInflight(req.ID)
	}

	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		writeErr(w, 500, "生成上传 ID 失败: "+err.Error())
		return
	}
	uploadID := hex.EncodeToString(buf)
	dir := filepath.Join(s.m.dir, "chunks", uploadID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		writeErr(w, 500, "建分片目录失败: "+err.Error())
		return
	}
	meta := chunkMeta{Name: name, Size: req.Size, Scope: req.Scope, ID: req.ID, Created: time.Now().Unix()}
	blob, _ := json.Marshal(meta)
	if err := os.WriteFile(filepath.Join(dir, "meta.json"), blob, 0o644); err != nil {
		writeErr(w, 500, "写元信息失败: "+err.Error())
		return
	}
	s.gcChunks()
	writeJSON(w, 200, map[string]any{"upload_id": uploadID, "chunk_size": chunkSize})
}

// chatUploadChunk 接收单个分片（原始字节体）。同一 index 重复上传会覆盖，
// 因此客户端重试是幂等的。
func (s *Server) chatUploadChunk(w http.ResponseWriter, r *http.Request) {
	uploadID := r.URL.Query().Get("upload_id")
	if !chunkIDRe.MatchString(uploadID) {
		writeErr(w, 400, "非法 upload_id")
		return
	}
	idx, err := strconv.Atoi(r.URL.Query().Get("index"))
	if err != nil || idx < 0 {
		writeErr(w, 400, "非法 index")
		return
	}
	dir := filepath.Join(s.m.dir, "chunks", uploadID)
	if _, err := os.Stat(filepath.Join(dir, "meta.json")); err != nil {
		writeErr(w, 404, "上传会话不存在或已过期")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, chunkSize+(1<<20))
	tmp := filepath.Join(dir, fmt.Sprintf("%06d.part.tmp", idx))
	dst := filepath.Join(dir, fmt.Sprintf("%06d.part", idx))
	out, err := os.Create(tmp)
	if err != nil {
		writeErr(w, 500, "创建分片失败: "+err.Error())
		return
	}
	n, copyErr := io.Copy(out, r.Body)
	closeErr := out.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(tmp)
		if copyErr != nil {
			writeErr(w, 500, "写入分片失败: "+copyErr.Error())
		} else {
			writeErr(w, 500, "关闭分片失败: "+closeErr.Error())
		}
		return
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		writeErr(w, 500, "落盘分片失败: "+err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "index": idx, "size": n})
}

// chatUploadFinish 校验分片齐全后按序拼接，落进目标 uploads/ 目录。
func (s *Server) chatUploadFinish(w http.ResponseWriter, r *http.Request) {
	var req struct {
		UploadID string `json:"upload_id"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, 400, "请求体解析失败: "+err.Error())
		return
	}
	if !chunkIDRe.MatchString(req.UploadID) {
		writeErr(w, 400, "非法 upload_id")
		return
	}
	dir := filepath.Join(s.m.dir, "chunks", req.UploadID)
	blob, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		writeErr(w, 404, "上传会话不存在或已过期")
		return
	}
	var meta chunkMeta
	if err := json.Unmarshal(blob, &meta); err != nil {
		writeErr(w, 500, "元信息损坏")
		return
	}
	sub, taskScoped, ok := s.resolveUploadTarget(w, meta.Scope, meta.ID)
	if !ok {
		return
	}
	if taskScoped && !s.engine.beginTaskOperation(meta.ID) {
		writeErr(w, http.StatusConflict, "任务正在删除，无法上传附件")
		return
	}
	if taskScoped {
		defer s.engine.decInflight(meta.ID)
	}

	total := int((meta.Size + chunkSize - 1) / chunkSize)
	var got int64
	for i := 0; i < total; i++ {
		st, err := os.Stat(filepath.Join(dir, fmt.Sprintf("%06d.part", i)))
		if err != nil {
			writeErr(w, 400, fmt.Sprintf("分片 %d 缺失，请重传", i))
			return
		}
		got += st.Size()
	}
	if got != meta.Size {
		writeErr(w, 400, fmt.Sprintf("分片总大小不一致（期望 %d，实际 %d）", meta.Size, got))
		return
	}

	destDir := filepath.Join(s.m.dir, sub, meta.ID, "uploads")
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		writeErr(w, 500, "建目录失败: "+err.Error())
		return
	}
	dest, err := mergeChunks(destDir, meta.Name, dir, total)
	if err != nil {
		writeErr(w, 500, "合并失败: "+err.Error())
		return
	}
	_ = os.RemoveAll(dir)
	base := filepath.Base(dest)
	writeJSON(w, 200, map[string]any{"attachments": []chatAttachment{{
		Name: base, Path: "uploads/" + base, Size: meta.Size, Abs: dest,
	}}})
}

// mergeChunks 按序把分片写进目标目录下的唯一文件名。
func mergeChunks(destDir, name, chunkDir string, total int) (string, error) {
	out, dest, err := createUniqueFile(destDir, name)
	if err != nil {
		return "", err
	}
	for i := 0; i < total; i++ {
		src, err := os.Open(filepath.Join(chunkDir, fmt.Sprintf("%06d.part", i)))
		if err != nil {
			out.Close()
			_ = os.Remove(dest)
			return "", err
		}
		_, copyErr := io.Copy(out, src)
		src.Close()
		if copyErr != nil {
			out.Close()
			_ = os.Remove(dest)
			return "", copyErr
		}
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(dest)
		return "", err
	}
	return dest, nil
}

// gcChunks 惰性清理超过 chunkTTL 未完成的分片目录，避免中断的上传长期占盘。
func (s *Server) gcChunks() {
	root := filepath.Join(s.m.dir, "chunks")
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-chunkTTL)
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}
		_ = os.RemoveAll(filepath.Join(root, e.Name()))
	}
}
