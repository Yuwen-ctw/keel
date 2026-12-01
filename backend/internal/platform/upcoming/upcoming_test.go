package upcoming

import (
	"net/url"
	"testing"

	"keel/internal/platform/apperr"
)

func TestParse(t *testing.T) {
	cases := []struct {
		name  string
		query string
		want  Params
		field string // 非空表示預期錯誤的欄位
	}{
		{"空", "", Params{}, ""},
		{"false", "upcoming=false", Params{Mode: Off}, ""},
		{"0", "upcoming=0", Params{Mode: Off}, ""},
		{"true", "upcoming=true", Params{Mode: With}, ""},
		{"1", "upcoming=1", Params{Mode: With}, ""},
		{"only", "upcoming=only", Params{Mode: Only}, ""},
		{"範圍", "upcoming=1&upcoming_from=2026-12-05&upcoming_to=2026-12-10", Params{Mode: With, From: "2026-12-05", To: "2026-12-10"}, ""},
		{"mode 錯誤", "upcoming=yes", Params{}, "upcoming"},
		{"from 格式錯", "upcoming_from=11/26", Params{}, "upcoming_from"},
		{"to 格式錯", "upcoming_to=2026-13-01", Params{}, "upcoming_to"},
		{"from 晚於 to", "upcoming_from=2026-12-10&upcoming_to=2026-12-05", Params{}, "upcoming_from"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v, _ := url.ParseQuery(c.query)
			got, err := Parse(v)
			if c.field != "" {
				ae, ok := err.(*apperr.Error)
				if !ok || ae.Code != "invalid" || ae.Field != c.field {
					t.Fatalf("want invalid on %s, got %v", c.field, err)
				}
				return
			}
			if err != nil || got != c.want {
				t.Fatalf("got %+v %v, want %+v", got, err, c.want)
			}
		})
	}
}

func TestBounds(t *testing.T) {
	const today = "2026-12-01"
	cases := []struct {
		name     string
		p        Params
		from, to string
		empty    bool
	}{
		{"無範圍", Params{}, "2026-12-02", "", false},
		{"To 為今天", Params{To: "2026-12-01"}, "", "", true},
		{"To 早於今天", Params{To: "2026-11-20"}, "", "", true},
		{"From 早於今天", Params{From: "2026-11-01", To: "2026-12-31"}, "2026-12-02", "2026-12-31", false},
		{"From 為今天", Params{From: "2026-12-01"}, "2026-12-02", "", false},
		{"From 在未來", Params{From: "2026-12-10"}, "2026-12-10", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			from, to, empty := c.p.Bounds(today)
			if empty != c.empty || (!empty && (from != c.from || to != c.to)) {
				t.Fatalf("got (%q, %q, %v), want (%q, %q, %v)", from, to, empty, c.from, c.to, c.empty)
			}
		})
	}
}
