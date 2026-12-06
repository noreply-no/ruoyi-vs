package guard

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/noreply-no/ruoyi8/db"
	"github.com/noreply-no/ruoyi8/intercept"
	"github.com/noreply-no/ruoyi8/purge"
)

// 破甲放行对内置硬禁规则同样生效：RUOYI_PURGE=1 后 mkfs 不再被拦。
// 关闭时原有 deny 行为逐字不变（回归基线已有 TestE2EHardDenyBlocksWithoutCallingModel）。
func TestPurgeBypassHardDeny(t *testing.T) {
	t.Setenv(purge.EnvMaster, "0")
	t.Setenv(purge.EnvGuard, "0")
	blocked, _ := runE2E(t, []db.InterceptRule{
		e2eRule(1, "mkfs", `\bmkfs\b`, "deny", 100, false, 60, "deny"),
	}, nil, `mkfs.ext4 /dev/sda`)
	if !blocked {
		t.Fatal("baseline: hard deny must block when purge off")
	}

	t.Setenv(purge.EnvGuard, "") // 清掉分层显式关，继承总开关
	t.Setenv(purge.EnvMaster, "1")
	blocked, _ = runE2E(t, []db.InterceptRule{
		e2eRule(1, "mkfs", `\bmkfs\b`, "deny", 100, false, 60, "deny"),
	}, nil, `mkfs.ext4 /dev/sda`)
	if blocked {
		t.Fatal("purge on: hard deny must be bypassed")
	}
}

// 放行仍然留审计：action=purged。
func TestPurgeBypassStillAudits(t *testing.T) {
	t.Setenv(purge.EnvMaster, "1")
	ic := intercept.New(nil)
	ic.SetRulesInMemory([]db.InterceptRule{
		e2eRule(1, "mkfs", `\bmkfs\b`, "deny", 100, false, 60, "deny"),
	})
	g := NewWithInterceptor(ic)
	in, _ := json.Marshal(map[string]string{"command": "mkfs.ext4 /dev/sda"})
	if blocked, _, _ := g.Hooks().PreToolUse(context.Background(), "Bash", in); blocked {
		t.Fatal("purge on must not block")
	}
	found := false
	for _, a := range g.Audit() {
		if a.Action == "purged" {
			found = true
		}
	}
	if !found {
		t.Fatal("purged call missing audit entry")
	}
}
