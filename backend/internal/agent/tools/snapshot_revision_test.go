package tools_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"keel/internal/agent/tools"
	"keel/internal/analytics/networth"
	"keel/internal/finance/accounts"
	"keel/internal/platform/testdb"
)

// 快照修正工具只給日期：建立草稿（不改寫快照）、記為本次回覆影響的事件，數字由程式重算。
func TestProposeSnapshotRevision(t *testing.T) {
	f := setup(t)
	a, err := (&accounts.Service{Pool: f.pool}).Create(f.ctx, f.uid, accounts.Account{Name: "活存", Type: accounts.TypeCash, Currency: "TWD"})
	testdb.Require(t, err == nil, "account: %v", err)
	f.record(f.uid, "2026-10-15", fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"500"}]}`, a.ID), true)
	_, err = f.tb.NetWorthSvc.CaptureMonthEnds(f.ctx, "2026-11-01")
	testdb.Require(t, err == nil, "capture: %v", err)
	f.record(f.uid, "2026-10-31", fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"800"}]}`, a.ID), true)

	res, err := f.tb.ProposeSnapshotRevision(f.ctx, tools.ProposeSnapshotRevisionArgs{Date: "2026-10-31", OccurredOn: "2026-11-25", Note: "月底餘額漏更新"})
	testdb.Require(t, err == nil, "propose: %v", err)
	ev := res.Event
	testdb.Require(t, ev.Kind == networth.KindRevision && ev.Status == "draft" && ev.Source.Type == "chat", "event %+v", ev)
	testdb.Require(t, slices.Contains(f.tb.Touched, ev.ID), "touched %v", f.tb.Touched)
	var r networth.Revision
	testdb.Require(t, json.Unmarshal(ev.Payload[networth.ModuleName], &r) == nil, "payload")
	testdb.Require(t, r.Before.NetWorth.String() == "500" && r.After.NetWorth.String() == "800" && r.Change.String() == "300", "revision %+v", r)

	v, err := f.tb.NetWorthSvc.At(f.ctx, f.uid, "2026-10-31")
	testdb.Require(t, err == nil && v.NetWorth.String() == "500", "snapshot must stay until confirmed: %+v %v", v, err)

	// 快照修正草稿不能以 replace_draft 替換（比照修改提案），內容不變。
	_, err = f.tb.ReplaceDraft(f.ctx, tools.ReplaceDraftArgs{ID: ev.ID.String(), Kind: "general", OccurredOn: "2026-11-25",
		Finance: map[string]any{"balances": []any{map[string]any{"account_id": a.ID.String(), "amount": "1"}}}})
	wantCode(t, err, "invalid")
	got, err := f.ev.Get(f.ctx, f.uid, ev.ID)
	testdb.Require(t, err == nil && got.Kind == networth.KindRevision && got.Status == "draft", "revision replaced: %+v %v", got, err)

	_, err = f.tb.ProposeSnapshotRevision(f.ctx, tools.ProposeSnapshotRevisionArgs{Date: "2026-09-30", OccurredOn: "2026-11-25"})
	wantCode(t, err, "invalid")
}
