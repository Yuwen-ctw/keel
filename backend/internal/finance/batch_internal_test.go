package finance

import (
	"reflect"
	"testing"

	"github.com/google/uuid"

	"keel/internal/platform/inputdef"
)

// 註冊表的參數定義與 BatchChanges 的 JSON 欄位一致，且都是分類代號（c）。
func TestBatchChangesDefMatchesStruct(t *testing.T) {
	inputdef.CheckMatches(t, BatchChangesDef, reflect.TypeOf(BatchChanges{}))
	var got []string
	for _, p := range BatchChangesDef.IDPaths() {
		got = append(got, p.String()+"="+BatchChangesDef.RefAt(p))
	}
	want := []string{"category_id=c", "add_tag_ids[*]=c", "remove_tag_ids[*]=c"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Ref = %v，應為 %v", got, want)
	}
}

func TestBatchLabel(t *testing.T) {
	life, eatOut, late, keep := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	names := map[uuid.UUID]string{life: "生活/吃", eatOut: "外食", late: "宵夜", keep: "保留"}
	name := func(id uuid.UUID) string { return names[id] }
	got := batchLabel(name, BatchChanges{CategoryID: &life, AddTagIDs: []uuid.UUID{eatOut, keep}, RemoveTagIDs: []uuid.UUID{late}})
	if want := "消費類型 → 生活/吃 ・ 加上標籤 外食、保留 ・ 移除標籤 宵夜"; got != want {
		t.Errorf("label = %q，應為 %q", got, want)
	}
	if got := batchLabel(name, BatchChanges{RemoveTagIDs: []uuid.UUID{late}}); got != "移除標籤 宵夜" {
		t.Errorf("label = %q", got)
	}
}

// 依註冊表計算實際變更：已是目標分類、已有的標籤、沒有的標籤都不算變更，其他標籤保留且順序不變。
func TestDiffBatchRow(t *testing.T) {
	food, life, a, b, c := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	row := ExpenseRow{Line: ExpenseInput{CategoryID: food, TagIDs: []uuid.UUID{a, b}}}

	merged, set := diffBatchRow(row, BatchChanges{CategoryID: &life, AddTagIDs: []uuid.UUID{c, a}, RemoveTagIDs: []uuid.UUID{b}})
	if merged.CategoryID != life || !reflect.DeepEqual(merged.TagIDs, []uuid.UUID{a, c}) || len(set) != 2 {
		t.Errorf("merged %+v set %v", merged, set)
	}
	if !reflect.DeepEqual(row.Line.TagIDs, []uuid.UUID{a, b}) {
		t.Errorf("原內容被改動：%v", row.Line.TagIDs)
	}
	_, set = diffBatchRow(row, BatchChanges{CategoryID: &food, AddTagIDs: []uuid.UUID{a}, RemoveTagIDs: []uuid.UUID{c}})
	if len(set) != 0 {
		t.Errorf("沒有實際變化卻有變更：%v", set)
	}
}
