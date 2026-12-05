package db

import "time"

// Agent 行很少变动（只在管理端点增改），但 GetAgentByKey 会被每个请求、
// 每次 agent 解析反复调用，每次都是一次 PostgreSQL 往返。这里做一个
// 进程内 TTL 缓存：既削掉热路径上的往返，又用短 TTL 兜住绕过写端点的
// 外部改库；所有写方法在成功后主动失效对应 key，使配置变更立即可见。

const agentCacheTTL = 2 * time.Second

type cachedAgent struct {
	agent   *Agent
	expires time.Time
}

// invalidateAgentCache 在 Agent 行被增/改/删后调用，令配置变更立即生效，
// 不必等 TTL 到期。用删除而不是写空值，避免缓存未命中路径被用来缓存 nil。
func (d *DB) invalidateAgentCache(key string) {
	if d == nil || key == "" {
		return
	}
	d.agentCache.Delete(key)
}

// cloneAgent 返回副本，杜绝调用方修改 *Agent 后污染缓存（LLMProfileID 是
// 指针字段，一并深拷一层；其余均为值/字符串/slice-of-值由调用方只读使用）。
func cloneAgent(a *Agent) *Agent {
	if a == nil {
		return nil
	}
	c := *a
	if a.LLMProfileID != nil {
		v := *a.LLMProfileID
		c.LLMProfileID = &v
	}
	return &c
}

// cachedAgentGet 命中且未过期时返回副本。过期项顺手删除，避免长期挂载。
func (d *DB) cachedAgentGet(key string) (*Agent, bool) {
	if d == nil {
		return nil, false
	}
	v, ok := d.agentCache.Load(key)
	if !ok {
		return nil, false
	}
	entry, ok := v.(cachedAgent)
	if !ok || time.Now().After(entry.expires) {
		d.agentCache.Delete(key)
		return nil, false
	}
	return cloneAgent(entry.agent), true
}

// cachedAgentPut 缓存一份副本。nil（agent 不存在）也缓存，避免对不存在的
// key 每次都打库；TTL 到期后仍会重新查库，新建的 agent 由 CreateAgent 失效。
func (d *DB) cachedAgentPut(key string, a *Agent) {
	if d == nil || key == "" {
		return
	}
	d.agentCache.Store(key, cachedAgent{
		agent:   cloneAgent(a),
		expires: time.Now().Add(agentCacheTTL),
	})
}
