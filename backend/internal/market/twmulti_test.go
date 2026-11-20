package market

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/shopspring/decimal"
)

type stubTW struct {
	prices []Price
	listed []string
	err    error
}

func (s stubTW) DailyClose(context.Context, []string) ([]Price, []string, error) {
	return s.prices, s.listed, s.err
}

func twPrice(sym string) Price {
	return Price{Market: "TW", Symbol: sym, Date: "2026-11-19", Close: decimal.NewFromInt(1), Source: "x"}
}

func TestTWMulti_MergesPricesAndUnionsListed(t *testing.T) {
	m := TWMulti{Sources: []TWSource{
		stubTW{prices: []Price{twPrice("2330")}, listed: []string{"2330"}},
		stubTW{prices: []Price{twPrice("6488")}, listed: []string{"6488", "00679B"}},
	}}
	got, listed, err := m.DailyClose(context.Background(), []string{"2330", "6488", "00679B"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Symbol != "2330" || got[1].Symbol != "6488" {
		t.Fatalf("got %+v", got)
	}
	if !slices.Equal(listed, []string{"2330", "6488", "00679B"}) {
		t.Fatalf("listed %v", listed)
	}
}

func TestTWMulti_OneSourceFailsStillReturnsOthersWithError(t *testing.T) {
	m := TWMulti{Sources: []TWSource{
		stubTW{prices: []Price{twPrice("2330")}, listed: []string{"2330"}},
		stubTW{err: &HTTPError{Status: 503}},
	}}
	got, listed, err := m.DailyClose(context.Background(), []string{"2330", "6488"})
	var he *HTTPError
	if !errors.As(err, &he) || he.Status != 503 {
		t.Fatalf("err=%v", err)
	}
	if len(got) != 1 || got[0].Symbol != "2330" || !slices.Equal(listed, []string{"2330"}) {
		t.Fatalf("got %+v listed %v", got, listed)
	}
}
