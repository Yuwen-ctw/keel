package market

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

// TWMulti 依序查詢多個台股來源（上市、上櫃），合併價格並取 listed 聯集。
// 部分來源失敗時仍回傳其他來源的結果，並回傳包含失敗來源的錯誤。
type TWMulti struct{ Sources []TWSource }

func (m TWMulti) DailyClose(ctx context.Context, symbols []string) ([]Price, []string, error) {
	var prices []Price
	var listed []string
	var errs []error
	for i, s := range m.Sources {
		ps, l, err := s.DailyClose(ctx, symbols)
		if err != nil {
			errs = append(errs, fmt.Errorf("來源 %d: %w", i, err))
			continue
		}
		prices = append(prices, ps...)
		for _, sym := range l {
			if !slices.Contains(listed, sym) {
				listed = append(listed, sym)
			}
		}
	}
	return prices, listed, errors.Join(errs...)
}
