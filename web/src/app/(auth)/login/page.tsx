"use client";

import { useEffect, useRef, useState } from "react";

import { useRouter } from "next/navigation";

import { AlertTriangle, ShieldHalf } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogClose, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { api } from "@/lib/api";
import { auth } from "@/lib/auth";

// 认证页防指纹约定（公网部署场景）：
//   1. 文案与结构不出现产品名、不引用 /logo.png（图片哈希最容易被测绘）；
//      顶部几何标记是内联 SVG，随主题变化、无独立资源。
//   2. v0.4.43 视觉升级：双层动画光晕背景 + 玻璃拟态卡片 + 入场动画 +
//      微交互（输入聚焦光晕、按钮渐变），全部纯 CSS 不引入外部资源。
export default function LoginPage() {
  const router = useRouter();
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);
  const [checking, setChecking] = useState(true);
  const [agreed, setAgreed] = useState(false);
  const [termsOpen, setTermsOpen] = useState(false);
  const [readToEnd, setReadToEnd] = useState(false);
  const [focused, setFocused] = useState(false);
  const termsBodyRef = useRef<HTMLDivElement>(null);

  function handleTermsScroll() {
    const el = termsBodyRef.current;
    if (!el) return;
    if (el.scrollTop + el.clientHeight >= el.scrollHeight - 8) setReadToEnd(true);
  }

  useEffect(() => {
    if (!termsOpen) return;
    setReadToEnd(false);
    const el = termsBodyRef.current;
    if (el && el.scrollHeight <= el.clientHeight + 8) setReadToEnd(true);
  }, [termsOpen]);

  useEffect(() => {
    const token = auth.getToken();
    if (token) {
      auth.setToken(token);
      window.location.replace("/function/tasks");
      return;
    }
    api
      .authStatus()
      .then(({ initialized }) => {
        if (!initialized) router.replace("/setup");
      })
      .catch(() => setError("无法连接到后端服务"))
      .finally(() => setChecking(false));
  }, [router]);

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (!agreed) {
      setError("请先阅读并同意《安全与合规声明》");
      return;
    }
    setLoading(true);
    setError("");
    try {
      // 服务端契约：/api/auth/login 只接受固定用户名（RUOYI/NET_A1，见 server/auth.go），
      // 页面不再渲染用户名字段。该字面量仍会出现在导出的公开 JS 里——静态导出无法隐藏。
      const { token } = await api.login("RUOYI", password);
      auth.setToken(token);
      window.location.replace("/function/tasks");
    } catch (e) {
      const err = e as Error & { status?: number };
      if (!err.status) {
        setError("无法连接到后端服务，请确认服务已启动");
      } else if (err.status === 429) {
        setError(err.message || "尝试过于频繁，账号已临时锁定，请稍后再试");
      } else if (err.status === 403 && err.message.includes("未初始化")) {
        setError("密码尚未初始化，请先完成首次设置");
      } else if (err.status === 401) {
        setError("用户名或密码错误");
      } else {
        setError(err.message || "登录失败，请稍后再试");
      }
    } finally {
      setLoading(false);
    }
  }

  if (checking) {
    return (
      <div role="status" className="flex min-h-dvh items-center justify-center" style={{ background: "#c9d4b8" }}>
        <div className="flex items-center gap-3 text-[#1f7a8c]">
          <ShieldHalf className="size-5 animate-pulse" />
          正在检查登录状态…
        </div>
      </div>
    );
  }

  const FEATURES = ["SpringBoot", "Mybatis", "Shiro", "Thymeleaf", "Bootstrap"];
  const S: Record<string, React.CSSProperties> = {
    wrap: {
      position: "relative", minHeight: "100vh", width: "100%", overflow: "hidden",
      background: "#c9d4b8 url(/login-background.jpg) center center / cover no-repeat",
      fontFamily: '"Helvetica Neue",Helvetica,Arial,"Microsoft YaHei",sans-serif',
    },
    panel: { width: "1000px", maxWidth: "94%", margin: "0 auto", display: "flex", alignItems: "center", minHeight: "100vh" },
    left: { width: "58%", textAlign: "center", padding: "0 20px", color: "#1f7a8c" },
    logo: { display: "flex", alignItems: "center", justifyContent: "center", gap: 6, fontSize: 26, fontWeight: 600, marginBottom: 24 },
    logoImg: { maxWidth: 180, maxHeight: 70 },
    welcome: { fontSize: 20, fontWeight: 400, color: "#fff", textShadow: "0 1px 3px rgba(0,0,0,.3)" },
    list: { listStyle: "none", padding: 0, margin: "18px 0 0", display: "inline-block", textAlign: "left" },
    li: { fontSize: 14, lineHeight: 2, color: "#eef4f8", textShadow: "0 1px 2px rgba(0,0,0,.2)" },
    arrow: { color: "#1ab394", marginRight: 8 },
    right: { width: "42%", padding: "0 10px", alignSelf: "center" },
    form: {
      display: "block", width: "100%", height: "auto", alignSelf: "center", boxSizing: "border-box",
      background: "rgba(255,255,255,.30)", padding: "22px 26px", borderRadius: 4,
      border: "1px solid rgba(255,255,255,.55)", boxShadow: "0 8px 30px rgba(0,0,0,.12)",
    },
    h4: { fontSize: 16, color: "#333", margin: "0 0 4px" },
    sub: { fontSize: 12, color: "#666", margin: "0 0 18px" },
    field: { position: "relative", marginBottom: 14 },
    input: {
      display: "block", width: "100%", height: 36, boxSizing: "border-box",
      padding: "6px 34px 6px 10px", fontSize: 14, color: "#333",
      background: "#fff", border: "1px solid #ccc", borderRadius: 4, outline: "none",
    },
    ico: {
      position: "absolute", right: 10, top: "50%", transform: "translateY(-50%)",
      display: "inline-flex", width: 16, height: 16, color: "#888", pointerEvents: "none",
    },
    agree: { display: "flex", alignItems: "center", gap: 6, margin: "4px 0 14px", fontSize: 12, color: "#444" },
    link: { color: "#1ab394", cursor: "pointer", textDecoration: "underline" },
    err: { color: "#c00", fontSize: 12, margin: "0 0 10px" },
    submit: {
      display: "block", width: "100%", height: 38, border: 0, borderRadius: 4,
      background: "#1ab394", color: "#fff", fontSize: 15, cursor: "pointer",
    },
    footer: { position: "absolute", bottom: 16, width: "100%", textAlign: "center", fontSize: 12, color: "#666" },
  };

  return (
    <div className="signin" style={S.wrap}>
      <div className="signinpanel" style={S.panel}>
        <div style={{ display: "flex", width: "100%" }}>
          <div style={S.left}>
            <div style={S.logo}>
              <img alt="若依" src="/ruoyi.png" style={S.logoImg} />
            </div>
            <h4 style={S.welcome}>欢迎使用 <strong>若依 后台管理系统</strong></h4>
            <ul style={S.list}>
              {FEATURES.map((f) => (
                <li key={f} style={S.li}><span style={S.arrow}>&#9654;</span>{f}</li>
              ))}
            </ul>
          </div>
          <div style={S.right}>
            <form onSubmit={handleSubmit} autoComplete="off" style={S.form}>
              <h4 style={S.h4}>登录：</h4>
              <p style={S.sub}>你若不离不弃，我必生死相依</p>
              <div style={S.field}>
                <input type="password" placeholder="密码" value={password}
                  onChange={(e) => setPassword(e.target.value)} autoFocus
                  autoComplete="current-password" aria-label="密码" style={S.input} />
                <span style={S.ico} aria-hidden>&#128274;</span>
              </div>
              <div style={S.agree}>
                <Checkbox id="agree-terms" checked={agreed}
                  onCheckedChange={(v) => setAgreed(v === true)} />
                <label htmlFor="agree-terms">
                  我已阅读并同意<span style={S.link} onClick={() => setTermsOpen(true)}>《安全与合规声明》</span>
                </label>
              </div>
              {error && <p style={S.err}>{error}</p>}
              <button type="submit" disabled={loading || !password || !agreed}
                style={{ ...S.submit, opacity: loading || !password || !agreed ? 0.7 : 1 }}>
                {loading ? "正在验证登录，请稍候…" : "登 录"}
              </button>
            </form>
          </div>
        </div>
        <div style={S.footer}>Copyright &copy; 2018-2026 ruoyi.vip All Rights Reserved.</div>
      </div>

      <Dialog open={termsOpen} onOpenChange={setTermsOpen}>
        <DialogContent className="gap-0 p-0 sm:max-w-xl">
          <DialogHeader className="flex-row items-center gap-3 border-b px-6 py-4">
            <div className="flex size-10 shrink-0 items-center justify-center rounded-lg bg-destructive/10 text-destructive">
              <AlertTriangle className="size-5" />
            </div>
            <DialogTitle className="text-base">安全与合规声明</DialogTitle>
          </DialogHeader>
          <div ref={termsBodyRef} onScroll={handleTermsScroll}
            className="max-h-[55vh] space-y-4 overflow-y-auto px-6 py-5 text-muted-foreground text-sm leading-relaxed">
            <p>本系统仅供授权人员在合法授权范围内开展安全评估工作。登录即表示您确认已理解并接受以下约束：</p>
            <ul className="ml-5 list-disc space-y-2">
              <li>仅可对<strong>已获得明确书面授权</strong>的目标开展测试；对任何未授权系统发起扫描、探测或利用均属违规乃至违法行为；</li>
              <li>本系统具备在服务器上执行命令的能力——请妥善保管访问凭据，凭据泄露等同于服务器控制权泄露；</li>
              <li>系统内置拦截与审批机制用于降低误操作风险，但不构成对使用合法性的担保；使用产生的全部法律责任由使用者自行承担；</li>
              <li>严禁利用本系统从事任何违反所在国家或地区法律法规的活动。</li>
            </ul>
          </div>
          <DialogFooter className="mx-0 mb-0 flex-col items-stretch gap-2 rounded-b-xl px-6 sm:flex-row sm:items-center sm:justify-between">
            <p className="text-muted-foreground text-xs">
              {readToEnd ? "您已浏览全部条款" : "请将条款滚动至底部后再确认"}
            </p>
            <DialogClose asChild>
              <Button type="button" disabled={!readToEnd}
                onClick={() => { setAgreed(true); setError(""); }}>
                我已阅读并同意
              </Button>
            </DialogClose>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
