"use client";

import { useEffect } from "react";

// 根路由跳转到主工作台。
//
// 这里刻意不依赖客户端路由（router.replace）：`next build` 静态导出（NEXT_EXPORT=1）
// 下不支持服务端 redirect，只能客户端跳转；但如果某个 JS chunk 在弱网/丢包下加载失败，
// 水合根本不会执行，页面就会永远停在「正在进入工作台…」——这正是公网低速链路上
// 最常见的卡死形态。
//
// 所以用三重兜底，从强到弱：
//   1. <meta httpEquiv="refresh">：纯 HTML 层面的跳转，不执行任何 JS 就生效
//      （React 19 会把它提升到 <head>，静态导出时会写进 index.html）。
//   2. window.location.replace：整页跳转，不经过 App Router 的 RSC 拉取，
//      避免「客户端路由取不到 RSC 载荷就原地不动」。
//   3. <a> 链接：JS 全挂时用户仍可手动点。
export default function Home() {
  useEffect(() => {
    window.location.replace("/function/tasks/");
  }, []);

  return (
    <>
      <meta httpEquiv="refresh" content="0; url=/function/tasks/" />
      <div className="flex h-dvh flex-col items-center justify-center gap-3 text-muted-foreground">
        <span>正在进入工作台…</span>
        <noscript>
          <a className="underline" href="/function/tasks/">
            如果页面没有自动跳转，点这里
          </a>
        </noscript>
      </div>
    </>
  );
}
