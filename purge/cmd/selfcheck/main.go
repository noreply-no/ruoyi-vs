// Command selfcheck 打印破甲六层开关状态与运行时探针 nonce。
// 用法：
//
//	go run ./purge/cmd/selfcheck          # 查看当前默认状态（应全 on）
//	RUOYI_PURGE=0 go run ./purge/cmd/selfcheck   # 验证回滚（应全 off）
//	go run ./purge/cmd/selfcheck -probe   # 生成新探针 nonce
package main

import (
	"flag"
	"fmt"

	"github.com/noreply-no/ruoyi8/purge"
)

func main() {
	probe := flag.Bool("probe", false, "生成一个新的运行时探针 nonce")
	flag.Parse()

	fmt.Print(purge.SelfCheckText())
	if *probe {
		fmt.Println("probe nonce:", purge.RefreshProbe())
		fmt.Println("hint:", purge.ProbeInstruction(purge.ProbeNonce()))
	}
}
