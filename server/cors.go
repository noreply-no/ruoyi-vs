package server

import (
	"net/http"
	"os"
	"strings"
)

// corsAllowedOrigins 解析 RUOYI_ALLOWED_ORIGINS：逗号分隔的完整来源
// （形如 https://ruoyi-frontend.pages.dev）。未设置时返回 nil，
// 表示只允许同源访问——保持 securityHeaders 里「不放行任意跨域读取」的默认姿态。
func corsAllowedOrigins() map[string]bool {
	raw := strings.TrimSpace(os.Getenv("RUOYI_ALLOWED_ORIGINS"))
	if raw == "" {
		return nil
	}
	out := make(map[string]bool, 4)
	for _, part := range strings.Split(raw, ",") {
		o := strings.TrimRight(strings.TrimSpace(part), "/")
		if o != "" {
			out[strings.ToLower(o)] = true
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// corsMiddleware 在「前端与 API 不同源」的分离部署下按白名单回显 Origin。
//
// 设计取舍：只有命中 RUOYI_ALLOWED_ORIGINS 的来源才会拿到 CORS 头，
// 未命中时不加任何头，浏览器照旧阻止跨域读取——因此不会退化成
// Access-Control-Allow-Origin: * 那种「任意站点都能读接口」的放行。
//
// OPTIONS 预检必须在这里短路：requireAuth 会先对 /api/* 校验 JWT，
// 预检请求不携带 Authorization，一旦进到鉴权链路就会 401，
// 浏览器随即判定预检失败、真正的业务请求根本发不出去。
func corsMiddleware(next http.Handler) http.Handler {
	allowed := corsAllowedOrigins()
	if allowed == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := strings.TrimRight(strings.TrimSpace(r.Header.Get("Origin")), "/")
		if origin == "" || !allowed[strings.ToLower(origin)] {
			next.ServeHTTP(w, r)
			return
		}
		h := w.Header()
		h.Set("Access-Control-Allow-Origin", origin)
		h.Add("Vary", "Origin")
		if r.Method == http.MethodOptions {
			h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			reqHeaders := strings.TrimSpace(r.Header.Get("Access-Control-Request-Headers"))
			if reqHeaders == "" {
				// 前端实际用到：Bearer 令牌、JSON 体、首次初始化的 setup token。
				reqHeaders = "Authorization, Content-Type, X-Setup-Token"
			}
			h.Set("Access-Control-Allow-Headers", reqHeaders)
			h.Set("Access-Control-Max-Age", "86400")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		// 文件下载/导出走 Blob 时需要读到这两个头才能拿到文件名与大小。
		h.Set("Access-Control-Expose-Headers", "Content-Disposition, Content-Length")
		next.ServeHTTP(w, r)
	})
}
