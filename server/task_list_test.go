package server

import (
	"net/http"
	"net/url"
	"testing"
)

// 这些测试锁定的是「服务端排序 == 前端原来的 compareTasks」这一约定。
// 前端已经不再本地排序，一旦这里的行为漂移，用户看到的分页顺序会跨页错乱
// （第 2 页出现第 1 页看过的任务），而且不会有任何报错——所以逐条钉住。

func TestCompareTaskIDsNumeric(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"9", "10", -1},   // localeCompare(numeric) 的关键差异：字典序会判 9 > 10
		{"10", "9", 1},    //
		{"1", "1", 0},     //
		{"2", "10", -1},   //
		{"100", "99", 1},  //
		{"abc", "abd", -1},//
		{"ABC", "abc", 0}, // sensitivity: base → 大小写不敏感
		{"a1", "a01", 0},  // 前导零不影响数值比较
		{"task2", "task10", -1},
		{"task10", "task10b", -1}, // 前缀更短者排前
		{"", "1", -1},
		{"1", "", 1},
	}
	for _, c := range cases {
		if got := compareTaskIDsNumeric(c.a, c.b); got != c.want {
			t.Errorf("compareTaskIDsNumeric(%q,%q)=%d want %d", c.a, c.b, got, c.want)
		}
		if got, want := compareTaskIDsNumeric(c.b, c.a), -c.want; got != want {
			t.Errorf("compareTaskIDsNumeric(%q,%q)=%d want %d (反序对称性)", c.b, c.a, got, want)
		}
	}
}

func TestParseTaskListOptionsDefaults(t *testing.T) {
	r, _ := http.NewRequest(http.MethodGet, "/api/tasks", nil)
	o := parseTaskListOptions(r)
	if o.Sort != "id" || o.Dir != "desc" {
		t.Fatalf("默认排序应为 id/desc，得到 %s/%s", o.Sort, o.Dir)
	}
	if o.Status != "all" || o.Category != "all" {
		t.Fatalf("默认筛选应为 all/all，得到 %s/%s", o.Status, o.Category)
	}
	if o.Limit != 0 {
		t.Fatalf("未传 limit 时应为 0（不分页，兼容旧客户端），得到 %d", o.Limit)
	}
}

func TestParseTaskListOptionsClamps(t *testing.T) {
	cases := []struct {
		query string
		check func(t *testing.T, o taskListOptions)
	}{
		{"sort=bogus&dir=sideways", func(t *testing.T, o taskListOptions) {
			if o.Sort != "id" || o.Dir != "desc" {
				t.Fatalf("未知 sort/dir 应退回默认，得到 %s/%s", o.Sort, o.Dir)
			}
		}},
		{"limit=99999", func(t *testing.T, o taskListOptions) {
			if o.Limit != taskListMaxLimit {
				t.Fatalf("limit 应被夹到 %d，得到 %d", taskListMaxLimit, o.Limit)
			}
		}},
		{"limit=-5&offset=-5", func(t *testing.T, o taskListOptions) {
			if o.Limit != 0 || o.Offset != 0 {
				t.Fatalf("负数应归零，得到 limit=%d offset=%d", o.Limit, o.Offset)
			}
		}},
		{"q=%20%20abc%20", func(t *testing.T, o taskListOptions) {
			if o.Query != "abc" {
				t.Fatalf("关键词应 trim，得到 %q", o.Query)
			}
		}},
		{"q=ABC", func(t *testing.T, o taskListOptions) {
			if o.Query != "abc" {
				t.Fatalf("关键词应转小写，得到 %q", o.Query)
			}
		}},
	}
	for _, c := range cases {
		r, _ := http.NewRequest(http.MethodGet, "/api/tasks?"+c.query, nil)
		c.check(t, parseTaskListOptions(r))
	}
}

func newTaskListRow(id string, status string, lc taskLifecycleState) taskListRow {
	t := &Task{ID: id}
	return taskListRow{task: t, status: status, lc: lc}
}

func TestMatchTaskListStatusAndCategory(t *testing.T) {
	catID := int64(7)
	cases := []struct {
		name string
		row  taskListRow
		opts taskListOptions
		want bool
	}{
		{"状态匹配", newTaskListRow("1", "running", taskLifecycleState{}),
			taskListOptions{Status: "running", Category: "all"}, true},
		{"状态不匹配", newTaskListRow("1", "done", taskLifecycleState{}),
			taskListOptions{Status: "running", Category: "all"}, false},
		{"all 状态放行", newTaskListRow("1", "done", taskLifecycleState{}),
			taskListOptions{Status: "all", Category: "all"}, true},
		{"未分类命中", newTaskListRow("1", "done", taskLifecycleState{}),
			taskListOptions{Status: "all", Category: "uncategorized"}, true},
		{"未分类排除已分类", newTaskListRow("1", "done", taskLifecycleState{CategoryID: &catID}),
			taskListOptions{Status: "all", Category: "uncategorized"}, false},
		{"分类 id 命中", newTaskListRow("1", "done", taskLifecycleState{CategoryID: &catID}),
			taskListOptions{Status: "all", Category: "7"}, true},
		{"分类 id 不符", newTaskListRow("1", "done", taskLifecycleState{CategoryID: &catID}),
			taskListOptions{Status: "all", Category: "8"}, false},
		{"分类 id 与 nil 比较", newTaskListRow("1", "done", taskLifecycleState{}),
			taskListOptions{Status: "all", Category: "7"}, false},
	}
	for _, c := range cases {
		if got := matchTaskList(c.row, c.opts); got != c.want {
			t.Errorf("%s: matchTaskList=%v want %v", c.name, got, c.want)
		}
	}
}

func TestMatchTaskListQuery(t *testing.T) {
	catID := int64(7)
	row := taskListRow{
		task:   &Task{ID: "task42", Description: "扫描内网", Goal: "找弱口令"},
		status: "done",
		lc:     taskLifecycleState{Name: "Acme 渗透", CategoryName: "客户A", CategoryID: &catID},
	}
	opts := taskListOptions{Status: "all", Category: "all"}
	for _, q := range []string{"acme", "客户a", "扫描", "弱口令", "task42"} {
		opts.Query = q
		if !matchTaskList(row, opts) {
			t.Errorf("关键词 %q 应命中", q)
		}
	}
	opts.Query = "不存在的词"
	if matchTaskList(row, opts) {
		t.Error("无关关键词不应命中")
	}
}

func collectIDs(rows []taskListRow) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.task.ID
	}
	return out
}

func assertOrder(t *testing.T, got []string, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("长度不符: got %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("顺序不符:\n got  %v\n want %v", got, want)
		}
	}
}

func TestSortTaskListDefaultIDDesc(t *testing.T) {
	rows := []taskListRow{
		newTaskListRow("3", "done", taskLifecycleState{}),
		newTaskListRow("10", "done", taskLifecycleState{}),
		newTaskListRow("7", "done", taskLifecycleState{}),
		newTaskListRow("2", "done", taskLifecycleState{}),
		newTaskListRow("abc", "done", taskLifecycleState{}),
		newTaskListRow("1", "done", taskLifecycleState{}),
	}
	sortTaskList(rows, taskListOptions{Sort: "id", Dir: "desc"}, 0, func(*Task) int64 { return 0 })
	// 数字按数值倒序（10 在 7 前），字母 id 字典序排在数字之后。
	assertOrder(t, collectIDs(rows), "abc", "10", "7", "3", "2", "1")

	rows = []taskListRow{
		newTaskListRow("3", "done", taskLifecycleState{}),
		newTaskListRow("10", "done", taskLifecycleState{}),
		newTaskListRow("7", "done", taskLifecycleState{}),
	}
	sortTaskList(rows, taskListOptions{Sort: "id", Dir: "asc"}, 0, func(*Task) int64 { return 0 })
	assertOrder(t, collectIDs(rows), "3", "7", "10")
}

func TestSortTaskListPinnedFirst(t *testing.T) {
	// 置顶优先 + 置顶时间倒序，且不受 dir 影响（前端原样如此）。
	rows := []taskListRow{
		newTaskListRow("1", "done", taskLifecycleState{}),
		newTaskListRow("2", "done", taskLifecycleState{PinnedAt: 100}),
		newTaskListRow("3", "done", taskLifecycleState{}),
		newTaskListRow("4", "done", taskLifecycleState{PinnedAt: 200}),
	}
	sortTaskList(rows, taskListOptions{Sort: "id", Dir: "asc"}, 0, func(*Task) int64 { return 0 })
	assertOrder(t, collectIDs(rows), "4", "2", "1", "3")

	rows = []taskListRow{
		newTaskListRow("1", "done", taskLifecycleState{}),
		newTaskListRow("2", "done", taskLifecycleState{PinnedAt: 100}),
		newTaskListRow("3", "done", taskLifecycleState{}),
		newTaskListRow("4", "done", taskLifecycleState{PinnedAt: 200}),
	}
	sortTaskList(rows, taskListOptions{Sort: "id", Dir: "desc"}, 0, func(*Task) int64 { return 0 })
	assertOrder(t, collectIDs(rows), "4", "2", "3", "1")
}

func TestSortTaskListByCreatedAndStatus(t *testing.T) {
	rows := []taskListRow{
		{task: &Task{ID: "1", CreatedAt: 300}, status: "done"},
		{task: &Task{ID: "2", CreatedAt: 100}, status: "running"},
		{task: &Task{ID: "3", CreatedAt: 200}, status: "failed"},
	}
	sortTaskList(rows, taskListOptions{Sort: "created", Dir: "asc"}, 0, func(*Task) int64 { return 0 })
	assertOrder(t, collectIDs(rows), "2", "3", "1")

	rows = []taskListRow{
		{task: &Task{ID: "1"}, status: "done"},
		{task: &Task{ID: "2"}, status: "created"},
		{task: &Task{ID: "3"}, status: "running"},
	}
	sortTaskList(rows, taskListOptions{Sort: "status", Dir: "asc"}, 0, func(*Task) int64 { return 0 })
	// created(0) < running(2) < done(4)
	assertOrder(t, collectIDs(rows), "2", "3", "1")
}

func TestSortTaskListTieBreaksByIDDesc(t *testing.T) {
	// 同分时统一 id 倒序兜底：这是前端 compareTasks 的最后一行。
	rows := []taskListRow{
		{task: &Task{ID: "5", CreatedAt: 100}, status: "done"},
		{task: &Task{ID: "9", CreatedAt: 100}, status: "done"},
		{task: &Task{ID: "2", CreatedAt: 100}, status: "done"},
	}
	sortTaskList(rows, taskListOptions{Sort: "created", Dir: "asc"}, 0, func(*Task) int64 { return 0 })
	assertOrder(t, collectIDs(rows), "9", "5", "2")
}

func TestTaskDurationSec(t *testing.T) {
	cases := []struct {
		name         string
		row          taskListRow
		lastActivity int64
		now          int64
		want         int64
	}{
		{"未开始", newTaskListRow("1", "created", taskLifecycleState{}), 0, 1000, 0},
		{"运行中用 now", taskListRow{task: &Task{ID: "1", CreatedAt: 100}, status: "running"},
			150, 400, 300},
		{"终态用完成时间", taskListRow{task: &Task{ID: "1", CreatedAt: 100}, status: "done",
			lc: taskLifecycleState{CompletedAt: 250}}, 999, 1000, 150},
		{"其余用最后活动", taskListRow{task: &Task{ID: "1", CreatedAt: 100}, status: "paused"},
			180, 1000, 80},
		{"结束早于开始按 0", taskListRow{task: &Task{ID: "1", CreatedAt: 500}, status: "paused"},
			100, 1000, 0},
	}
	for _, c := range cases {
		if got := taskDurationSec(c.row, c.lastActivity, c.now); got != c.want {
			t.Errorf("%s: taskDurationSec=%d want %d", c.name, got, c.want)
		}
	}
}

func TestTaskListOptionsFromURL(t *testing.T) {
	// 端到端确认 query 解析链路（前端 taskListQueryString 生成的就是这串）。
	q := url.Values{}
	q.Set("q", "  Acme ")
	q.Set("status", "running")
	q.Set("category", "uncategorized")
	q.Set("sort", "duration")
	q.Set("dir", "asc")
	q.Set("limit", "20")
	q.Set("offset", "40")
	r, _ := http.NewRequest(http.MethodGet, "/api/tasks?"+q.Encode(), nil)
	o := parseTaskListOptions(r)
	if o.Query != "acme" || o.Status != "running" || o.Category != "uncategorized" ||
		o.Sort != "duration" || o.Dir != "asc" || o.Limit != 20 || o.Offset != 40 {
		t.Fatalf("解析结果不符: %+v", o)
	}
}
