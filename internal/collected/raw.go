package collected

import "encoding/json"

// RawText is a log value copied verbatim, read as a string; anything that
// is not a JSON string reads as "".
func RawText(raw json.RawMessage) string {
	if len(raw) == 0 || raw[0] != '"' {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}
