package auth

import (
	"errors"
	"strings"
)

// Allowlist 是允許登入的 email 名單，比對時不分大小寫與前後空白。
type Allowlist struct {
	emails map[string]struct{}
}

// ParseAllowlist 解析以逗號分隔的 email 名單；沒有任何有效項目時回錯誤。
func ParseAllowlist(csv string) (Allowlist, error) {
	set := map[string]struct{}{}
	for _, e := range strings.Split(csv, ",") {
		if e = strings.ToLower(strings.TrimSpace(e)); e != "" {
			set[e] = struct{}{}
		}
	}
	if len(set) == 0 {
		return Allowlist{}, errors.New("允許名單是空的")
	}
	return Allowlist{emails: set}, nil
}

// Allows 只有 email 已驗證且在名單內才回 true。
func (a Allowlist) Allows(id Identity) bool {
	if !id.EmailVerified {
		return false
	}
	_, ok := a.emails[strings.ToLower(strings.TrimSpace(id.Email))]
	return ok
}
