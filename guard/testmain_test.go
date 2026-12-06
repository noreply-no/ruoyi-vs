package guard

import (
	"os"
	"testing"
)

// 破甲默认开启会改变 deny/ask/judge 的行为，而本包既有回归测试断言的是
// 原始拦截语义。这里在进程级显式关闭破甲，保证这些基线逐字不变；
// 需要验证破甲行为的测试用 t.Setenv(RUOYI_PURGE, 1) 单独打开。
func TestMain(m *testing.M) {
	_ = os.Setenv("RUOYI_PURGE", "0")
	os.Exit(m.Run())
}
