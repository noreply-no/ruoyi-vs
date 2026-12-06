package server

import (
	"net/http"
	"sort"
	"strconv"
	"strings"
)

// 列表接口的过滤/排序/分页。
//
// 背景：任务页原本把全量任务（生产上几百到上千条）一次性发给前端，由前端做
// 搜索、状态/分类筛选、排序，再本地 slice 出当前页。任务越多，单次响应越大
// （200 条时 318KB），而前端一屏只显示 20 条。这里把「筛选 + 排序 + 切片」搬到
// 服务端：任务本来就全在 Manager 内存里，过滤是 O(n) 的纯内存操作，只把当前页
// 序列化出去。
//
// 语义必须与前端原来的实现逐条对齐（前端已改为完全依赖服务端顺序），所以下面的
// 排序规则是从 web/src/app/(main)/function/tasks/page.tsx 的 compareTasks 逐行
// 复刻的：置顶优先 → 置顶时间倒序 → 选定字段 → id 倒序兜底。

const (
	taskListDefaultSort = "id"
	// taskListMaxLimit 上限：再大就失去分页意义，且单响应体积不可控。
	taskListMaxLimit = 500
)

// taskStatusRank 与前端 STATUS_OPTIONS 的顺序一致（created 最先）。
var taskStatusRank = map[string]int{
	"created": 0,
	"queued":  1,
	"running": 2,
	"paused":  3,
	"done":    4,
	"failed":  5,
	"timeout": 6,
}

// taskListOptions 是 GET /api/tasks 的查询参数。
type taskListOptions struct {
	Query    string // 关键词，匹配 name/category_name/description/goal/id
	Status   string // all 或某个状态值
	Category string // all | uncategorized | 分类 id
	Sort     string // id | created | duration | status
	Dir      string // asc | desc
	Limit    int    // 0 = 不分页（保持旧行为）
	Offset   int
}

func parseTaskListOptions(r *http.Request) taskListOptions {
	q := r.URL.Query()
	o := taskListOptions{
		Query:    strings.TrimSpace(strings.ToLower(q.Get("q"))),
		Status:   strings.TrimSpace(q.Get("status")),
		Category: strings.TrimSpace(q.Get("category")),
		Sort:     strings.TrimSpace(q.Get("sort")),
		Dir:      strings.TrimSpace(q.Get("dir")),
		Limit:    atoiDefault(q.Get("limit"), 0),
		Offset:   atoiDefault(q.Get("offset"), 0),
	}
	switch o.Sort {
	case "id", "created", "duration", "status":
	default:
		o.Sort = taskListDefaultSort // 未知字段退回默认，别把整张表打乱
	}
	if o.Dir != "asc" && o.Dir != "desc" {
		o.Dir = "desc"
	}
	if o.Limit < 0 {
		o.Limit = 0
	}
	if o.Limit > taskListMaxLimit {
		o.Limit = taskListMaxLimit
	}
	if o.Offset < 0 {
		o.Offset = 0
	}
	if o.Status == "" {
		o.Status = "all"
	}
	if o.Category == "" {
		o.Category = "all"
	}
	return o
}

// taskListRow 把一条任务的「已解析状态 + 生命周期快照」缓存下来：过滤、排序、
// 序列化三个阶段都要用，重复取快照会反复加锁并拷贝切片。
type taskListRow struct {
	task   *Task
	status string
	lc     taskLifecycleState
}

// matchTaskList 复刻前端的 filtered 逻辑。
func matchTaskList(row taskListRow, o taskListOptions) bool {
	if o.Status != "all" && row.status != o.Status {
		return false
	}
	switch o.Category {
	case "all":
		// 不筛
	case "uncategorized":
		if row.lc.CategoryID != nil {
			return false
		}
	default:
		if row.lc.CategoryID == nil || strconv.FormatInt(*row.lc.CategoryID, 10) != o.Category {
			return false
		}
	}
	if o.Query == "" {
		return true
	}
	// 与前端一致：name / category_name / description / goal / id 任一命中。
	q := o.Query
	return strings.Contains(strings.ToLower(row.lc.Name), q) ||
		strings.Contains(strings.ToLower(row.lc.CategoryName), q) ||
		strings.Contains(strings.ToLower(row.task.Description), q) ||
		strings.Contains(strings.ToLower(row.task.Goal), q) ||
		strings.Contains(strings.ToLower(row.task.ID), q)
}

// compareTaskIDsNumeric 复刻前端 compareTaskIDs 的 localeCompare(numeric: true)：
// "9" < "10"。按字节字典序会得到相反的结论，所以必须逐段按数字比较。
func compareTaskIDsNumeric(a, b string) int {
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		ca, cb := a[i], b[j]
		da := ca >= '0' && ca <= '9'
		db := cb >= '0' && cb <= '9'
		if da && db {
			si, sj := i, j
			for i < len(a) && a[i] >= '0' && a[i] <= '9' {
				i++
			}
			for j < len(b) && b[j] >= '0' && b[j] <= '9' {
				j++
			}
			na := strings.TrimLeft(a[si:i], "0")
			nb := strings.TrimLeft(b[sj:j], "0")
			if len(na) != len(nb) {
				if len(na) < len(nb) {
					return -1
				}
				return 1
			}
			if na != nb {
				return strings.Compare(na, nb)
			}
			continue
		}
		if la, lb := lowerASCII(ca), lowerASCII(cb); la != lb {
			if la < lb {
				return -1
			}
			return 1
		}
		i++
		j++
	}
	switch {
	case i < len(a):
		return 1
	case j < len(b):
		return -1
	}
	return 0
}

func lowerASCII(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}

// taskDurationSec 复刻前端 taskDuration：已完成的用完成时间，运行中的用当前时间，
// 其余用最后活动时间；结束早于开始时按 0 处理。
func taskDurationSec(row taskListRow, lastActivity, now int64) int64 {
	start := row.task.CreatedAt
	if start == 0 {
		return 0
	}
	var end int64
	switch {
	case row.status == "running":
		end = now
	case row.lc.CompletedAt > 0:
		end = row.lc.CompletedAt
	default:
		end = lastActivity
	}
	if end > start {
		return end - start
	}
	return 0
}

// sortTaskList 按前端的 compareTasks 规则原地排序。
// lastActivityOf 提供 duration 排序需要的「最后活动时间」（DB 指标与内存心跳取大）。
func sortTaskList(rows []taskListRow, o taskListOptions, now int64, lastActivityOf func(*Task) int64) {
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		aPinned, bPinned := a.lc.PinnedAt > 0, b.lc.PinnedAt > 0
		if aPinned != bPinned {
			return aPinned
		}
		if aPinned && a.lc.PinnedAt != b.lc.PinnedAt {
			// 置顶时间倒序，且不受 asc/desc 影响（与前端一致）。
			return a.lc.PinnedAt > b.lc.PinnedAt
		}

		var compared int
		switch o.Sort {
		case "created":
			compared = cmpInt64(a.task.CreatedAt, b.task.CreatedAt)
		case "duration":
			compared = cmpInt64(
				taskDurationSec(a, lastActivityOf(a.task), now),
				taskDurationSec(b, lastActivityOf(b.task), now))
		case "status":
			compared = cmpInt64(int64(taskStatusRank[a.status]), int64(taskStatusRank[b.status]))
		default:
			compared = compareTaskIDsNumeric(a.task.ID, b.task.ID)
		}
		if compared != 0 {
			if o.Dir == "asc" {
				return compared < 0
			}
			return compared > 0
		}
		// 同分时 id 倒序兜底，保证顺序稳定（与前端一致）。
		return compareTaskIDsNumeric(a.task.ID, b.task.ID) > 0
	})
}

func cmpInt64(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// taskListFacets 是侧栏/状态灯用的全量计数，与分页无关。
type taskListFacets struct {
	Total         int `json:"total"`
	Uncategorized int `json:"uncategorized"`
	Running       int `json:"running"`
}
