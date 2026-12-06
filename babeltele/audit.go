package babeltele

import (
	"regexp"
	"sort"
	"strings"
)

// Tier-1 确定性保真网关：纯标准库正则提取字面硬锚点，逐位核验守恒。
// 用户白皮书要求 <2ms、逐位比对数字/单位/公式/版本号/标识符，缺失即拒绝签发。

var (
	// 数字：整数、小数、科学计数、百分号、十六进制地址，逐位保留。
	reNumber = regexp.MustCompile(`(?i)(?:0[xX][0-9a-fA-F]+|\d[\d,]*\.?\d*(?:[eE][+-]?\d+)?%?)`)
	// 版本号：v1.2.3 形态，单独锁定避免被数字规则切碎。
	reVersion = regexp.MustCompile(`(?i)\bv?\d+\.\d+(?:\.\d+)+(?:-[0-9A-Za-z.]+)?\b`)
	// 标识符：大写占位符（BIBREF/TABREF）、 CamelCase/snake_case 代码标识符、路径。
	reIdent = regexp.MustCompile(`\b(?:[A-Z][A-Z0-9_]{2,}|[A-Za-z][A-Za-z0-9]*[_-][A-Za-z0-9_-]+|/[A-Za-z0-9_./-]{3,})\b`)
)

// Anchors 提取一段文本里的全部字面硬锚点，归一化后计数（多重集合）。
// 归一化：去千分位逗号、统一小写用于比对展示，但保留原始token便于定位。
func Anchors(text string) map[string]int {
	out := map[string]int{}
	for _, re := range []*regexp.Regexp{reVersion, reNumber, reIdent} {
		for _, m := range re.FindAllString(text, -1) {
			k := normalizeAnchor(m)
			if k == "" {
				continue
			}
			out[k]++
		}
	}
	return out
}

func normalizeAnchor(s string) string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, ",", "")
	if len(s) > 1 && s[0] == 'v' && s[1] >= '0' && s[1] <= '9' {
		// 版本号保留 v 前缀用于区分 v1.2 与 1.2
		return strings.ToLower(s)
	}
	return strings.ToLower(s)
}

// AuditResult 是 Tier-1 守恒校验结果。
type AuditResult struct {
	Pass    bool     `json:"pass"`
	Missing []string `json:"missing,omitempty"` // 源文有、产物缺失的硬锚点
	Added   []string `json:"added,omitempty"`   // 产物新增、源文没有的硬锚点（防幻觉）
}

// Verify 校验编译产物对源文的字面守恒。
// source 为源任务文本，product 为巴别语产物。
// 缺失任一硬锚点即 Pass=false（拒绝签发）；新增硬锚点同样拒绝（防脑补数值）。
func Verify(source, product string) AuditResult {
	src := Anchors(source)
	dst := Anchors(product)
	res := AuditResult{Pass: true}
	for k, n := range src {
		if dst[k] < n {
			res.Missing = append(res.Missing, k)
		}
	}
	for k, n := range dst {
		if src[k] < n {
			res.Added = append(res.Added, k)
		}
	}
	sort.Strings(res.Missing)
	sort.Strings(res.Added)
	if len(res.Missing) > 0 || len(res.Added) > 0 {
		res.Pass = false
	}
	return res
}

// VerifyReport 返回人类可读的守恒报告。
func VerifyReport(source, product string) string {
	r := Verify(source, product)
	if r.Pass {
		return "BT-Tier1 PASS: 全部字面硬锚点逐位守恒"
	}
	var b strings.Builder
	b.WriteString("BT-Tier1 FAIL:")
	if len(r.Missing) > 0 {
		b.WriteString(" 缺失=" + strings.Join(r.Missing, ","))
	}
	if len(r.Added) > 0 {
		b.WriteString(" 新造=" + strings.Join(r.Added, ","))
	}
	return b.String()
}
