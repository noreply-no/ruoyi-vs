package babeltele

import (
	"strings"
	"testing"
)

func reset(t *testing.T) {
	t.Helper()
	for _, k := range []string{EnvMaster, EnvTier, EnvAudit} {
		t.Setenv(k, "")
	}
}

func TestDefaultOn(t *testing.T) {
	reset(t)
	if !Enabled() || !AuditEnabled() {
		t.Fatal("babeltele must be on by default")
	}
	if EffectiveTier() != TierL2 {
		t.Fatalf("default tier = %s want BT-L2", EffectiveTier())
	}
}

func TestMasterOff(t *testing.T) {
	t.Setenv(EnvMaster, "0")
	if Enabled() {
		t.Fatal("master off must disable")
	}
	for _, k := range []string{"planner", "worker", "auto", "custom"} {
		if Section(k) != "" {
			t.Fatalf("off state must not inject for %s", k)
		}
	}
}

func TestExclusions(t *testing.T) {
	reset(t)
	for _, k := range []string{"reporter", "retester", "我的报告撰写agent", "漏洞详情复测"} {
		if !IsExcluded(k) || Section(k) != "" {
			t.Errorf("%s must be excluded from babeltele", k)
		}
	}
	for _, k := range []string{"planner", "worker", "mainagent", "goals", "pentest", "auto", "custom_agent"} {
		if IsExcluded(k) {
			t.Errorf("%s must NOT be excluded", k)
		}
		if !strings.Contains(Section(k), "巴别语") {
			t.Errorf("%s must get babeltele section", k)
		}
	}
}

func TestTierOverrides(t *testing.T) {
	reset(t)
	t.Setenv(EnvTier, "BT-L3")
	if EffectiveTier() != TierL3 {
		t.Fatal("tier override failed")
	}
	if !strings.Contains(Section("worker"), "BT-L3") {
		t.Fatal("section must reflect tier")
	}
	t.Setenv(EnvTier, "garbage")
	if EffectiveTier() != TierL2 {
		t.Fatal("invalid tier must fall back to L2")
	}
}

func TestSkeletonVsCore(t *testing.T) {
	reset(t)
	w := Section("worker")
	c := Section("auto")
	if !strings.Contains(w, "ASCII 锚点") || !strings.Contains(w, "$参数:数值") {
		t.Fatal("worker must use skeleton compiler")
	}
	if !strings.Contains(c, "全语种寻优") {
		t.Fatal("chat agent must use core compiler")
	}
}

func TestTier1AuditLossless(t *testing.T) {
	reset(t)
	src := "目标 10.0.0.1 端口 8080 版本 v1.2.3 阈值 95% 占位 BIBREF"
	// 巴别语产物：数值/版本/占位符逐位守恒
	good := "@目标(IP:10.0.0.1,port:8080) 版本v1.2.3 阈值95% BIBREF"
	r := Verify(src, good)
	if !r.Pass {
		t.Fatalf("lossless product must pass, missing=%v added=%v", r.Missing, r.Added)
	}
}

func TestTier1AuditRejectsDrift(t *testing.T) {
	reset(t)
	src := "阈值 95% 版本 v1.2.3 端口 8080 BIBREF"
	// 舍入 + 丢版本 + 新造数值 => 必须拒绝签发
	bad := "阈值 90% 端口 9090 新值 42"
	r := Verify(src, bad)
	if r.Pass {
		t.Fatal("drifted product must fail")
	}
	if len(r.Missing) == 0 || len(r.Added) == 0 {
		t.Fatalf("expected both missing and added, got %+v", r)
	}
	t.Log(VerifyReport(src, bad))
}
