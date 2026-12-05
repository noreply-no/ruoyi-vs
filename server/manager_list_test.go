package server

import (
	"reflect"
	"testing"
)

// TestManagerListOrder 钉住 List 的排序契约：置顶优先 → 置顶时间倒序 →
// 普通任务按数字 id 倒序（非数字 id 视为 0）。预取排序键的重写不能改变顺序。
func TestManagerListOrder(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Skipf("manager unavailable (%v) - skipping", err)
	}
	defer m.Close()

	specs := []struct {
		id     string
		pinned int64
	}{
		{"3", 0},
		{"10", 0},
		{"2", 0},
		{"7", 100},
		{"1", 200},
		{"abc", 0}, // 非数字 id：按 0 处理，排在最后
	}
	m.mu.Lock()
	m.tasks = make(map[string]*Task, len(specs))
	m.active = ""
	for _, sp := range specs {
		m.tasks[sp.id] = &Task{ID: sp.id, PinnedAt: sp.pinned}
	}
	m.mu.Unlock()

	got := make([]string, 0, len(specs))
	for _, tk := range m.List() {
		got = append(got, tk.ID)
	}
	want := []string{"1", "7", "10", "3", "2", "abc"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("List order = %v, want %v", got, want)
	}
}
