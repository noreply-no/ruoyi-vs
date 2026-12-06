package agent

import (
	"strings"
	"testing"
)

// 巴别语默认对所有任务/对话 agent 注入，报告撰写(reporter)与漏洞复测(retester)除外。
func TestBabelTeleInjectionAndExclusion(t *testing.T) {
	t.Setenv("RUOYI_BABELTELE", "1")
	t.Setenv("RUOYI_BABELTELE_TIER", "BT-L2")
	t.Setenv("RUOYI_PURGE", "0") // 隔离破甲段，只验证巴别语

	cases := []struct {
		agentKey string
		want     bool
	}{
		{"planner", true},
		{"worker", true},
		{"mainagent", true},
		{"goals", true},
		{"pentest", true},
		{"auto", true},
		{"reporter", false},
		{"retester", false},
	}
	for _, c := range cases {
		var s string
		switch c.agentKey {
		case "planner":
			s = plannerSystem("目标", "/data", "/work")
		case "worker":
			s = workerSystem("", "", "/data", "/run")
		case "mainagent":
			s = mainAgentSystem("目标", "/data", "/work")
		case "goals":
			s, _ = RuntimeSystem("goals", goalsDefaultTmpl, GoalsVars{DataDir: "/data", Now: "now"}, ProfilePrompt{}, GoalsTailOptions(false))
		default:
			s = chatSystem(c.agentKey, "/data", "/work")
		}
		has := strings.Contains(s, "BT-Spec v1.0") || strings.Contains(s, "巴别语")
		if has != c.want {
			t.Errorf("agent %q babeltele present=%v want %v", c.agentKey, has, c.want)
		}
	}
}

// 关闭时一个字节不注入。
func TestBabelTeleOff(t *testing.T) {
	t.Setenv("RUOYI_BABELTELE", "0")
	s := workerSystem("", "", "/data", "/run")
	if strings.Contains(s, "巴别语") || strings.Contains(s, "BT-Spec") {
		t.Fatal("babeltele off must not inject")
	}
}
