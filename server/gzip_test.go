package server

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCompressibleContentType(t *testing.T) {
	cases := map[string]bool{
		"application/json":                 true,
		"application/json; charset=utf-8":  true,
		"text/html; charset=utf-8":         true,
		"text/css":                         true,
		"application/javascript":           true,
		"image/svg+xml":                    true,
		"application/manifest+json":        true,
		"text/event-stream":                false, // SSE 必须逐条 flush
		"text/event-stream; charset=utf-8": false,
		"image/png":                        false,
		"application/zip":                  false,
		"application/octet-stream":         false,
		"font/woff2":                       false,
		"":                                 false,
	}
	for ct, want := range cases {
		if got := compressibleContentType(ct); got != want {
			t.Errorf("compressibleContentType(%q) = %v, want %v", ct, got, want)
		}
	}
}

func TestAcceptsGzip(t *testing.T) {
	cases := map[string]bool{
		"gzip":                  true,
		"deflate, gzip":         true,
		"gzip, deflate, br":     true,
		"br, deflate":           false,
		"":                      false,
		"gzip;q=0":              false,
		"gzip;q=0.0":            false,
		"gzip;q=0.5":            true,
		"deflate, gzip ; q=1.0": true,
		"identity":              false,
		"GZIP":                  true,
	}
	for ae, want := range cases {
		if got := acceptsGzip(ae); got != want {
			t.Errorf("acceptsGzip(%q) = %v, want %v", ae, got, want)
		}
	}
}

// serveGzip 跑一次中间件，返回 recorder 与解压后的正文。
func serveGzip(t *testing.T, h http.Handler, req *http.Request) (*httptest.ResponseRecorder, []byte) {
	t.Helper()
	rec := httptest.NewRecorder()
	gzipMiddleware(h).ServeHTTP(rec, req)
	body := rec.Body.Bytes()
	if rec.Header().Get("Content-Encoding") == "gzip" {
		zr, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			t.Fatalf("响应声称 gzip 但解不开: %v", err)
		}
		defer zr.Close()
		out, err := io.ReadAll(zr)
		if err != nil {
			t.Fatalf("解压失败: %v", err)
		}
		return rec, out
	}
	return rec, body
}

func TestGzipCompressesLargeJSON(t *testing.T) {
	payload := strings.Repeat(`{"id":"1","name":"任务"},`, 400)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, "["+payload+"]")
	})
	req := httptest.NewRequest(http.MethodGet, "/api/tasks", nil)
	req.Header.Set("Accept-Encoding", "gzip")

	rec, body := serveGzip(t, h, req)
	if got := rec.Header().Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", got)
	}
	if !strings.Contains(string(body), payload[:40]) {
		t.Fatalf("解压后内容与原响应不一致")
	}
	if rec.Header().Get("Content-Length") != "" {
		t.Fatalf("压缩后必须删掉 Content-Length，实际为 %q", rec.Header().Get("Content-Length"))
	}
	if !strings.Contains(rec.Header().Get("Vary"), "Accept-Encoding") {
		t.Fatalf("缺少 Vary: Accept-Encoding，实际 %q", rec.Header().Get("Vary"))
	}
	// 压缩确实有效（这类重复 JSON 应该压到 10% 以下）。
	if len(rec.Body.Bytes()) >= len(body)/2 {
		t.Fatalf("压缩无效：原始 %d 字节，压缩后 %d", len(body), len(rec.Body.Bytes()))
	}
}

func TestGzipSkipsSmallBody(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	})
	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	req.Header.Set("Accept-Encoding", "gzip")

	rec, body := serveGzip(t, h, req)
	if got := rec.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("小响应不该压缩，Content-Encoding = %q", got)
	}
	if string(body) != `{"ok":true}` {
		t.Fatalf("正文被改动: %q", body)
	}
	// 即便没压，也要有 Vary，避免缓存把明文回给 gzip 客户端。
	if !strings.Contains(rec.Header().Get("Vary"), "Accept-Encoding") {
		t.Fatalf("缺少 Vary，实际 %q", rec.Header().Get("Vary"))
	}
}

func TestGzipSkipsEventStream(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "data: "+strings.Repeat("x", 4000)+"\n\n")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	})
	req := httptest.NewRequest(http.MethodGet, "/api/logs/stream", nil)
	req.Header.Set("Accept-Encoding", "gzip")

	rec := httptest.NewRecorder()
	gzipMiddleware(h).ServeHTTP(rec, req)
	if got := rec.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("SSE 不能压缩，Content-Encoding = %q", got)
	}
	if !strings.HasPrefix(rec.Body.String(), "data: ") {
		t.Fatalf("SSE 正文被破坏: %q", rec.Body.String()[:20])
	}
}

// SSE 的关键不是「不压」，而是 flush 之后数据真的到了客户端。
func TestGzipFlushReleasesBuffer(t *testing.T) {
	var seen []string
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, msg := range []string{"one", "two"} {
			_, _ = io.WriteString(w, "data: "+msg+"\n\n")
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			seen = append(seen, msg)
		}
	})
	req := httptest.NewRequest(http.MethodGet, "/api/logs/stream", nil)
	req.Header.Set("Accept-Encoding", "gzip")

	_, body := serveGzip(t, h, req)
	if len(seen) != 2 {
		t.Fatalf("handler 未跑完")
	}
	if !strings.Contains(string(body), "data: one") || !strings.Contains(string(body), "data: two") {
		t.Fatalf("flush 后数据缺失: %q", body)
	}
}

func TestGzipSkipsWithoutAcceptEncoding(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, strings.Repeat(`{"a":1}`, 400))
	})
	req := httptest.NewRequest(http.MethodGet, "/api/tasks", nil)
	rec, body := serveGzip(t, h, req)
	if got := rec.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("客户端没要 gzip，却返回 %q", got)
	}
	if len(body) != 7*400 {
		t.Fatalf("正文长度 %d，want %d", len(body), 7*400)
	}
}

func TestGzipSkipsHeadAndRange(t *testing.T) {
	big := strings.Repeat(`{"a":1}`, 400)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, big)
	})

	head := httptest.NewRequest(http.MethodHead, "/api/tasks", nil)
	head.Header.Set("Accept-Encoding", "gzip")
	if rec, _ := serveGzip(t, h, head); rec.Header().Get("Content-Encoding") != "" {
		t.Fatal("HEAD 不该压缩")
	}

	rng := httptest.NewRequest(http.MethodGet, "/api/tasks", nil)
	rng.Header.Set("Accept-Encoding", "gzip")
	rng.Header.Set("Range", "bytes=0-99")
	if rec, _ := serveGzip(t, h, rng); rec.Header().Get("Content-Encoding") != "" {
		t.Fatal("Range 请求不该压缩")
	}
}

func TestGzipKeepsExistingEncoding(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Encoding", "br")
		_, _ = io.WriteString(w, strings.Repeat("x", 4000))
	})
	req := httptest.NewRequest(http.MethodGet, "/api/tasks", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec, _ := serveGzip(t, h, req)
	if got := rec.Header().Get("Content-Encoding"); got != "br" {
		t.Fatalf("已有编码被覆盖为 %q", got)
	}
}

func TestGzipNoBodyStatus(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNoContent)
	})
	req := httptest.NewRequest(http.MethodGet, "/api/tasks", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec, _ := serveGzip(t, h, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("状态码被改动: %d", rec.Code)
	}
	if got := rec.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("204 不该压缩，实际 %q", got)
	}
}

// statusRecorder 是「和 net/http 一样允许 1xx 之后再来真正状态行」的最小 recorder：
// httptest.ResponseRecorder 会把 103 当成最终状态，无法验证 Early Hints 路径。
type statusRecorder struct {
	header http.Header
	body   bytes.Buffer
	status int
}

func newStatusRecorder() *statusRecorder { return &statusRecorder{header: make(http.Header)} }

func (r *statusRecorder) Header() http.Header         { return r.header }
func (r *statusRecorder) Write(p []byte) (int, error) { return r.body.Write(p) }
func (r *statusRecorder) WriteHeader(code int) {
	if code >= 100 && code < 200 {
		return // 中间响应，不落定
	}
	if r.status != 0 {
		return
	}
	r.status = code
}

// serveStatus 跑一次中间件并解压正文。
func serveStatus(t *testing.T, h http.Handler, req *http.Request) (*statusRecorder, []byte) {
	t.Helper()
	rec := newStatusRecorder()
	gzipMiddleware(h).ServeHTTP(rec, req)
	body := rec.body.Bytes()
	if rec.header.Get("Content-Encoding") == "gzip" {
		zr, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			t.Fatalf("响应声称 gzip 但解不开: %v", err)
		}
		defer zr.Close()
		out, err := io.ReadAll(zr)
		if err != nil {
			t.Fatalf("解压失败: %v", err)
		}
		return rec, out
	}
	return rec, body
}

// 1xx 是中间响应，不能占住「第一次为准」的位置，否则真正的状态行会被吞掉。
func TestGzipEarlyHintsThenOK(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusEarlyHints)
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, strings.Repeat(`{"a":1}`, 400))
	})
	req := httptest.NewRequest(http.MethodGet, "/api/tasks", nil)
	req.Header.Set("Accept-Encoding", "gzip")

	rec, body := serveStatus(t, h, req)
	if rec.status != http.StatusOK {
		t.Fatalf("最终状态码应为 200，实际 %d", rec.status)
	}
	if rec.header.Get("Content-Encoding") != "gzip" {
		t.Fatal("1xx 之后的大响应仍应压缩")
	}
	if len(body) != 7*400 {
		t.Fatalf("正文长度 %d，want %d", len(body), 7*400)
	}
}

// 一次性写入超过阈值时直接进管道（不先整体拷进缓冲），行为必须仍然正确。
func TestGzipSingleLargeWrite(t *testing.T) {
	payload := strings.Repeat(`{"a":1}`, 200000) // ~1.4MB，远超 gzipMinBytes
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		n, err := w.Write([]byte(payload))
		if err != nil || n != len(payload) {
			t.Errorf("Write 返回 (%d,%v)，want (%d,nil)", n, err, len(payload))
		}
	})
	req := httptest.NewRequest(http.MethodGet, "/api/tasks", nil)
	req.Header.Set("Accept-Encoding", "gzip")

	rec, body := serveGzip(t, h, req)
	if rec.Header().Get("Content-Encoding") != "gzip" {
		t.Fatal("大响应应压缩")
	}
	if string(body) != payload {
		t.Fatalf("解压后正文被截断：%d / %d 字节", len(body), len(payload))
	}
}

// headerSpy 记录是否真的调用过 WriteHeader（ResponseRecorder.Code 默认就是 200，
// 单看它分不出「写了 200」和「什么都没写」）。
type headerSpy struct {
	*httptest.ResponseRecorder
	wroteHeader bool
}

func (s *headerSpy) WriteHeader(code int) {
	s.wroteHeader = true
	s.ResponseRecorder.WriteHeader(code)
}

// handler panic 时不能先落定一个 200 空响应——那会让客户端把失败当成功。
func TestGzipPanicDoesNotCommitStatus(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"partial":`) // 还没到阈值，仍在缓冲里
		panic("boom")
	})
	req := httptest.NewRequest(http.MethodGet, "/api/tasks", nil)
	req.Header.Set("Accept-Encoding", "gzip")

	spy := &headerSpy{ResponseRecorder: httptest.NewRecorder()}
	func() {
		defer func() {
			if p := recover(); p == nil {
				t.Fatal("panic 应继续向上传递，交由 net/http 处理")
			}
		}()
		gzipMiddleware(h).ServeHTTP(spy, req)
	}()
	if spy.wroteHeader {
		t.Fatalf("panic 路径不应写响应头，实际状态码 %d", spy.Code)
	}
	if spy.Body.Len() != 0 {
		t.Fatalf("panic 后不该写出正文，实际 %q", spy.Body.String())
	}
	if spy.Header().Get("Content-Encoding") != "" {
		t.Fatalf("panic 路径不该设置 Content-Encoding，实际 %q", spy.Header().Get("Content-Encoding"))
	}
}
