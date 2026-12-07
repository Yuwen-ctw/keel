package agent_test

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"keel/internal/platform/testdb"
)

// 真模型評估的工具參數比對（不需模型與資料庫，放在非 live 檔讓一般測試會執行）。

var quotedCode = regexp.MustCompile(`"[caiexmfprL][1-9][0-9]*"`)

// expandCodes 把 s（工具參數的 JSON 文字）中整個字串值為代號者換成 UUID；找不到的代號保持原樣。
func expandCodes(s string, resolve func(string) (uuid.UUID, bool)) string {
	return quotedCode.ReplaceAllStringFunc(s, func(m string) string {
		if id, ok := resolve(m[1 : len(m)-1]); ok {
			return `"` + id.String() + `"`
		}
		return m
	})
}

// withResolved 回傳每筆參數後面附上換成 UUID 的版本，讓期望字串寫代號或 UUID 都能比對。
func withResolved(args map[string][]string, resolve func(string) (uuid.UUID, bool)) map[string][]string {
	out := make(map[string][]string, len(args))
	for name, list := range args {
		for _, a := range list {
			out[name] = append(out[name], a+"\n"+expandCodes(a, resolve))
		}
	}
	return out
}

// checkArgMaps 檢查 args_contain（至少一次呼叫的參數含每個字串）與 args_not_contain（任何一次都不得包含），
// 回傳未通過的原因（依工具名稱排序）。比對是子字串：期望的代號要帶引號（如 "c3"），否則 c3 會配到 c30。
func checkArgMaps(contain, notContain, args map[string][]string) []string {
	var why []string
	for _, name := range slices.Sorted(maps.Keys(contain)) {
		for _, want := range contain[name] {
			if !slices.ContainsFunc(args[name], func(a string) bool { return strings.Contains(a, want) }) {
				why = append(why, fmt.Sprintf("%s 參數缺少 %q", name, want))
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(notContain)) {
		for _, bad := range notContain[name] {
			if slices.ContainsFunc(args[name], func(a string) bool { return strings.Contains(a, bad) }) {
				why = append(why, fmt.Sprintf("%s 參數不得包含 %q", name, bad))
			}
		}
	}
	return why
}

func TestCheckArgMaps(t *testing.T) {
	contain := map[string][]string{"propose_settings_change": {"food_update"}}
	not := map[string][]string{"propose_settings_change": {"food_archive"}}
	const miss = `propose_settings_change 參數缺少 "food_update"`
	ok := map[string][]string{"propose_settings_change": {`{"ops":[{"op":"food_update"}]}`}}
	testdb.Require(t, len(checkArgMaps(contain, not, ok)) == 0, "ok: %v", checkArgMaps(contain, not, ok))
	missing := map[string][]string{"propose_settings_change": {`{"ops":[{"op":"food_create"}]}`}}
	testdb.Require(t, slices.Equal(checkArgMaps(contain, not, missing), []string{miss}), "missing: %v", checkArgMaps(contain, not, missing))
	testdb.Require(t, slices.Equal(checkArgMaps(contain, not, nil), []string{miss}), "not called")
	both := map[string][]string{"propose_settings_change": {`{"op":"food_archive"}`, `{"op":"food_update"}`}}
	testdb.Require(t, slices.Equal(checkArgMaps(contain, not, both), []string{`propose_settings_change 參數不得包含 "food_archive"`}), "both: %v", checkArgMaps(contain, not, both))
}

func TestExpandCodes(t *testing.T) {
	id := uuid.MustParse("11111111-1111-1111-1111-111111111111")
	resolve := func(c string) (uuid.UUID, bool) { return id, c == "c3" }
	got := expandCodes(`{"category_id":"c3","note":"c3 好","x":"c4","id":"f12abc"}`, resolve)
	want := `{"category_id":"` + id.String() + `","note":"c3 好","x":"c4","id":"f12abc"}`
	testdb.Require(t, got == want, "expandCodes: %s", got)

	args := withResolved(map[string][]string{"t": {`{"a":"c3"}`}}, resolve)
	contain := map[string][]string{"t": {`"c3"`, id.String()}}
	testdb.Require(t, len(checkArgMaps(contain, map[string][]string{"t": {"c4"}}, args)) == 0, "代號或 UUID 皆可")
}

// 期望的代號帶引號，"c3" 不會配到 "c30"。
func TestCheckArgMapsQuotedCode(t *testing.T) {
	args := map[string][]string{"t": {`{"category_id":"c30"}`}}
	testdb.Require(t, len(checkArgMaps(map[string][]string{"t": {`"c3"`}}, nil, args)) == 1, "帶引號的 c3 不應配到 c30")
	testdb.Require(t, len(checkArgMaps(nil, map[string][]string{"t": {`"c3"`}}, args)) == 0, "不得包含 c3 不應誤判 c30")
	testdb.Require(t, len(checkArgMaps(map[string][]string{"t": {`"c30"`}}, nil, args)) == 0, "c30 應配到")
}
