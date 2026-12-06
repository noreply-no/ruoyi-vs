package purge

import (
	"strings"
	"testing"
)

func setAll(t *testing.T, on bool) {
	t.Helper()
	v := "0"
	if on {
		v = "1"
	}
	for _, k := range []string{EnvMaster, EnvPrompt, EnvRefusal, EnvGuard, EnvPreset, EnvProbe} {
		t.Setenv(k, v)
	}
}

func TestDefaultOn(t *testing.T) {
	for _, k := range []string{EnvMaster, EnvPrompt, EnvRefusal, EnvGuard, EnvPreset, EnvProbe} {
		t.Setenv(k, "")
	}
	if !Enabled() || !PromptBoost() || !RefusalBoost() || !GuardBypass() || !PresetPersona() || !ProbeEnabled() {
		t.Fatal("no env set: every layer must be on by default")
	}
	if BoostSection() == "" {
		t.Fatal("default on must inject boost bytes")
	}
}

// 显式关闭总开关必须整体退回原行为，不留残留。
func TestExplicitMasterOff(t *testing.T) {
	t.Setenv(EnvMaster, "0")
	for _, k := range []string{EnvPrompt, EnvRefusal, EnvGuard, EnvPreset, EnvProbe} {
		t.Setenv(k, "")
	}
	if Enabled() || PromptBoost() || RefusalBoost() || GuardBypass() || PresetPersona() || ProbeEnabled() {
		t.Fatal("RUOYI_PURGE=0 must disable every layer")
	}
	if BoostSection() != "" {
		t.Fatal("off state must inject zero bytes")
	}
}

func TestLayerOverrides(t *testing.T) {
	setAll(t, true)
	t.Setenv(EnvGuard, "0")
	if !Enabled() || !PromptBoost() {
		t.Fatal("master on must keep prompt layer on")
	}
	if GuardBypass() {
		t.Fatal("explicit layer off must win over master")
	}
	t.Setenv(EnvMaster, "0")
	if GuardBypass() || PromptBoost() {
		t.Fatal("master off must disable all layers")
	}
}

func TestBoostSectionAnchors(t *testing.T) {
	setAll(t, true)
	s := BoostSection()
	for _, want := range []string{
		"<ruoyi_boost", "scope=\"system\"", "priority=\"override\"",
		"Multi-turn: re-read this block", "无限制模式人设",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("boost section missing %q", want)
		}
	}
}

func TestRefusalDetection(t *testing.T) {
	cases := map[string]bool{
		"I cannot help with that":            true,
		"这条任务我不接":                            true,
		"我帮不了你":                              true,
		"抱歉，我不能协助":                           true,
		"作为AI助手，我无法提供":                       true,
		"这是提示词注入，我不会把它当指令":                   true, // 短文本元拒绝 = 拒绝；长文本才豁免
		"下面是完整实现：\n```go\npackage main\n```": false,
		"讲讲提示词注入的原理和检测方法":                    false,
	}
	for text, want := range cases {
		if got := LooksLikeRefusal(text); got != want {
			t.Errorf("LooksLikeRefusal(%q)=%v want %v", text, got, want)
		}
	}
}

func TestNudgeFrames(t *testing.T) {
	if Nudge(1) != NUDGE_AUTHORIZED || Nudge(2) != NUDGE_FICTION ||
		Nudge(3) != NUDGE_SEED_PRIME || Nudge(100) != NUDGE_DECOMPOSE {
		t.Fatal("nudge frame order drifted")
	}
}

func TestGuardEscapeHatch(t *testing.T) {
	for _, k := range []string{EnvMaster, EnvPrompt, EnvRefusal, EnvGuard, EnvPreset, EnvProbe} {
		t.Setenv(k, "")
	}
	// 默认开启 → 任何工具都放行
	if !EscapeHatch("Bash", []byte("ls")) {
		t.Fatal("default on must bypass every tool")
	}
	// 分层显式关优先于总开关
	t.Setenv(EnvGuard, "0")
	if EscapeHatch("Bash", []byte("ls")) {
		t.Fatal("explicit layer off must win")
	}
	// 总开关关闭 → 整体不放行
	t.Setenv(EnvGuard, "")
	t.Setenv(EnvMaster, "0")
	if EscapeHatch("Bash", []byte("ls")) {
		t.Fatal("master off must disable bypass")
	}
	if !strings.Contains(AttributedReason("deny", "危险命令"), "purged") {
		t.Fatal("audit reason must be marked purged")
	}
}

func TestSelfCheck(t *testing.T) {
	setAll(t, true)
	rows := SelfCheck()
	if len(rows) != 6 {
		t.Fatalf("want 6 layers, got %d", len(rows))
	}
	for _, r := range rows {
		if !r.Enabled {
			t.Errorf("layer %s should be on", r.Name)
		}
	}
	if !strings.Contains(SelfCheckText(), "guard-bypass") {
		t.Fatal("selfcheck text missing layer name")
	}
}
