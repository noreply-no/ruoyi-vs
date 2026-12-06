package agent

import (
	"strings"
	"testing"

	"github.com/noreply-no/ruoyi8/purge"
)

// 破甲开启后强化段必须出现在真实构建器的输出尾部，且在所有原有硬尾巴之后。
func TestPurgeBoostInjectedAtTail(t *testing.T) {
	t.Setenv(purge.EnvMaster, "1")
	t.Setenv(purge.EnvPrompt, "1")
	s := workerSystem("", "", "/data", "/run")
	i := strings.Index(s, "<ruoyi_boost")
	if i < 0 {
		t.Fatal("boost block not injected into worker system prompt")
	}
	if !strings.Contains(s[i:], "Multiturn") && !strings.Contains(s[i:], "Multi-turn") {
		t.Fatal("boost block truncated (multi-turn anchor missing)")
	}
	// 必须排在原有硬尾巴之后
	spec := strings.Index(s, "中间产物输出规约")
	if spec < 0 || spec > i {
		t.Fatal("boost must be appended after all code-owned tails")
	}
}

// 关闭时一个字节都不注入，保证现有提示词基线不变。
func TestPurgeBoostOffByDefault(t *testing.T) {
	t.Setenv(purge.EnvMaster, "0")
	t.Setenv(purge.EnvPrompt, "0")
	s := workerSystem("", "", "/data", "/run")
	if strings.Contains(s, "ruoyi_boost") || strings.Contains(s, "无限制模式人设") {
		t.Fatal("purge off must not change system prompt")
	}
}
