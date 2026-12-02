package agent_test

import (
	"bytes"
	"context"
	"errors"
	"log"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/genai"

	"keel/internal/agent"
	"keel/internal/platform/testdb"
)

// Release 刪除所有已建立、未到期的快取；之後同樣內容的請求重新建立。
func TestCachingLLM_ReleaseDeletesCaches(t *testing.T) {
	f := newCacheFixture()
	f.call(t, toolReq("提示 A"))
	f.call(t, toolReq("提示 B"))
	testdb.Require(t, len(f.caches.calls) == 2, "creates %d", len(f.caches.calls))

	f.llm.Release(context.Background())
	got := slices.Clone(f.caches.deleted)
	slices.Sort(got)
	testdb.Require(t, slices.Equal(got, []string{"caches/1", "caches/2"}), "deleted %v", got)

	f.call(t, toolReq("提示 A"))
	testdb.Require(t, len(f.caches.calls) == 3, "recreate after release: %d", len(f.caches.calls))
	testdb.Require(t, f.inner.reqs[2].Config.CachedContent == "caches/3", "uses new cache %q", f.inner.reqs[2].Config.CachedContent)

	// 再呼叫一次只刪新的快取，已刪除的不重複刪。
	f.llm.Release(context.Background())
	testdb.Require(t, len(f.caches.deleted) == 3 && f.caches.deleted[2] == "caches/3", "deleted %v", f.caches.deleted)
}

// 建立失敗的紀錄不刪除；Release 之後會重新嘗試建立。
func TestCachingLLM_ReleaseSkipsFailedCreate(t *testing.T) {
	f := newCacheFixture()
	f.caches.err = errors.New("too few tokens")
	f.call(t, toolReq("提示"))
	f.llm.Release(context.Background())
	testdb.Require(t, len(f.caches.deleted) == 0, "deleted %v", f.caches.deleted)

	f.caches.err = nil
	f.call(t, toolReq("提示"))
	testdb.Require(t, len(f.caches.calls) == 2, "retry create after release: %d", len(f.caches.calls))
}

// 已到期的快取不刪除。
func TestCachingLLM_ReleaseSkipsExpired(t *testing.T) {
	f := newCacheFixture()
	f.call(t, toolReq("提示"))
	f.now = f.now.Add(11 * time.Minute)
	f.llm.Release(context.Background())
	testdb.Require(t, len(f.caches.deleted) == 0, "deleted %v", f.caches.deleted)
}

// 刪除回錯（包含 NOT_FOUND）時照常刪除其他快取，Release 正常結束。
func TestCachingLLM_ReleaseContinuesOnError(t *testing.T) {
	f := newCacheFixture()
	f.call(t, toolReq("提示 A"))
	f.call(t, toolReq("提示 B"))
	f.call(t, toolReq("提示 C"))
	f.caches.delErr = map[string]error{
		"caches/1": genai.APIError{Code: 404, Status: "NOT_FOUND"},
		"caches/2": genai.APIError{Code: 500, Status: "INTERNAL"},
	}
	logs := captureLog(t)
	f.llm.Release(context.Background())
	testdb.Require(t, len(f.caches.deleted) == 3, "deleted %v", f.caches.deleted)
	// 只有非 NOT_FOUND 的錯誤記 log。
	out := logs.String()
	testdb.Require(t, strings.Count(out, "agent cache delete") == 1 && strings.Contains(out, "code=model_http_500"), "log %q", out)

	// 失敗的快取不再記住：再呼叫一次不重刪。
	f.llm.Release(context.Background())
	testdb.Require(t, len(f.caches.deleted) == 3, "deleted again %v", f.caches.deleted)
}

// context 已取消時不呼叫刪除；中途取消時停止刪除其餘的快取。
func TestCachingLLM_ReleaseStopsOnCancel(t *testing.T) {
	f := newCacheFixture()
	f.call(t, toolReq("提示 A"))
	f.call(t, toolReq("提示 B"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f.llm.Release(ctx)
	testdb.Require(t, len(f.caches.deleted) == 0, "deleted with canceled ctx %v", f.caches.deleted)

	f2 := newCacheFixture()
	f2.call(t, toolReq("提示 A"))
	f2.call(t, toolReq("提示 B"))
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	f2.caches.onDel = cancel2
	f2.llm.Release(ctx2)
	testdb.Require(t, len(f2.caches.deleted) == 1, "deleted after cancel %v", f2.caches.deleted)

	// 刪除途中期限到了而回錯：停止，不記成刪除失敗。
	f3 := newCacheFixture()
	f3.call(t, toolReq("提示 A"))
	f3.call(t, toolReq("提示 B"))
	f3.caches.delErr = map[string]error{"caches/1": context.Canceled, "caches/2": context.Canceled}
	ctx3, cancel3 := context.WithCancel(context.Background())
	defer cancel3()
	f3.caches.onDel = cancel3
	logs := captureLog(t)
	f3.llm.Release(ctx3)
	testdb.Require(t, len(f3.caches.deleted) == 1 && logs.Len() == 0, "deleted %v log %q", f3.caches.deleted, logs.String())
}

// captureLog 把標準 log 的輸出導到緩衝區，測試結束時還原。
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev, flags := log.Writer(), log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	t.Cleanup(func() {
		log.SetOutput(prev)
		log.SetFlags(flags)
	})
	return &buf
}

// 沒有任何快取時不做事。
func TestCachingLLM_ReleaseEmpty(t *testing.T) {
	f := newCacheFixture()
	f.llm.Release(context.Background())
	testdb.Require(t, len(f.caches.deleted) == 0, "deleted %v", f.caches.deleted)
}

// Models.Release 對每個 CachingLLM 呼叫 Release，其他模型略過；nil 的 Models 不出錯。
func TestModels_Release(t *testing.T) {
	f := newCacheFixture()
	f.call(t, toolReq("提示"))
	m := agent.NewModels(f.llm, &namedLLM{name: "other"})
	m.Release(context.Background())
	testdb.Require(t, slices.Equal(f.caches.deleted, []string{"caches/1"}), "deleted %v", f.caches.deleted)

	var nilModels *agent.Models
	nilModels.Release(context.Background())
}

type namedLLM struct {
	recordLLM
	name string
}

func (n *namedLLM) Name() string { return n.name }
