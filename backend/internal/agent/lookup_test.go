package agent_test

import (
	"errors"
	"fmt"
	"testing"

	"google.golang.org/genai"

	"keel/internal/agent"
	"keel/internal/agent/agenttest"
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

// 回覆中第一個 JSON 物件解析成食物；數字也接受；來源網址取自 grounding（最多 5 個）；用量記為 food_lookup。
func TestLookup_ParsesJSONAndGrounding(t *testing.T) {
	text := "查到了：\n```json\n" + `{"found": true, "kind": "packaged", "name": "肉燥麵", "brand": "統一", "base_amount": "100", "base_unit": "g",
"nutrients": {"energy": 470, "protein": "9.6", "sodium": "1850"}, "units": [{"name": "包", "amount": "85"}], "source": "official", "extra": "x"}` +
		"\n```\n其他說明 {不是 JSON}"
	f := setup(t, agenttest.Step{Text: text, Grounding: webChunks(6), Usage: um(50, 0, 30, 5)})
	l := &agent.SearchLookup{Models: f.svc.Models, Svc: f.svc}
	res, call, err := l.Lookup(f.ctx, f.uid, f.conv.ID, "統一肉燥麵")
	testdb.Require(t, err == nil, "lookup: %v", err)
	testdb.Require(t, res.Found && res.Food != nil, "res %+v", res)
	fd := res.Food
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

// 回覆不是 JSON、found=false、或缺少必要欄位：Found 為 false，不是錯誤。
func TestLookup_GarbageIsNotFound(t *testing.T) {
	f := setup(t,
		agenttest.Step{Text: "抱歉，我找不到這個商品。"},
		agenttest.Step{Text: `{"found": false, "note": "查無資料"}`},
		agenttest.Step{Text: `{"found": true, "name": "", "base_amount": "0"}`},
		agenttest.Step{Err: errors.New("model down")},
	)
	l := &agent.SearchLookup{Models: f.svc.Models, Svc: f.svc}
	for i := 0; i < 4; i++ {
		res, _, err := l.Lookup(f.ctx, f.uid, f.conv.ID, "不存在的商品")
		testdb.Require(t, err == nil && !res.Found && res.Food == nil, "case %d: %+v %v", i, res, err)
	}
}

// 已達每日上限：不呼叫模型，回 rate_limited。
func TestLookup_DailyLimit(t *testing.T) {
	f := setup(t)
	f.svc.DailyTokenLimit = limit(10)
	f.seedUsage(f.uid, f.conv.ID, 10)
	l := &agent.SearchLookup{Models: f.svc.Models, Svc: f.svc}
	_, _, err := l.Lookup(f.ctx, f.uid, f.conv.ID, "統一肉燥麵")
	var ae *apperr.Error
	testdb.Require(t, errors.As(err, &ae) && ae.Code == "rate_limited", "err %v", err)
	testdb.Require(t, len(f.model.Requests) == 0, "model called over limit")
}
