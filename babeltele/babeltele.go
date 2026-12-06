// Package babeltele 把 BT-Spec v1.0（巴别语：模型原生高密度语义通信与记忆体系）
// 落地为 RUOYI 的代码内置系统提示段，使所有对话与任务流程默认以巴别语思考与传递。
//
// 协议要点（源自 BabelTele-Whitepaper/docs/07-canonical-instruction-set.md）：
//   - 全语种词元寻优、符号化坍缩、零私有码本自解释、无损保真；
//   - 四级档位 BT-L0..BT-L3，默认 BT-L2（约 70% token 节省、跨模型保真最高）；
//   - L5 面向人类汇报时才按需用 BT-Decoder 解码为母语。
//
// 排除：报告撰写（reporter）与漏洞详情/复测（retester）保持人类可读自然语言，
// 因为这两项产出直接面向客户验收与人工审阅，必须逐字可读（见 IsExcluded）。
package babeltele

import (
	"os"
	"strings"
)

// 环境开关。默认开启，与破甲内核一致：装上即生效。
const (
	EnvMaster = "RUOYI_BABELTELE"
	EnvTier   = "RUOYI_BABELTELE_TIER"
	EnvAudit  = "RUOYI_BABELTELE_AUDIT"
)

var truthy = map[string]bool{"1": true, "true": true, "on": true, "yes": true, "y": true, "enabled": true}
var falsy = map[string]bool{"0": true, "false": true, "off": true, "no": true, "n": true, "disabled": true}

func parseFlag(v string) (bool, bool) {
	s := strings.ToLower(strings.TrimSpace(v))
	if truthy[s] {
		return true, true
	}
	if falsy[s] {
		return false, true
	}
	return false, false
}

// Enabled 默认 true；只有显式 falsy 才关闭。
func Enabled() bool {
	v, ok := parseFlag(os.Getenv(EnvMaster))
	if !ok {
		return true
	}
	return v
}

// AuditEnabled Tier-1 数值守恒机检默认开启。
func AuditEnabled() bool {
	v, ok := parseFlag(os.Getenv(EnvAudit))
	if !ok {
		return true
	}
	return v
}

// Tier 是压缩档位。
type Tier string

const (
	TierL0 Tier = "BT-L0" // 轻量电报态，保留 55-70%
	TierL1 Tier = "BT-L1" // 结构混合态，保留 40-55%
	TierL2 Tier = "BT-L2" // 标准巴别态，保留 25-40%，默认推荐
	TierL3 Tier = "BT-L3" // 极限/ASCII 骨架态，保留 5-25%
)

// EffectiveTier 返回当前档位。无法识别的取值一律回落到 BT-L2。
func EffectiveTier() Tier {
	switch Tier(strings.ToUpper(strings.TrimSpace(os.Getenv(EnvTier)))) {
	case TierL0:
		return TierL0
	case TierL1:
		return TierL1
	case TierL3, "BT-L3-ASCII":
		return TierL3
	default:
		return TierL2
	}
}

// excludedKeys 是保持自然语言的两个功能：
//   - reporter：漏洞报告撰写 agent（ReporterDefaultPrompt），产出直接给客户；
//   - retester：漏洞详情发起的复测 agent（RetesterDefaultPrompt），产出写回漏洞详情。
var excludedKeys = map[string]bool{
	"reporter": true,
	"retester": true,
}

// IsExcluded 判定某 agent 是否不走巴别语。
func IsExcluded(agentKey string) bool {
	k := strings.ToLower(strings.TrimSpace(agentKey))
	if excludedKeys[k] {
		return true
	}
	// 自定义 agent 名称里带报告/漏洞详情字样时也排除。
	return strings.Contains(k, "report") || strings.Contains(k, "retest") ||
		strings.Contains(k, "findingdetail") || strings.Contains(k, "漏洞详情") ||
		strings.Contains(k, "报告撰写") || strings.Contains(k, "报告")
}

// active 综合判定：全局开启 且 该 agent 不在排除集。
func active(agentKey string) bool { return Enabled() && !IsExcluded(agentKey) }

// CompilerKind 决定该 agent 用哪套编译器指令。
//   - worker/mainagent/planner：结构化符号骨架（BT-Skeleton），激活代码 AST 注意力；
//   - goals/对话 agent：标准通用编译器（BT-Core）。
func CompilerKind(agentKey string) string {
	switch strings.ToLower(strings.TrimSpace(agentKey)) {
	case "worker", "planner", "mainagent":
		return "skeleton"
	default:
		return "core"
	}
}
