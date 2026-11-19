package recurring

import "time"

// NextOn 回傳 from 往後加 everyMonths 個月的日期，日取 min(anchorDay, 該月天數)。
// from 不是 YYYY-MM-DD 時回傳空字串。
func NextOn(anchorDay, everyMonths int, from string) string {
	d, err := time.Parse(time.DateOnly, from)
	if err != nil {
		return ""
	}
	// 以該月 1 日推算，避免 time.AddDate 在月底溢位到下個月。
	first := time.Date(d.Year(), d.Month()+time.Month(everyMonths), 1, 0, 0, 0, 0, time.UTC)
	last := first.AddDate(0, 1, -1).Day()
	day := min(anchorDay, last)
	return time.Date(first.Year(), first.Month(), day, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
}
