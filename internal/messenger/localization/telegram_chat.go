package localization

import (
	"strings"

	"komarugram/internal/messenger/model"
)

// Format substitutes named Telegram placeholders as data, never as printf syntax.
func (c Catalog) Format(key string, args map[string]string) string {
	return replaceTags(c.T(key), args)
}

// replaceTags puts args in place of their {names} in s, in one pass: what an
// argument says is not looked at. The catalog is asked in every frame, and a
// strings.Replacer made for each call took more than the rest of it.
func replaceTags(s string, args map[string]string) string {
	if len(args) == 0 || !strings.Contains(s, "{") {
		return s
	}
	var b strings.Builder
	for {
		open := strings.IndexByte(s, '{')
		if open < 0 {
			break
		}
		b.WriteString(s[:open])
		s = s[open:]
		if end := strings.IndexByte(s, '}'); end > 0 {
			if v, ok := args[s[1:end]]; ok {
				b.WriteString(v)
				s = s[end+1:]
				continue
			}
		}
		b.WriteByte('{')
		s = s[1:]
	}
	b.WriteString(s)
	return b.String()
}
func (c Catalog) SharedCount(kind model.SharedKind, n int) string {
	return c.Count("shared.count."+string(kind), n, nil)
}
func (c Catalog) SharedEmpty(kind model.SharedKind) string {
	key := "shared.empty." + string(kind)
	if telegramKey(key) != "" {
		return c.T(key)
	}
	return c.T("shared.empty")
}
