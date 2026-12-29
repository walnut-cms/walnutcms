package request

import (
	"net/url"
	"strings"
)

// BracketParams collects query parameters written as name[key]=value, keyed by
// what is in the brackets. A repeated parameter keeps every value.
func BracketParams(query url.Values, name string) map[string][]string {
	params := make(map[string][]string)
	for param, values := range query {
		key, ok := strings.CutPrefix(param, name+"[")
		if !ok || len(values) == 0 {
			continue
		}
		if key, ok = strings.CutSuffix(key, "]"); ok {
			params[key] = values
		}
	}
	return params
}

// ParseNames splits a comma-separated parameter, dropping blanks. It never
// returns nil.
func ParseNames(raw string) []string {
	names := []string{}
	for _, name := range strings.Split(raw, ",") {
		if name = strings.TrimSpace(name); name != "" {
			names = append(names, name)
		}
	}
	return names
}
