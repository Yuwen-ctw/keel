package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"keel/internal/agent/refs"
	"keel/internal/core/events"
	"keel/internal/finance"
	"keel/internal/finance/reports"
	"keel/internal/platform/apperr"
	"keel/internal/platform/clock"
	"keel/internal/platform/db"
)

// 批次修改：find_batch_candidates 依條件建立一份清單（L 代號，成員為連續的 x 代號）並分頁輸出；
// propose_batch_edit 以清單與選取語法建立批次修改草稿，草稿自帶清單全部明細與勾選狀態。
// 清單代號與選取語法不經 ResolveArgs（不是記錄代號），由 refs.SelectMembers 解析。

// FindBatchArgs 是 find_batch_candidates 的參數：條件皆選填、至少一項；帶 list 時讀既有清單的其他頁，不重新查詢。
type FindBatchArgs struct {
	Target          string   `json:"target,omitempty" jsonschema:"目標種類：expense_line（已入帳支出明細）；帶 list 時不用"`
	CategoryIDs     []string `json:"category_ids,omitempty" ref:"c" jsonschema:"消費類型代號（可多個，任一符合），例如 c12；預設只比對指定的分類本身"`
	IncludeChildren bool     `json:"include_children,omitempty" jsonschema:"為 true 時 category_ids 也包含其子分類"`
	TagIDs          []string `json:"tag_ids,omitempty" ref:"c" jsonschema:"標籤代號（可多個，任一符合），例如 c8"`
	From            string   `json:"from,omitempty" jsonschema:"起始日期（含），格式 YYYY-MM-DD；不限區間長度"`
	To              string   `json:"to,omitempty" jsonschema:"結束日期（含），格式 YYYY-MM-DD"`
	Keyword         string   `json:"keyword,omitempty" jsonschema:"比對店家、品項、備註的關鍵字（部分符合、不分大小寫，最多 50 字）"`
	MinAmount       string   `json:"min_amount,omitempty" jsonschema:"金額下限（含），十進位字串，例如 \"200\""`
	MaxAmount       string   `json:"max_amount,omitempty" jsonschema:"金額上限（含），十進位字串"`
	List            string   `json:"list,omitempty" jsonschema:"讀既有清單的其他頁時填清單代號，例如 L3；與 page 一起使用，不重新查詢"`
	Page            int      `json:"page,omitempty" jsonschema:"清單的頁數，從 1 起；沒有 list 時只能是 1"`
}

// FindBatchResult 是候選清單的一頁；0 筆時只有 total。
type FindBatchResult struct {
	List    string     `json:"list,omitempty"`
	Total   int        `json:"total"`
	Pages   int        `json:"pages,omitempty"`
	Page    int        `json:"page,omitempty"`
	Columns []string   `json:"columns,omitempty"`
	Rows    [][]string `json:"rows,omitempty"`
}

// batchColumns 是候選表格的欄位順序；ref 為清單成員代號。
var batchColumns = []string{"ref", "occurred_on", "merchant", "item", "note", "amount", "currency", "category", "tags"}

// batchTarget 是批次修改目前唯一的目標種類。
const batchTarget = "expense_line"

// FindBatchCandidates 查出符合條件的已入帳支出並建立清單，回傳第 1 頁；帶 list 時回傳該清單的第 page 頁。
func (tb *Toolbox) FindBatchCandidates(ctx context.Context, args FindBatchArgs) (FindBatchResult, error) {
	if args.List != "" {
		if len(args.CategoryIDs) > 0 || args.IncludeChildren || len(args.TagIDs) > 0 || args.From != "" || args.To != "" ||
			args.Keyword != "" || args.MinAmount != "" || args.MaxAmount != "" {
			return FindBatchResult{}, apperr.Invalid("list", "帶 list 時只讀該清單的其他頁，不能同時給篩選條件；要換條件請不帶 list 重新查詢")
		}
		return tb.batchPage(ctx, args.List, max(args.Page, 1))
	}
	if args.Target != batchTarget {
		return FindBatchResult{}, apperr.Invalid("target", "目標種類目前只支援 expense_line（已入帳支出明細）")
	}
	if args.Page > 1 {
		return FindBatchResult{}, apperr.Invalid("page", "讀第 2 頁以後要帶 list（清單代號）")
	}
	q := reports.BatchFilter{IncludeChildren: args.IncludeChildren, From: args.From, To: args.To, Keyword: args.Keyword}
	var err error
	if q.CategoryIDs, err = parseIDs("category_ids", args.CategoryIDs); err != nil {
		return FindBatchResult{}, err
	}
	if q.TagIDs, err = parseIDs("tag_ids", args.TagIDs); err != nil {
		return FindBatchResult{}, err
	}
	if q.MinAmount, err = parseAmount("min_amount", args.MinAmount); err != nil {
		return FindBatchResult{}, err
	}
	if q.MaxAmount, err = parseAmount("max_amount", args.MaxAmount); err != nil {
		return FindBatchResult{}, err
	}
	var out FindBatchResult
	err = db.WithUserTx(ctx, tb.Pool, tb.UserID, func(tx pgx.Tx) error {
		ids, total, err := reports.BatchCandidates(ctx, tx, q)
		if err != nil {
			return err
		}
		if ids == nil && total > 0 {
			return refs.ErrTooMany(total)
		}
		info, err := tb.Refs.NewList(ctx, tx, refs.Line, q, ids)
		if err != nil || info.Total == 0 {
			return err
		}
		out, err = tb.listPage(ctx, tx, info, 1)
		return err
	})
	return out, appErr(err)
}

// batchPage 讀既有清單的第 page 頁。
func (tb *Toolbox) batchPage(ctx context.Context, list string, page int) (FindBatchResult, error) {
	var out FindBatchResult
	err := db.WithUserTx(ctx, tb.Pool, tb.UserID, func(tx pgx.Tx) error {
		info, err := tb.Refs.LookupList(ctx, tx, list)
		if err != nil {
			return err
		}
		if info.Kind != refs.Line {
			return apperr.Invalid("list", "清單 "+list+" 不是 find_batch_candidates 建立的清單")
		}
		out, err = tb.listPage(ctx, tx, info, page)
		return err
	})
	return out, appErr(err)
}

// listPage 輸出清單第 page 頁的表格（成員記為已輸出）；已刪除的明細只列代號。
func (tb *Toolbox) listPage(ctx context.Context, tx pgx.Tx, info refs.ListInfo, page int) (FindBatchResult, error) {
	codes, ids, err := tb.Refs.ListPage(ctx, tx, info.Code, page)
	if err != nil {
		return FindBatchResult{}, err
	}
	details, err := reports.ExpenseDetails(ctx, tx, ids)
	if err != nil {
		return FindBatchResult{}, err
	}
	rows := make([][]string, len(codes))
	for i, code := range codes {
		d, ok := details[ids[i]]
		if !ok {
			rows[i] = []string{code, "", "", "", "", "", "", "", ""}
			continue
		}
		rows[i] = []string{code, d.OccurredOn, d.Merchant, d.Item, d.Note, d.Amount.String(), d.Currency, d.Category, strings.Join(d.Tags, "、")}
	}
	return FindBatchResult{List: info.Code, Total: info.Total, Pages: info.Pages, Page: page, Columns: batchColumns, Rows: rows}, nil
}

// ProposeBatchArgs 是 propose_batch_edit 的參數。
type ProposeBatchArgs struct {
	List       string         `json:"list" jsonschema:"find_batch_candidates 建立的清單代號，例如 L3"`
	Selection  string         `json:"selection" jsonschema:"選取的成員代號或範圍，以逗號分隔，例如 \"x101-x140, x145\"；只能用這份清單的代號"`
	Mode       string         `json:"mode,omitempty" jsonschema:"include（預設，只選 selection）或 exclude（全選後排除 selection；selection 為空字串時為全選）"`
	Changes    map[string]any `json:"changes" refdef:"batch_changes" jsonschema:"批次變更（物件），欄位說明見工具描述"`
	OccurredOn string         `json:"occurred_on,omitempty" jsonschema:"提案日期，格式 YYYY-MM-DD；省略時為今天（台北）"`
	Note       string         `json:"note,omitempty" jsonschema:"修改原因，最多 500 字"`
}

// BatchSummary 是批次修改草稿給模型看的精簡內容（不列全部明細）：變更（代號與可讀文字）、
// 總筆數、勾選筆數（不能套用的列不計），以及不能套用的列與原因。
type BatchSummary struct {
	Changes      finance.BatchChanges `json:"changes"`
	ChangeLabels []string             `json:"change_labels"`
	Total        int                  `json:"total"`
	Selected     int                  `json:"selected"`
	Unavailable  []BatchRowReason     `json:"unavailable,omitempty"`
}

// BatchRowReason 是一列不能套用的成員代號與原因。
type BatchRowReason struct {
	Ref    string `json:"ref"`
	Reason string `json:"reason"`
}

// ProposeBatchEdit 建立批次修改草稿：清單的全部明細依清單順序成為候選，selection 選中的勾選；使用者在卡片確認後才套用。
func (tb *Toolbox) ProposeBatchEdit(ctx context.Context, args ProposeBatchArgs) (DraftResult, error) {
	on := args.OccurredOn
	if on == "" {
		on = clock.TodayTaipei(tb.now())
	}
	in, members, err := tb.batchInput(ctx, args.List, args.Selection, args.Mode, args.Changes, on, args.Note)
	if err != nil {
		return DraftResult{}, err
	}
	ev, err := tb.Events.CreateDraft(ctx, tb.UserID, in)
	if err != nil {
		return DraftResult{}, batchError(err, members)
	}
	tb.show(ev.ID)
	return tb.batchResult(ctx, ev, members)
}

// batchInput 解析清單與選取，組出批次修改草稿的輸入；members 是清單成員（依清單順序），供錯誤與結果對回代號。
func (tb *Toolbox) batchInput(ctx context.Context, list, selection, mode string, changes map[string]any, on, note string) (events.CreateInput, []refs.Member, error) {
	if list == "" {
		return events.CreateInput{}, nil, apperr.Invalid("list", "請提供 find_batch_candidates 建立的清單代號")
	}
	var members []refs.Member
	var selected []bool
	err := db.WithUserTx(ctx, tb.Pool, tb.UserID, func(tx pgx.Tx) error {
		info, err := tb.Refs.LookupList(ctx, tx, list)
		if err != nil {
			return err
		}
		if info.Kind != refs.Line {
			return apperr.Invalid("list", "清單 "+list+" 不是 find_batch_candidates 建立的清單")
		}
		members, selected, err = tb.Refs.SelectMembers(ctx, tx, list, selection, mode)
		return err
	})
	if err != nil {
		return events.CreateInput{}, nil, appErr(err)
	}
	cands := make([]finance.BatchCandidate, len(members))
	for i, m := range members {
		cands[i] = finance.BatchCandidate{LineID: m.ID, Selected: selected[i]}
	}
	raw, err := json.Marshal(struct {
		Target     string                   `json:"target"`
		Changes    map[string]any           `json:"changes"`
		Candidates []finance.BatchCandidate `json:"candidates"`
	}{batchTarget, changes, cands})
	if err != nil {
		return events.CreateInput{}, nil, apperr.Invalid("changes", "批次變更格式錯誤")
	}
	return events.CreateInput{Kind: finance.BatchKind, OccurredOn: on, Note: note, Source: tb.source(),
		Payload: map[string]json.RawMessage{"finance": raw}}, members, nil
}

// candidateField 比對批次修改內容中指到某一列的錯誤欄位（candidates[i] 或其下的欄位）。
var candidateField = regexp.MustCompile(`^candidates\[(\d+)\]`)

// batchError 把財務模組的錯誤欄位改成工具參數：指到某一列時改為 selection 並帶出該列的成員代號，
// 其餘去掉 payload.finance 前綴（例如 changes.category_id）。
func batchError(err error, members []refs.Member) error {
	ae, ok := errors.AsType[*apperr.Error](err)
	if !ok {
		return appErr(err)
	}
	if ae.Code != "invalid" {
		return ae
	}
	err = linesError(err, "", "changes")
	if le, ok := errors.AsType[*apperr.Error](err); ok {
		ae = le
	}
	if m := candidateField.FindStringSubmatch(ae.Field); m != nil {
		if i, _ := strconv.Atoi(m[1]); i < len(members) {
			return apperr.Invalid("selection", fmt.Sprintf("%s：%s", members[i].Code, ae.Message))
		}
	}
	return err
}

// batchResult 把寫入後的批次修改草稿整理成給模型的結果（見 summarizeBatch），不能套用的列以清單成員代號表示。
func (tb *Toolbox) batchResult(ctx context.Context, ev events.Event, members []refs.Member) (DraftResult, error) {
	ev, sum, err := tb.summarizeBatch(ctx, ev, func(i int, _ uuid.UUID) string {
		if i < len(members) {
			return members[i].Code
		}
		return ""
	})
	if err != nil {
		return DraftResult{}, err
	}
	return DraftResult{Event: ev, Batch: sum}, nil
}

// summarizeBatch 是批次修改草稿給模型看的唯一形式（propose_batch_edit、replace_draft、get_event 共用）：
// 事件不帶內容（全部明細可能上千列），改附變更（代號與可讀文字）、總筆數、勾選筆數與不能套用的列。
// ref 回傳第 i 列的代號；回傳 UUID 字串時由輸出編碼換成代號。
func (tb *Toolbox) summarizeBatch(ctx context.Context, ev events.Event, ref func(i int, id uuid.UUID) string) (events.Event, *BatchSummary, error) {
	var view struct {
		Changes finance.BatchChanges   `json:"changes"`
		Rows    []finance.BatchRowView `json:"rows"`
	}
	if err := json.Unmarshal(ev.Payload["finance"], &view); err != nil {
		return ev, nil, appErr(err)
	}
	var briefs map[uuid.UUID]finance.BatchBrief
	err := db.WithUserTx(ctx, tb.Pool, tb.UserID, func(tx pgx.Tx) (err error) {
		briefs, err = finance.BatchBriefs(ctx, tx, []uuid.UUID{ev.ID}, strings.TrimSpace)
		return err
	})
	if err != nil {
		return ev, nil, appErr(err)
	}
	sum := &BatchSummary{Changes: view.Changes, ChangeLabels: briefs[ev.ID].Changes, Total: len(view.Rows)}
	for i, r := range view.Rows {
		if r.Selected {
			sum.Selected++
		}
		if !r.Applicable {
			sum.Unavailable = append(sum.Unavailable, BatchRowReason{Ref: ref(i, r.LineID), Reason: r.Reason})
		}
	}
	ev.Payload = nil
	return ev, sum, nil
}
