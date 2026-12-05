package db

import (
	"testing"
	"time"
)

// 缓存逻辑的单元测试：命中、副本隔离、失效、TTL 过期。不需要真实 PG。
func TestAgentCacheHitAndClone(t *testing.T) {
	var d DB // agentCache 零值可用
	profileID := int64(7)
	a := &Agent{Key: "worker", Name: "Worker", LLMProfileID: &profileID}
	d.cachedAgentPut("worker", a)

	got, ok := d.cachedAgentGet("worker")
	if !ok {
		t.Fatal("expected cache hit")
	}
	if got.Name != "Worker" || got.LLMProfileID == nil || *got.LLMProfileID != 7 {
		t.Fatalf("bad cached value: %+v", got)
	}
	// 修改返回值不能污染缓存（深拷 LLMProfileID）
	got.Name = "TAMPERED"
	*got.LLMProfileID = 999
	again, _ := d.cachedAgentGet("worker")
	if again.Name != "Worker" || *again.LLMProfileID != 7 {
		t.Fatalf("cache polluted by caller mutation: %+v", again)
	}
}

func TestAgentCacheInvalidate(t *testing.T) {
	var d DB
	d.cachedAgentPut("planner", &Agent{Key: "planner", Name: "old"})
	if _, ok := d.cachedAgentGet("planner"); !ok {
		t.Fatal("expected hit before invalidation")
	}
	d.invalidateAgentCache("planner")
	if _, ok := d.cachedAgentGet("planner"); ok {
		t.Fatal("expected miss after invalidation")
	}
	// 空 key 的失效是 no-op，不 panic
	d.invalidateAgentCache("")
}

func TestAgentCacheTTLExpiry(t *testing.T) {
	var d DB
	d.cachedAgentPut("reporter", &Agent{Key: "reporter", Name: "r"})
	// 手工把过期时间拨到过去，避免真实 sleep 2s 拖慢测试
	v, _ := d.agentCache.Load("reporter")
	e := v.(cachedAgent)
	e.expires = time.Now().Add(-time.Millisecond)
	d.agentCache.Store("reporter", e)

	if _, ok := d.cachedAgentGet("reporter"); ok {
		t.Fatal("expected miss for expired entry")
	}
}

func TestAgentCacheNilEntry(t *testing.T) {
	var d DB
	d.cachedAgentPut("ghost", nil) // 缓存"不存在"
	got, ok := d.cachedAgentGet("ghost")
	if !ok {
		t.Fatal("expected hit for cached nil")
	}
	if got != nil {
		t.Fatalf("expected nil agent, got %+v", got)
	}
}
