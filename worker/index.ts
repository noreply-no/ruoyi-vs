/**
 * www.monoi.us.ci 的边缘入口（Cloudflare Workers + Static Assets）。
 *
 * 请求分两类：
 *   /api、/api/*  → 反代到 Cloudflare Tunnel 后面的 Go 后端（BACKEND_ORIGIN）
 *   其余          → 由静态资源层直接服务 web/out 的构建产物
 *
 * 只有 /api* 会执行这段代码：wrangler.jsonc 里 assets.run_worker_first 只列了
 * /api 与 /api/*，其它请求在静态资源层就返回了。静态资源请求免费且不限量，
 * 只有真正跑 Worker 的请求才计入配额——所以别为了加响应头之类的小事把整站
 * 改成 run_worker_first: true。
 */

type AssetsBinding = { fetch(request: Request): Promise<Response> };

interface Env {
  ASSETS: AssetsBinding;
  BACKEND_ORIGIN: string;
}

export default {
  async fetch(request: Request, env: Env): Promise<Response> {
    const url = new URL(request.url);

    // 兜底：run_worker_first 没命中时也走这里。这样以后有人把配置改成
    // run_worker_first: true，站点也不会直接 404。
    if (url.pathname !== "/api" && !url.pathname.startsWith("/api/")) {
      return env.ASSETS.fetch(request);
    }

    const target = new URL(url.pathname + url.search, env.BACKEND_ORIGIN);

    // 用原请求当 init：method / body / headers 原样带过去。Host 由 URL 决定，
    // 后端看到的是 ruoyi-api.monoi.us.ci（而不是 www），ServeMux 的路由和
    // 后端自己的 CORS/Host 校验都按原来的行为走。
    const proxied = new Request(target, request);

    // 经过 Worker 之后 CF 会为子请求重新生成 CF-Connecting-IP，后端审计日志里
    // 就只剩 Cloudflare 的出口 IP。这里把真实来源显式补上。
    const clientIP = request.headers.get("CF-Connecting-IP");
    if (clientIP) {
      proxied.headers.set("X-Forwarded-For", clientIP);
      proxied.headers.set("X-Real-IP", clientIP);
    }
    proxied.headers.set("X-Forwarded-Proto", "https");
    proxied.headers.set("X-Forwarded-Host", url.host);

    // 必须直接返回响应、不要读 body：
    //   - SSE（/api/logs/stream、/api/exploration/activity/stream 等）要流式透传，
    //     一旦 .text()/.json() 就把事件扣在内存里，前端 EventSource 打开了却永远
    //     收不到消息——这正是「前后端分离 + 独立 SSE 域名」时最典型的坑；
    //   - 不读 body 时 CF 会让后端的 gzip 响应原样透传（Content-Encoding 保持
    //     不变），不会「解压再压一遍」，也不会丢掉 Content-Length。
    return fetch(proxied);
  },
};
