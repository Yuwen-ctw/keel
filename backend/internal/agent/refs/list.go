package refs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"keel/internal/platform/apperr"
	"keel/internal/platform/limits"
)

// ListInfo 是新建清單的代號、成員總數與總頁數。
type ListInfo struct {
	Code         string
	Total, Pages int
}

// listKinds 是可以成為清單成員的種類（與 chat.ref_lists.kind 的 CHECK 相同）。
var listKinds = map[Kind]bool{Event: true, Line: true, Meal: true, Food: true, Attachment: true, Record: true}

func pageCount(total int) int { return (total + limits.ListPageRows - 1) / limits.ListPageRows }

// NewList 建立一份清單：配發清單代號，並依 ids 的順序為每個成員配發連續的新代號（尚未輸出）。
// ids 為空時不建立清單，回傳 Total 0；超過清單成員上限時回 invalid 並帶出實際筆數。
func (r *Registry) NewList(ctx context.Context, tx pgx.Tx, kind Kind, filter any, ids []uuid.UUID) (ListInfo, error) {
	if !listKinds[kind] {
		return ListInfo{}, errKind(kind)
	}
	if len(ids) == 0 {
		return ListInfo{}, nil
	}
	if len(ids) > limits.ListMembers {
		return ListInfo{}, apperr.Invalid("", fmt.Sprintf("符合 %s 筆，超過清單上限 %s 筆，請縮小條件",
			limits.Format(len(ids)), limits.Format(limits.ListMembers)))
	}
	var filterJSON *string
	if filter != nil {
		b, err := json.Marshal(filter)
		if err != nil {
			return ListInfo{}, err
		}
		s := string(b)
		filterJSON = &s
	}
	if err := r.lock(ctx, tx); err != nil {
		return ListInfo{}, err
	}
	next, err := r.maxNumbers(ctx, tx)
	if err != nil {
		return ListInfo{}, err
	}
	code := string(List) + strconv.Itoa(next[List]+1)
	if _, err := tx.Exec(ctx,
		`INSERT INTO chat.ref_lists (conversation_id, user_id, code, kind, filter, total) VALUES ($1, $2, $3, $4, $5::jsonb, $6)`,
		r.conv, r.user, code, string(kind), filterJSON, len(ids)); err != nil {
		return ListInfo{}, err
	}
	codes := make([]string, len(ids))
	positions := make([]int32, len(ids))
	for i := range ids {
		codes[i] = string(kind) + strconv.Itoa(next[kind]+1+i)
		positions[i] = int32(i + 1)
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO chat.ref_codes (conversation_id, user_id, code, kind, target, list_code, position)
		 SELECT $1, $2, u.code, $3, u.target, $4, u.position FROM unnest($5::text[], $6::uuid[], $7::int[]) AS u(code, target, position)`,
		r.conv, r.user, string(kind), code, codes, ids, positions); err != nil {
		return ListInfo{}, err
	}
	return ListInfo{Code: code, Total: len(ids), Pages: pageCount(len(ids))}, nil
}

type listRow struct {
	kind       Kind
	total      int
	pagesShown []int32
}

// loadList 讀取清單；清單代號格式錯誤或不存在時回 invalid「代號不存在」，欄位為 list。
func (r *Registry) loadList(ctx context.Context, tx pgx.Tx, list string) (listRow, error) {
	if k, _, ok := parseCode(list); !ok || k != List {
		return listRow{}, apperr.Invalid("list", msgNotFound)
	}
	var l listRow
	var kind string
	err := tx.QueryRow(ctx, `SELECT kind, coalesce(total, 0), pages_shown FROM chat.ref_lists WHERE conversation_id = $1 AND code = $2`,
		r.conv, list).Scan(&kind, &l.total, &l.pagesShown)
	if errors.Is(err, pgx.ErrNoRows) {
		return listRow{}, apperr.Invalid("list", msgNotFound)
	}
	l.kind = Kind(kind)
	return l, err
}

// ListPage 回傳清單第 page 頁（從 1 起）的成員代號與 UUID，並把這些成員與該頁記為已輸出。
func (r *Registry) ListPage(ctx context.Context, tx pgx.Tx, list string, page int) ([]string, []uuid.UUID, error) {
	l, err := r.loadList(ctx, tx, list)
	if err != nil {
		return nil, nil, err
	}
	pages := pageCount(l.total)
	if page < 1 || page > pages {
		return nil, nil, apperr.Invalid("page", fmt.Sprintf("頁數應為 1～%d", pages))
	}
	from, to := (page-1)*limits.ListPageRows+1, page*limits.ListPageRows
	rows, err := tx.Query(ctx,
		`UPDATE chat.ref_codes SET shown = true
		 WHERE conversation_id = $1 AND list_code = $2 AND position BETWEEN $3 AND $4
		 RETURNING code, target, position`, r.conv, list, from, to)
	if err != nil {
		return nil, nil, err
	}
	type member struct {
		code   string
		target uuid.UUID
		pos    int
	}
	var ms []member
	for rows.Next() {
		var m member
		if err := rows.Scan(&m.code, &m.target, &m.pos); err != nil {
			rows.Close()
			return nil, nil, err
		}
		ms = append(ms, m)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	slices.SortFunc(ms, func(a, b member) int { return a.pos - b.pos })
	if _, err := tx.Exec(ctx,
		`UPDATE chat.ref_lists SET pages_shown = array_append(pages_shown, $3)
		 WHERE conversation_id = $1 AND code = $2 AND NOT ($3 = ANY(pages_shown))`, r.conv, list, page); err != nil {
		return nil, nil, err
	}
	codes := make([]string, len(ms))
	ids := make([]uuid.UUID, len(ms))
	for i, m := range ms {
		codes[i], ids[i] = m.code, m.target
	}
	return codes, ids, nil
}

// ExpandSelection 依選取語法回傳清單成員的 UUID（依清單順序）。
// selection 為逗號分隔的成員代號或範圍（x101-x140）；mode 為 include（預設）或 exclude（全選後排除 selection）。
// 清單有未輸出的頁、選取格式錯誤或不屬於清單、選取結果為 0 筆時回 invalid。
func (r *Registry) ExpandSelection(ctx context.Context, tx pgx.Tx, list, selection, mode string) ([]uuid.UUID, error) {
	l, err := r.loadList(ctx, tx, list)
	if err != nil {
		return nil, err
	}
	for p := 1; p <= pageCount(l.total); p++ {
		if !slices.Contains(l.pagesShown, int32(p)) {
			return nil, apperr.Invalid("list", fmt.Sprintf("清單還有第 %d 頁尚未查看", p))
		}
	}
	var exclude bool
	switch mode {
	case "", "include":
	case "exclude":
		exclude = true
	default:
		return nil, apperr.Invalid("mode", "mode 應為 include 或 exclude")
	}

	rows, err := tx.Query(ctx,
		`SELECT code, target FROM chat.ref_codes WHERE conversation_id = $1 AND list_code = $2 ORDER BY position`, r.conv, list)
	if err != nil {
		return nil, err
	}
	var targets []uuid.UUID
	index := map[string]int{}
	for rows.Next() {
		var code string
		var id uuid.UUID
		if err := rows.Scan(&code, &id); err != nil {
			rows.Close()
			return nil, err
		}
		index[code] = len(targets)
		targets = append(targets, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	selected := make([]bool, len(targets))
	for seg := range strings.SplitSeq(selection, ",") {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		// 記錄 ID 參數一律只收代號：含 UUID 的段（UUID 本身有 '-'，會被誤判為範圍）先擋。
		if uuidInText.MatchString(seg) {
			return nil, apperr.Invalid("selection", msgUseCode)
		}
		notMember := apperr.Invalid("selection", fmt.Sprintf("「%s」不屬於清單 %s", seg, list))
		if a, b, isRange := strings.Cut(seg, "-"); isRange {
			a, b = strings.TrimSpace(a), strings.TrimSpace(b)
			badRange := apperr.Invalid("selection", fmt.Sprintf("「%s」範圍格式錯誤", seg))
			ka, _, okA := parseCode(a)
			kb, _, okB := parseCode(b)
			if !okA || !okB || ka != kb {
				return nil, badRange
			}
			ia, inA := index[a]
			ib, inB := index[b]
			if !inA || !inB {
				return nil, notMember
			}
			if ia > ib {
				return nil, badRange
			}
			for i := ia; i <= ib; i++ {
				selected[i] = true
			}
			continue
		}
		if _, _, ok := parseCode(seg); !ok {
			return nil, apperr.Invalid("selection", fmt.Sprintf("「%s」格式錯誤", seg))
		}
		i, in := index[seg]
		if !in {
			return nil, notMember
		}
		selected[i] = true
	}
	var out []uuid.UUID
	for i, id := range targets {
		if selected[i] != exclude {
			out = append(out, id)
		}
	}
	if len(out) == 0 {
		return nil, apperr.Invalid("selection", "選取結果為 0 筆")
	}
	return out, nil
}
