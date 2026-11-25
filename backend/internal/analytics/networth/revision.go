package networth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/shopspring/decimal"

	"keel/internal/core/events"
	"keel/internal/platform/apperr"
)

// 快照修正：使用者確認後，以目前已入帳資料的重算結果改寫一筆排程計算的月底淨值快照。
// 事件類型為 snapshot_revision，payload 的 key 為 analytics；輸入只有日期，數字一律由程式重算。

const (
	// ModuleName 是事件 payload 中分析層資料的 key。
	ModuleName = "analytics"
	// KindRevision 是快照修正的事件類型。
	KindRevision = "snapshot_revision"
	// snapshotScale 是快照金額保存的小數位數。
	snapshotScale = 4
)

// State 是快照的內容：淨值與組成項目（依順序）。
type State struct {
	NetWorth decimal.Decimal `json:"net_worth"`
	Items    []Item          `json:"items"`
}

// ItemDiff 是一個組成項目的差異；只出現在一邊的項目，另一邊為 nil。
type ItemDiff struct {
	Label     string           `json:"label"`
	AccountID *uuid.UUID       `json:"account_id"`
	Before    *decimal.Decimal `json:"before"`
	After     *decimal.Decimal `json:"after"`
	Change    decimal.Decimal  `json:"change"`
}

// Revision 是快照修正草稿的內容：修正前（草稿產生時的快照）、修正後（重算結果）與差異。
type Revision struct {
	Date   string          `json:"date"`
	Before State           `json:"before"`
	After  State           `json:"after"`
	Change decimal.Decimal `json:"change"`
	Diff   []ItemDiff      `json:"diff"`
}

// revisionInput 是寫入草稿時接受的 payload；before、after、diff、change 為讀回的內容，寫入時忽略。
type revisionInput struct {
	Date   string          `json:"date"`
	Before json.RawMessage `json:"before"`
	After  json.RawMessage `json:"after"`
	Change json.RawMessage `json:"change"`
	Diff   json.RawMessage `json:"diff"`
}

// RevisionModule 把快照修正掛進事件生命週期。
type RevisionModule struct{ Valuer Valuer }

var _ events.Module = RevisionModule{}

func (RevisionModule) Name() string { return ModuleName }

func emptyPayload(p json.RawMessage) bool {
	t := bytes.TrimSpace(p)
	return len(t) == 0 || bytes.Equal(t, []byte("null"))
}

// WriteDraft 整份替換該事件的快照修正：只有 snapshot_revision 事件可以（且必須）帶日期。
// 該日必須有排程計算的快照，重算必須完整且與快照不同。
func (m RevisionModule) WriteDraft(ctx context.Context, tx pgx.Tx, uid, eventID uuid.UUID, kind string, payload json.RawMessage) error {
	if kind != KindRevision {
		if !emptyPayload(payload) {
			return apperr.Invalid("payload", "只有快照修正事件可以包含分析層資料")
		}
		_, err := tx.Exec(ctx, `DELETE FROM analytics.snapshot_revisions WHERE event_id=$1`, eventID)
		return err
	}
	if emptyPayload(payload) {
		return apperr.Invalid("date", "請指定要修正的月底快照日期")
	}
	var in revisionInput
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return apperr.Invalid("payload", "快照修正格式錯誤")
	}
	if _, err := validDate("date", in.Date); err != nil {
		return err
	}
	var snapID uuid.UUID
	var source string
	err := tx.QueryRow(ctx, `SELECT id, source FROM analytics.net_worth_snapshots WHERE date=$1::date`, in.Date).Scan(&snapID, &source)
	if errors.Is(err, pgx.ErrNoRows) {
		return apperr.Invalid("date", "該日沒有月底淨值快照")
	}
	if err != nil {
		return err
	}
	if source != SourceComputed {
		return apperr.Invalid("date", "Excel 匯入的快照沒有明細，無法重算")
	}
	var beforeRaw []byte
	if err := tx.QueryRow(ctx, `SELECT analytics.snapshot_state($1)`, snapID).Scan(&beforeRaw); err != nil {
		return err
	}
	var before State
	if err := json.Unmarshal(beforeRaw, &before); err != nil {
		return err
	}
	after, incomplete, err := m.recompute(ctx, tx, in.Date)
	if err != nil {
		return err
	}
	if incomplete {
		return apperr.Invalid("date", "該日缺價格或匯率，無法重算")
	}
	if stateEqual(before, after) {
		return apperr.Invalid("date", "重算結果與目前快照相同，不需要修正")
	}
	afterRaw, err := json.Marshal(after)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM analytics.snapshot_revisions WHERE event_id=$1`, eventID); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO analytics.snapshot_revisions (user_id, event_id, snapshot_id, date, before, after)
VALUES ($1, $2, $3, $4::date, $5, $6)`, uid, eventID, snapID, in.Date, beforeRaw, afterRaw)
	return err
}

// recompute 以目前已入帳的資料重算 date 的淨值，組成項目與排程產生快照的方式相同。
// 金額四捨五入到 4 位小數，與快照欄位（numeric(18,4)）保存的精度一致，才能與快照比較。
func (m RevisionModule) recompute(ctx context.Context, tx pgx.Tx, date string) (State, bool, error) {
	nw, err := m.Valuer.ComputeNetWorth(ctx, tx, date)
	if err != nil {
		return State{}, false, err
	}
	items := itemsFromNetWorth(nw)
	for i := range items {
		items[i].AmountTWD = items[i].AmountTWD.Round(snapshotScale)
	}
	return State{NetWorth: nw.NetWorth.Round(snapshotScale), Items: items}, nw.Incomplete, nil
}

type revisionRow struct {
	id            uuid.UUID
	date          string
	before, after State
}

// readRevision 讀取事件的快照修正；沒有時回傳 nil。
func readRevision(ctx context.Context, tx pgx.Tx, eventID uuid.UUID) (*revisionRow, error) {
	var r revisionRow
	var b, a []byte
	err := tx.QueryRow(ctx, `SELECT id, to_char(date, 'YYYY-MM-DD'), before, after FROM analytics.snapshot_revisions WHERE event_id=$1`,
		eventID).Scan(&r.id, &r.date, &b, &a)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &r.before); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(a, &r.after); err != nil {
		return nil, err
	}
	return &r, nil
}

// ReadDraft 回傳快照修正的修正前、修正後與差異；不是快照修正事件時回傳 nil。
func (RevisionModule) ReadDraft(ctx context.Context, tx pgx.Tx, eventID uuid.UUID) (json.RawMessage, error) {
	r, err := readRevision(ctx, tx, eventID)
	if err != nil || r == nil {
		return nil, err
	}
	return json.Marshal(Revision{
		Date: r.date, Before: r.before, After: r.after,
		Change: r.after.NetWorth.Sub(r.before.NetWorth),
		Diff:   diffItems(r.before.Items, r.after.Items),
	})
}

// Validate 在確認前再重算一次：結果必須與草稿的修正後相同，確保寫入的就是使用者看到的數字。
func (m RevisionModule) Validate(ctx context.Context, tx pgx.Tx, _ uuid.UUID, ev events.Event) error {
	if ev.Kind != KindRevision {
		return nil
	}
	r, err := readRevision(ctx, tx, ev.ID)
	if err != nil {
		return err
	}
	if r == nil {
		return apperr.Invalid("date", "快照修正缺少內容")
	}
	now, incomplete, err := m.recompute(ctx, tx, r.date)
	if err != nil {
		return err
	}
	if incomplete || !stateEqual(now, r.after) {
		return apperr.Conflict("草稿產生後資料有變動，請重新產生快照修正")
	}
	return nil
}

// OnConfirm 以資料庫函式改寫快照；快照已被改寫或不可修正時回 conflict。
func (RevisionModule) OnConfirm(ctx context.Context, tx pgx.Tx, _ uuid.UUID, ev events.Event) error {
	if ev.Kind != KindRevision {
		return nil
	}
	r, err := readRevision(ctx, tx, ev.ID)
	if err != nil {
		return err
	}
	if r == nil {
		return apperr.Invalid("date", "快照修正缺少內容")
	}
	_, err = tx.Exec(ctx, `SELECT analytics.apply_snapshot_revision($1)`, r.id)
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "55000" {
		return apperr.Conflict("快照已被改寫，請重新產生快照修正")
	}
	return err
}

// stateEqual 比較淨值與組成項目（名稱、帳戶、金額，依順序）。
func stateEqual(a, b State) bool {
	if !a.NetWorth.Equal(b.NetWorth) || len(a.Items) != len(b.Items) {
		return false
	}
	for i := range a.Items {
		x, y := a.Items[i], b.Items[i]
		if x.Label != y.Label || !x.AmountTWD.Equal(y.AmountTWD) || !sameAccount(x.AccountID, y.AccountID) {
			return false
		}
	}
	return true
}

func sameAccount(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// itemKey 以帳戶配對組成項目；沒有帳戶的項目以名稱配對。
func itemKey(it Item) string {
	if it.AccountID != nil {
		return "a:" + it.AccountID.String()
	}
	return "l:" + it.Label
}

// diffItems 列出有差異的組成項目：依修正後的順序，再接只在修正前出現的項目。
func diffItems(before, after []Item) []ItemDiff {
	out := []ItemDiff{}
	old := map[string]Item{}
	for _, it := range before {
		old[itemKey(it)] = it
	}
	seen := map[string]bool{}
	for _, it := range after {
		k := itemKey(it)
		seen[k] = true
		a := it.AmountTWD
		d := ItemDiff{Label: it.Label, AccountID: it.AccountID, After: &a, Change: a}
		if b, ok := old[k]; ok {
			bv := b.AmountTWD
			d.Before, d.Change = &bv, a.Sub(bv)
			if d.Change.IsZero() && b.Label == it.Label {
				continue
			}
		}
		out = append(out, d)
	}
	for _, it := range before {
		if k := itemKey(it); !seen[k] {
			b := it.AmountTWD
			out = append(out, ItemDiff{Label: it.Label, AccountID: it.AccountID, Before: &b, Change: b.Neg()})
		}
	}
	return out
}
