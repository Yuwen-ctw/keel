// tfda-convert 把食藥署「食品營養成分資料集」轉成嵌入後端的 foods.json.gz。
//
//	go run ./cmd/tfda-convert -in <zip 或 csv> -out internal/diet/tfda/foods.json.gz
package main

import (
	"archive/zip"
	"bytes"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"keel/internal/diet/tfda"
)

func main() {
	in := flag.String("in", "", "輸入檔（ZIP 或 CSV）")
	out := flag.String("out", "internal/diet/tfda/foods.json.gz", "輸出檔")
	flag.Parse()
	if *in == "" {
		fmt.Fprintln(os.Stderr, "必須指定 -in")
		os.Exit(2)
	}
	if err := run(*in, *out); err != nil {
		fmt.Fprintln(os.Stderr, "轉檔失敗：", err)
		os.Exit(1)
	}
}

func run(in, out string) error {
	raw, err := os.ReadFile(in)
	if err != nil {
		return err
	}
	if bytes.HasPrefix(raw, []byte("PK")) {
		if raw, err = firstCSV(raw); err != nil {
			return err
		}
	}
	foods, err := tfda.ParseCSV(bytes.NewReader(raw))
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	if err := tfda.Encode(&buf, foods); err != nil {
		return err
	}
	if err := os.WriteFile(out, buf.Bytes(), 0o644); err != nil {
		return err
	}
	counts := map[string]int{}
	for _, f := range foods {
		counts[f.Category]++
	}
	cats := make([]string, 0, len(counts))
	for c := range counts {
		cats = append(cats, c)
	}
	sort.Strings(cats)
	fmt.Printf("共 %d 筆，%d 個分類，輸出 %s（%d 位元組）\n", len(foods), len(cats), out, buf.Len())
	for _, c := range cats {
		fmt.Printf("  %s：%d\n", c, counts[c])
	}
	return nil
}

// readZipFile 讀出 ZIP 內單一檔案。
func readZipFile(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(rc)
}

// firstCSV 取出 ZIP 內第一個 .csv。
func firstCSV(data []byte) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	for _, f := range zr.File {
		if !strings.EqualFold(".csv", f.Name[max(0, len(f.Name)-4):]) {
			continue
		}
		return readZipFile(f)
	}
	return nil, fmt.Errorf("ZIP 內找不到 .csv")
}
