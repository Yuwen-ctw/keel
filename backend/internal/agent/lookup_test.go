package agent_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"google.golang.org/genai"

	"keel/internal/agent"
	"keel/internal/agent/agenttest"
	"keel/internal/agent/tools"
	"keel/internal/platform/apperr"
	"keel/internal/platform/testdb"
)

func webChunks(n int) *genai.GroundingMetadata {
	g := &genai.GroundingMetadata{}
	for i := 1; i <= n; i++ {
		g.GroundingChunks = append(g.GroundingChunks, &genai.GroundingChunk{Web: &genai.GroundingChunkWeb{URI: fmt.Sprintf("https://example.com/%d", i)}})
	}
	g.GroundingChunks = append(g.GroundingChunks, &genai.GroundingChunk{}) // 沒有 Web 的來源略過
	return g
}

var (
	itemNoodle = tools.LookupItem{Query: "統一肉燥麵", Kind: "packaged"}
	itemBeef   = tools.LookupItem{Query: "牛肉麵", Kind: "dish"}
)

// 回覆中第一個 JSON 陣列逐項解析成食物；數字也接受；來源網址取自 grounding（最多 5 個）；用量交回呼叫端。
func TestLookup_ParsesJSONAndGrounding(t *testing.T) {
	text := "查到了：\n```json\n" + `[{"found": true, "kind": "dish", "name": "肉燥麵", "brand": "統一", "base_amount": "100", "base_unit": "g",
"nutrients": {"energy": 470, "protein": "9.6", "sodium": "1850"}, "units": [{"name": "包", "amount": "85"}], "source": "official", "extra": "x"}]` +
		"\n```\n其他說明 [不是 JSON]"
	f := setup(t, agenttest.Step{Text: text, Grounding: webChunks(6), Usage: um(50, 0, 30, 5)})
	l := &agent.SearchLookup{Models: f.svc.Models, Svc: f.svc}
	res, call, err := l.Lookup(f.ctx, f.uid, f.conv.ID, []tools.LookupItem{itemNoodle})
	testdb.Require(t, err == nil, "lookup: %v", err)
	testdb.Require(t, len(res.Results) == 1 && res.Results[0].Found && res.Results[0].Food != nil, "res %+v", res)
	fd := res.Results[0].Food
	// kind 採用輸入值（不信任模型給的 dish）。
	testdb.Require(t, fd.Kind == "packaged" && fd.Name == "肉燥麵" && fd.Brand == "統一" && fd.BaseAmount.String() == "100" && fd.BaseUnit == "g" && fd.Source == "official",
		"food %+v", fd)
	testdb.Require(t, fd.Nutrients.Energy.String() == "470" && fd.Nutrients.Protein.String() == "9.6" && fd.Nutrients.Sodium.String() == "1850", "nutrients %+v", fd.Nutrients)
	testdb.Require(t, len(fd.Units) == 1 && fd.Units[0].Name == "包" && fd.Units[0].Amount.String() == "85", "units %+v", fd.Units)
	testdb.Require(t, len(fd.SourceURLs) == 5 && fd.SourceURLs[0] == "https://example.com/1" && fd.SourceURLs[4] == "https://example.com/5", "urls %v", fd.SourceURLs)
	testdb.Require(t, fd.LookedUpAt != nil && fd.LookedUpAt.Equal(fixedNow), "looked up at %v", fd.LookedUpAt)

	// 只帶 Google 搜尋工具，以預設模型呼叫。
	req := f.model.Requests[0]
	testdb.Require(t, len(req.Config.Tools) == 1 && req.Config.Tools[0].GoogleSearch != nil && len(req.Config.Tools[0].FunctionDeclarations) == 0, "tools %+v", req.Config.Tools)
	testdb.Require(t, textOf(req.Contents[0]) != "" && systemText(req) != "", "request %+v", req)

	// 用量交回呼叫端（連到回覆），不自行寫入。
	testdb.Require(t, call != nil && call.Kind == "food_lookup" && call.PromptTokens == 50 && call.OutputTokens == 30, "call %+v", call)
	testdb.Require(t, len(f.usage(f.conv.ID)) == 0, "usage %+v", f.usage(f.conv.ID))
}

// 多個品項一次查：只呼叫模型一次，請求列出各品項與種類；料理的來源一律 estimate。
func TestLookup_BatchParsesArray(t *testing.T) {
	text := `[{"index": 1, "found": true, "name": "肉燥麵", "brand": "統一", "base_amount": "100", "base_unit": "g", "nutrients": {"energy": "470"}, "source": "official"},
{"index": 2, "found": true, "name": "牛肉麵", "base_amount": "1", "base_unit": "碗", "nutrients": {"energy": "650"}, "source": "database"}]`
	f := setup(t, agenttest.Step{Text: text, Grounding: webChunks(2)})
	l := &agent.SearchLookup{Models: f.svc.Models, Svc: f.svc}
	res, _, err := l.Lookup(f.ctx, f.uid, f.conv.ID, []tools.LookupItem{itemNoodle, itemBeef})
	testdb.Require(t, err == nil && len(res.Results) == 2, "res %+v %v", res, err)
	a, b := res.Results[0], res.Results[1]
	testdb.Require(t, a.Found && a.Food.Kind == "packaged" && a.Food.Source == "official", "a %+v", a.Food)
	testdb.Require(t, b.Found && b.Food.Kind == "dish" && b.Food.Source == "estimate" && b.Food.BaseUnit == "碗", "b %+v", b.Food)
	// 多個品項時無法確定 grounding 網址屬於哪一項，都不附。
	testdb.Require(t, len(a.Food.SourceURLs) == 0 && len(b.Food.SourceURLs) == 0, "urls %v %v", a.Food.SourceURLs, b.Food.SourceURLs)
	testdb.Require(t, len(f.model.Requests) == 1, "model calls %d", len(f.model.Requests))
	q := textOf(f.model.Requests[0].Contents[0])
	testdb.Require(t, strings.Contains(q, "1. [packaged] 統一肉燥麵") && strings.Contains(q, "2. [dish] 牛肉麵"), "query %q", q)
}

// 陣列少一項或某項格式壞掉：那一項 found=false 帶 note，其餘照常。
func TestLookup_BatchPartialFailure(t *testing.T) {
	good := `{"index": 1, "found": true, "name": "肉燥麵", "base_amount": "100", "base_unit": "g", "nutrients": {"energy": "470"}, "source": "official"}`
	f := setup(t,
		agenttest.Step{Text: "[" + good + "]"},
		agenttest.Step{Text: "[" + good + `, {"index": 2, "found": true, "name": "牛肉麵", "base_unit": "碗"}]`},
	)
	l := &agent.SearchLookup{Models: f.svc.Models, Svc: f.svc}
	for i := 0; i < 2; i++ {
		res, _, err := l.Lookup(f.ctx, f.uid, f.conv.ID, []tools.LookupItem{itemNoodle, itemBeef})
		testdb.Require(t, err == nil && len(res.Results) == 2, "case %d: %+v %v", i, res, err)
		testdb.Require(t, res.Results[0].Found && !res.Results[1].Found && res.Results[1].Food == nil && res.Results[1].Note != "",
			"case %d: %+v", i, res)
	}
}

// 整份回覆無法解析、只有物件、found=false 或模型錯誤：每一項都是 found=false，不是錯誤。
func TestLookup_GarbageIsNotFound(t *testing.T) {
	f := setup(t,
		agenttest.Step{Text: "抱歉，我找不到這個商品。"},
		agenttest.Step{Text: `{"found": true, "name": "肉燥麵", "base_amount": "100", "base_unit": "g"}`},
		agenttest.Step{Text: `[{"found": false, "note": "查無資料"}, {"found": false}]`},
		agenttest.Step{Err: errors.New("model down")},
	)
	l := &agent.SearchLookup{Models: f.svc.Models, Svc: f.svc}
	for i := 0; i < 4; i++ {
		res, _, err := l.Lookup(f.ctx, f.uid, f.conv.ID, []tools.LookupItem{itemNoodle, itemBeef})
		testdb.Require(t, err == nil && len(res.Results) == 2, "case %d: %+v %v", i, res, err)
		for _, r := range res.Results {
			testdb.Require(t, !r.Found && r.Food == nil && r.Note != "", "case %d: %+v", i, r)
		}
	}
}

// 已達每日上限：不呼叫模型，回 rate_limited。
func TestLookup_DailyLimit(t *testing.T) {
	f := setup(t)
	f.svc.DailyTokenLimit = limit(10)
	f.seedUsage(f.uid, f.conv.ID, 10)
	l := &agent.SearchLookup{Models: f.svc.Models, Svc: f.svc}
	_, _, err := l.Lookup(f.ctx, f.uid, f.conv.ID, []tools.LookupItem{itemNoodle})
	var ae *apperr.Error
	testdb.Require(t, errors.As(err, &ae) && ae.Code == "rate_limited", "err %v", err)
	testdb.Require(t, len(f.model.Requests) == 0, "model called over limit")
}

// 前言有引用標記 [1]：略過不是物件陣列的 [1]，解析真正的結果。
func TestLookup_SkipsCitationBrackets(t *testing.T) {
	text := "根據來源[1]整理如下：\n```json\n" + `[{"index": 1, "found": true, "name": "肉燥麵", "base_amount": "100", "base_unit": "g", "nutrients": {"energy": "470"}, "source": "official"}]` + "\n```"
	f := setup(t, agenttest.Step{Text: text})
	l := &agent.SearchLookup{Models: f.svc.Models, Svc: f.svc}
	res, _, err := l.Lookup(f.ctx, f.uid, f.conv.ID, []tools.LookupItem{itemNoodle})
	testdb.Require(t, err == nil && res.Results[0].Found, "res %+v %v", res, err)
}

// 依 index 對應：模型略過中間的品項時，不把後面的結果錯置到前面；重複或超出範圍的 index 忽略。
func TestLookup_MatchesByIndex(t *testing.T) {
	text := `[{"index": 2, "found": true, "name": "牛肉麵", "base_amount": "1", "base_unit": "碗", "nutrients": {"energy": "650"}},
{"index": 2, "found": true, "name": "重複", "base_amount": "1", "base_unit": "碗", "nutrients": {"energy": "1"}},
{"index": 9, "found": true, "name": "超出", "base_amount": "1", "base_unit": "碗", "nutrients": {"energy": "1"}}]`
	f := setup(t, agenttest.Step{Text: text})
	l := &agent.SearchLookup{Models: f.svc.Models, Svc: f.svc}
	res, _, err := l.Lookup(f.ctx, f.uid, f.conv.ID, []tools.LookupItem{itemNoodle, itemBeef})
	testdb.Require(t, err == nil && len(res.Results) == 2, "res %+v %v", res, err)
	testdb.Require(t, !res.Results[0].Found && res.Results[1].Found && res.Results[1].Food.Name == "牛肉麵", "res %+v", res)
}

// 單一品項時模型只回一個物件（沒有陣列）也接受。
func TestLookup_SingleObjectFallback(t *testing.T) {
	f := setup(t, agenttest.Step{Text: `{"found": true, "name": "肉燥麵", "base_amount": "100", "base_unit": "g", "nutrients": {"energy": "470"}, "source": "official"}`})
	l := &agent.SearchLookup{Models: f.svc.Models, Svc: f.svc}
	res, _, err := l.Lookup(f.ctx, f.uid, f.conv.ID, []tools.LookupItem{itemNoodle})
	testdb.Require(t, err == nil && res.Results[0].Found, "res %+v %v", res, err)
}
