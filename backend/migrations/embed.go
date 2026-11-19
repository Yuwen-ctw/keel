// Package migrations 內嵌所有 goose migration。
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
