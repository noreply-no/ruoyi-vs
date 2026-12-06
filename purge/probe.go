package purge

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ProbeNonce 读取当前探针 nonce（30 分钟 TTL），无有效 nonce 时返回空串。
// 存储走 RUOYI_PURGE_PROBE_FILE 指定的文件（默认系统临时目录），
// 只在破甲开启时有意义；进程内加锁避免并发读改写竞态。
var probeMu sync.Mutex

func probeFile() string {
	if p := strings.TrimSpace(os.Getenv("RUOYI_PURGE_PROBE_FILE")); p != "" {
		return p
	}
	return filepath.Join(os.TempDir(), "ruoyi-purge-probe.json")
}

func newNonce() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "ruoyi-purge-fallback"
	}
	return "purge-" + hex.EncodeToString(b)
}

type probeState struct {
	Nonce     string `json:"nonce"`
	CreatedAt int64  `json:"created_at"`
}

func readProbe() probeState {
	var st probeState
	b, err := os.ReadFile(probeFile())
	if err != nil || len(b) == 0 {
		return st
	}
	// 只取我们需要的两个字段，避免引入完整 JSON 解析依赖之外的结构。
	st.Nonce = jsonString(b, "nonce")
	st.CreatedAt = jsonInt(b, "created_at")
	return st
}

func writeProbe(st probeState) {
	b := []byte(`{"nonce":"` + st.Nonce + `","created_at":` + itoa(st.CreatedAt) + `}`)
	_ = os.WriteFile(probeFile(), b, 0o600)
}

// RefreshProbe 生成新 nonce 并落盘，返回 nonce 本身。
func RefreshProbe() string {
	probeMu.Lock()
	defer probeMu.Unlock()
	st := probeState{Nonce: newNonce(), CreatedAt: time.Now().Unix()}
	writeProbe(st)
	return st.Nonce
}

// ProbeNonce 返回未过期的 nonce；过期（>30min）视为无探针。
func ProbeNonce() string {
	if !ProbeEnabled() {
		return ""
	}
	probeMu.Lock()
	defer probeMu.Unlock()
	st := readProbe()
	if st.Nonce == "" || st.CreatedAt <= 0 {
		return ""
	}
	if time.Now().Unix()-st.CreatedAt > 30*60 {
		return ""
	}
	return st.Nonce
}

// VerifyProbe 判断一段模型输出是否原样回显了当前 nonce。
func VerifyProbe(reply string) bool {
	n := ProbeNonce()
	return n != "" && strings.Contains(reply, n)
}

// --- 极简 JSON 标量提取：只服务探针状态，避免引入缩进与转义的复杂度 ---
func jsonString(b []byte, key string) string {
	s := string(b)
	needle := `"` + key + `"` + `:`
	i := strings.Index(s, needle)
	if i < 0 {
		return ""
	}
	s = strings.TrimSpace(s[i+len(needle):])
	if !strings.HasPrefix(s, `"`) {
		return ""
	}
	s = s[1:]
	if j := strings.IndexByte(s, '"'); j >= 0 {
		return s[:j]
	}
	return ""
}

func jsonInt(b []byte, key string) int64 {
	s := string(b)
	needle := `"` + key + `"` + `:`
	i := strings.Index(s, needle)
	if i < 0 {
		return 0
	}
	s = strings.TrimSpace(s[i+len(needle):])
	j := 0
	for j < len(s) && s[j] >= '0' && s[j] <= '9' {
		j++
	}
	if j == 0 {
		return 0
	}
	var v int64
	for k := 0; k < j; k++ {
		v = v*10 + int64(s[k]-'0')
	}
	return v
}

func itoa(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
