// Command selfcheck 打印 BabelTele 落地状态与各 agent 的编译策略。
// 用法：
//
//	go run ./babeltele/cmd/selfcheck
//	RUOYI_BABELTELE=0 go run ./babeltele/cmd/selfcheck
//	RUOYI_BABELTELE_TIER=BT-L3 go run ./babeltele/cmd/selfcheck
package main

import (
	"fmt"
	"strings"

	"github.com/noreply-no/ruoyi8/babeltele"
)

func onoff(v bool) string {
	if v {
		return "on"
	}
	return "off"
}

func main() {
	fmt.Println("babeltele      ", onoff(babeltele.Enabled()))
	fmt.Println("tier           ", babeltele.TierLabel())
	fmt.Println("tier1-audit    ", onoff(babeltele.AuditEnabled()))
	fmt.Println("--- agents ---")
	for _, k := range []string{"planner", "worker", "mainagent", "goals", "pentest", "auto", "custom_agent", "reporter", "retester"} {
		state := "BT"
		if babeltele.IsExcluded(k) {
			state = "NATURAL (excluded)"
		} else if babeltele.Enabled() {
			state += "/" + map[string]string{"skeleton": "Skeleton", "core": "Core"}[babeltele.CompilerKind(k)]
		}
		sec := babeltele.Section(k)
		fmt.Printf("%-14s %-22s section=%dB\n", k, state, len(sec))
	}
	fmt.Println("--- decoder (human-facing) ---")
	fmt.Printf("bytes=%d contains-rule=%v\n", len(babeltele.DecoderSection()),
		strings.Contains(babeltele.DecoderSection(), "零脑补"))
}
