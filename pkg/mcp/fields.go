package mcp

import (
	"fmt"
	"strconv"
)

// Tool arguments arrive as structs of pointers (nil = "not given") and are
// sent to the API as string fields keyed by API name. These helpers do the
// conversion for every tool.

// putStr sets m[k] to *v when v is given.
func putStr(m map[string]string, k string, v *string) {
	if v != nil {
		m[k] = *v
	}
}

// putDec sets m[k] to the decimal string *v when v is given.
func putDec(m map[string]string, k string, v *decimal) {
	if v != nil {
		m[k] = string(*v)
	}
}

// putBool sets m[k] to "true" or "false" when v is given.
func putBool(m map[string]string, k string, v *bool) {
	if v != nil {
		m[k] = strconv.FormatBool(*v)
	}
}

// mergeFields starts a PUT body (a full replace) from the current record:
// each of keys that is set in cur (not null, not "") is copied as a string,
// then changes are applied over it.
func mergeFields(cur map[string]any, keys []string, changes map[string]string) map[string]string {
	body := map[string]string{}
	for _, k := range keys {
		if v := fieldStr(cur, k); v != "" {
			body[k] = v
		}
	}
	for k, v := range changes {
		body[k] = v
	}
	return body
}

// fieldStr is record field k as a string; "" when absent or null.
func fieldStr(rec map[string]any, k string) string {
	if v, ok := rec[k]; ok && v != nil {
		return fmt.Sprint(v)
	}
	return ""
}
