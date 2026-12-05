package server

import (
	"compress/gzip"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// gzipMinBytes 是启用压缩的最小响应体。gzip 头 10 字节 + 尾 8 字节，加上 deflate
// 的块开销约 20~30 字节：比这更小的响应压完反而更大，还白花一次 CPU。健康检查、
// {"ok":true} 这类响应全部落在这条线以下。
const gzipMinBytes = 1024

// gzipWriterPool 复用 gzip.Writer。每条请求新建一个会带上 ~256KB 的窗口状态，
// 列表接口每秒几百次请求时这是纯浪费。
var gzipWriterPool = sync.Pool{
	New: func() any {
		// BestSpeed：JSON 在最快档位已经能压到 ~4%，而 CPU 只有默认档的一半左右。
		// 这个服务压的是大量小 JSON，延迟比最后那几个百分点的压缩率更值钱。
		w, err := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
		if err != nil {
			panic(err) // 常量档位，不会失败
		}
		return w
	},
}

// compressibleContentType 判断该类型是否值得压缩。
//
// 关键排除项：
//   - text/event-stream：SSE 必须逐条 flush，压缩缓冲会把消息扣在 gzip 里；
//   - 图片/视频/音频/字体/zip/pdf：本身已压缩，再压只是白烧 CPU。
func compressibleContentType(ct string) bool {
	if ct == "" {
		return false
	}
	ct = strings.ToLower(ct)
	if i := strings.IndexByte(ct, ';'); i >= 0 {
		ct = strings.TrimSpace(ct[:i])
	}
	if ct == "text/event-stream" {
		return false
	}
	switch ct {
	case "application/json", "application/manifest+json", "application/ld+json",
		"application/javascript", "application/x-javascript",
		"application/xml", "application/xhtml+xml", "image/svg+xml":
		return true
	}
	return strings.HasPrefix(ct, "text/")
}

// acceptsGzip 解析 Accept-Encoding，返回客户端是否接受 gzip。
// 显式的 q=0 视为拒绝（"gzip;q=0" 是客户端明确说「别给我 gzip」）。
func acceptsGzip(header string) bool {
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name, params, _ := strings.Cut(part, ";")
		if !strings.EqualFold(strings.TrimSpace(name), "gzip") {
			continue
		}
		return !qIsZero(params)
	}
	return false
}

// qIsZero 报告参数串里是否写了 q=0（含 0.0 / 0.000）。
func qIsZero(params string) bool {
	for _, p := range strings.Split(params, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(p), "=")
		if !ok || !strings.EqualFold(strings.TrimSpace(k), "q") {
			continue
		}
		q, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		return err == nil && q <= 0
	}
	return false
}

// gzipMiddleware 对可压缩响应做 gzip。
//
// 为什么自己做而不是用第三方：这里只需要「JSON + 静态资源」两类，且必须精确
// 跳过 SSE 与二进制；通用中间件多半会按扩展名/路径猜，猜错就是流式接口卡死。
func gzipMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !shouldTryGzip(r) {
			next.ServeHTTP(w, r)
			return
		}
		gw := &gzipResponseWriter{ResponseWriter: w}
		defer func() {
			// handler panic 时不要落定响应头：net/http 会把连接断掉，客户端
			// 看到的是失败；若我们先写一个 200 空响应，反而变成「成功但没有内容」。
			// 重新 panic 让上层（net/http）按原样处理。
			if p := recover(); p != nil {
				panic(p)
			}
			gw.Close()
		}()
		next.ServeHTTP(gw, r)
	})
}

func shouldTryGzip(r *http.Request) bool {
	if r.Method == http.MethodHead {
		return false // 无实体，压了也没意义
	}
	if r.Header.Get("Range") != "" {
		return false // 分段请求必须逐字节精确，不能改内容编码
	}
	return acceptsGzip(r.Header.Get("Accept-Encoding"))
}

// gzipResponseWriter 延迟决定是否压缩：Content-Type 要到 WriteHeader 才确定，
// 而响应体是否够大要到第一次 Write 才知道。因此先缓冲到阈值，再落定。
type gzipResponseWriter struct {
	http.ResponseWriter

	gz         *gzip.Writer
	buf        []byte
	status     int
	statusSet  bool
	headerSent bool
	decided    bool
	useGzip    bool
}

func (w *gzipResponseWriter) WriteHeader(code int) {
	if code >= 100 && code < 200 {
		// 1xx（100 Continue / 103 Early Hints）是中间响应，真正的状态行还在后面，
		// 不能占用 statusSet，也不能在这里落定编码。
		w.ResponseWriter.WriteHeader(code)
		return
	}
	if w.statusSet {
		return // net/http 也是「第一次为准」
	}
	w.statusSet = true
	w.status = code
	// 无实体的状态码直接落定，别让调用方等缓冲区。
	if code == http.StatusNoContent || code == http.StatusNotModified {
		w.decide(false)
	}
}

func (w *gzipResponseWriter) Write(p []byte) (int, error) {
	if !w.decided {
		if len(w.buf)+len(p) < gzipMinBytes {
			w.buf = append(w.buf, p...)
			return len(p), nil
		}
		// 够大了：先把已缓冲的部分按「压」的决定发出去，p 直接写进管道，
		// 免得把整个大响应体先拷一份进内存。
		w.decide(true)
		return w.writeBody(p)
	}
	return w.writeBody(p)
}

func (w *gzipResponseWriter) writeBody(p []byte) (int, error) {
	if w.useGzip {
		return w.gz.Write(p)
	}
	return w.ResponseWriter.Write(p)
}

// decide 落定「压/不压」，写出响应头，并把缓冲区的内容按决定发出。
func (w *gzipResponseWriter) decide(wantGzip bool) {
	if w.decided {
		return
	}
	w.decided = true
	h := w.Header()
	compressible := compressibleContentType(h.Get("Content-Type"))
	if compressible {
		// 无论压不压都要声明 Vary：否则中间缓存可能把未压缩的版本回给
		// 支持 gzip 的客户端（反之亦然）。
		h.Add("Vary", "Accept-Encoding")
	}
	if wantGzip && compressible && h.Get("Content-Encoding") == "" {
		w.useGzip = true
		h.Del("Content-Length")
		h.Del("Accept-Ranges") // 压缩后字节区间不再对应原始资源
		h.Set("Content-Encoding", "gzip")
		w.gz = gzipWriterPool.Get().(*gzip.Writer)
		w.gz.Reset(w.ResponseWriter)
	}
	w.sendHeader()
	if len(w.buf) > 0 {
		_, _ = w.writeBody(w.buf)
		w.buf = nil
	}
}

func (w *gzipResponseWriter) sendHeader() {
	if w.headerSent {
		return
	}
	w.headerSent = true
	if !w.statusSet {
		w.status = http.StatusOK
	}
	w.ResponseWriter.WriteHeader(w.status)
}

// Close 收尾：没落定的（小响应）按不压发出，压过的把 gzip 尾巴写出去并归还 writer。
func (w *gzipResponseWriter) Close() {
	if !w.decided {
		w.decide(false)
	}
	if w.useGzip {
		_ = w.gz.Close()
		w.gz.Reset(io.Discard)
		gzipWriterPool.Put(w.gz)
		w.gz = nil
		w.useGzip = false
	}
}

// Flush 供 SSE / 日志流使用：一旦有人要求 flush 就立刻放弃压缩（否则消息会被
// gzip 缓冲扣住，前端看到的是一条条延迟到达甚至永远不到）。
func (w *gzipResponseWriter) Flush() {
	if !w.decided {
		w.decide(false)
	}
	if w.useGzip {
		_ = w.gz.Flush()
	}
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap 让 http.ResponseController 能穿透到真实 ResponseWriter。
func (w *gzipResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
