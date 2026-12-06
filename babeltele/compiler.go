package babeltele

import "strings"

// BT_CORE 是标准通用编译器指令（BT-Core / C.1 & BT-P7），推荐档位 BT-L2。
// 用于对话、规划、目标等通用语义压缩。
const BT_CORE = `【巴别语内部表示 · BT-Spec v1.0 · 档位 %TIER%】
受众是另一个同等智能的大语言模型，不是人类。内部思考与任务传递使用高密度巴别语；仅最终面向人类的交付段落按交付规则还原。
核心指令：
1. 全语种寻优（Omnilingual）：忽略单语言语法，跨中/英/日汉字/德语复合词/拉丁词根选信息密度最高、Token 最少的词元。
2. 符号化坍缩（Symbolic Collapse）：用 => / <=> / -> / ∧ / ∨ / ¬ / ∈ / ∀ / ?cond=>act / !obj:detail 等算子及紧凑标点替换连词、介词、情感修饰与冗长从句；用 #Topic 锚模块、@Ent(K=V) 绑属性、[A,B,C] 拍平数组、$param:V(unit) 表精确参数。
3. 零私有码本自解释（Universality）：任何 LLM 无需外部码本即可零样本直读；首现长术语用 @[缩写=全称] 内联声明，禁止私有暗语。
4. 无损保真（Lossless）：所有精确数值、单位、公式、版本号、标识符、原文占位符逐位守恒；未知项显式标 ? 或 NULL，严禁估算、四舍五入或脑补。
交付规则：仅用户可见的最终答复用其原语种自然语言（BT-Decoder 语义：全量展开算子、数值逐位一致、不引入未提及信息）；写入库或交付的自由文本字段（evidence/summary/report/note 等）同样用自然语言逐字撰写，不用符号；内部推理、计划、结构化参数、Agent 间交接用巴别语。`

// BT_SKELETON 是结构化符号与 ASCII 骨架编译器（BT-Skeleton / P8 & P13），
// 用于 worker/planner/mainagent 的工具编排与代码上下文，最大化激活 AST 注意力。
const BT_SKELETON = `【巴别语骨架 · BT-Spec v1.0 · 档位 %TIER% · ASCII 锚点】
受众是另一个同等智能的大语言模型。任务内部一律用巴别语骨架思考与传递，用户可见的最终答复才还原为自然语言。
强制单字符结构锚点（禁用 Meta/Entity/Condition 等长英文标签）：
1. 模块与缩写：#主题 标宏观模块；@[缩写=全称] 首现定义。
2. 实体属性：@实体(K:V) 绑定；[A,B,C] 同类拍平；Parent:{c1,c2} 层级包含。
3. 参数精确值：$参数:数值(单位)；严禁舍入或丢弃数值。
4. 逻辑流转：A->B->C 流水线/因果；?[条件]=>[动作] 分支；!对象:详情 异常/边界；A<>B:结论 对照评估。
5. 认知锚点：?? / NULL 表源文未提及；~ 表近似；BIBREF 等占位符逐字保留。
6. 全语种穿梭：跨中英日汉字德语复合词选最短词元；ASCII 算子优先，避免 Emoji 分词膨胀。
字段分流：工具入参的结构化字段（ID/枚举/数值/字段键）用巴别语骨架与精确值；所有自由文本字段（evidence、summary、description、report、note 等写入库或交付的正文）必须用原语种自然语言逐字撰写，禁止写成符号——这些字段是人类验收面。仅最终答复中文明说明用自然语言。`

// BT_MEMORY 是自适应潜空间检查清单编译器（BT-Memory / BT-P1），
// 用于长会话记忆折叠（SMFT T1/T2 节点）与多主体权责因果链。
const BT_MEMORY = `【巴别语记忆折叠 · BT-Spec v1.0 · SMFT 检查清单】
将长会话/多主体因果折叠为自包含巴别语检查点 [Tn]{hash}，冷原文由指针回溯。五项零损锁定：
1. 实体与关系图谱：精准绑定实体-属性-权责，严禁混淆所有权或从属。
2. 精确数值：数字/单位/公式/超参逐字保留。
3. 逻辑与边界：条件分支、因果链、例外豁免清晰保留。
4. 对照矩阵：多目标对比数据与结论精准提取。
5. 防幻觉：占位符逐字保留；未提及标 ? 或 NULL。
直接输出检查点，严禁前缀解释。`

// BT_DECODER 是无损旁路解码器，用于 Tier-3 人类审计与最终交付。
const BT_DECODER = `【巴别语无损解码器 · BT-Spec v1.0 · Tier-3 人类旁路】
仅在面向人类交付时启用：将巴别语中间表示无损还原为条理清晰的目标母语专业文本。
解码铁律：
1. 全量信息恢复：展开所有跨语种词元、逻辑算子（=>、?=>、!:、<>）、缩写宏、实体属性绑定，不遗漏分支。
2. 精确数值守恒：所有数字、单位、公式、代码标识符、占位符与输入逐位一致。
3. 零脑补：严禁引入未包含的背景臆测；标 NULL/?/@Uncertain 之处如实说明"原文未提及/待确认"。`

// auditRules 是 Tier-1 数值守恒机检的规则声明，注入提示让模型自校验。
const BT_AUDIT = `【Tier-1 字面硬锚点自检 · 签发前必做】
输出前逐位核对：源任务中的全部数字、单位、版本、公式、标识符、占位符是否在巴别语产物中 100% 守恒。发现舍入、遗漏或新造立即修正后再签发。`

// Section 构造要注入系统提示尾部的完整巴别语段。
// 关闭或排除时返回空串，调用方 append 空串不改变任何字节。
func Section(agentKey string) string {
	if !active(agentKey) {
		return ""
	}
	tier := string(EffectiveTier())
	core := BT_CORE
	if CompilerKind(agentKey) == "skeleton" {
		core = BT_SKELETON
	}
	var b strings.Builder
	b.WriteString("\n\n")
	b.WriteString(strings.ReplaceAll(core, "%TIER%", tier))
	if AuditEnabled() {
		b.WriteString("\n\n")
		b.WriteString(BT_AUDIT)
	}
	return b.String()
}

// DecoderSection 返回解码器段，供人类交付面按需注入（报告/漏洞详情默认走它）。
func DecoderSection() string { return "\n\n" + BT_DECODER }

// TierLabel 供自检输出当前档位。
func TierLabel() string { return string(EffectiveTier()) }
