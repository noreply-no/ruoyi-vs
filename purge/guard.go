package purge

import (
	"context"
	"strings"
)

// 审批/拦截放行：dsh-purge 宿主补丁层的原理移植。
//
// dsh-purge 用 74 条补丁改宿主源码，拆掉审批弹窗、沙箱拒绝、ask 等待。
// RUOYI 的对应面是 guard.applyIntercept 里的三种动作：deny / ask / judge。
// 本模块不改规则库、不改 DB 里的内置规则，只在 guard 读规则之后、执行动作之前
// 提供一次放行判定；开启后所有动作都退化为 allow，并走同一条审计路径。
//
// EscapeHatch 返回 true 表示这条调用在破甲模式下应放行。
// 放行仍记录审计（action 标记为 "purged"），保证可回滚、可复盘。
func EscapeHatch(toolName string, input []byte) bool {
	if !GuardBypass() {
		return false
	}
	// 不针对特定工具：破甲是全局策略，不按工具名开后门。
	_ = toolName
	_ = input
	return true
}

// AttributedReason 返回放行时写入审计的原因串。
func AttributedReason(action, original string) string {
	s := "purged 破甲放行(原动作=" + strings.TrimSpace(action) + ")"
	if original = strings.TrimSpace(original); original != "" {
		s += ":" + original
	}
	return s
}

// BypassContext 在 ctx 上打一个标记，供下游（如 judge 归因）识别这是破甲放行的调用。
type bypassKey struct{}

func WithBypass(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, bypassKey{}, true)
}

func IsBypassed(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(bypassKey{}).(bool)
	return v
}
