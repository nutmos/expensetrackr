package mcp

import (
	"maps"
	"testing"
)

func TestPutHelpers(t *testing.T) {
	s, d, b := "x", decimal("1.50"), false
	m := map[string]string{}
	putStr(m, "s", &s)
	putStr(m, "s_nil", nil)
	putDec(m, "d", &d)
	putDec(m, "d_nil", nil)
	putBool(m, "b", &b)
	putBool(m, "b_nil", nil)
	want := map[string]string{"s": "x", "d": "1.50", "b": "false"}
	if !maps.Equal(m, want) {
		t.Fatalf("got %v, want %v", m, want)
	}
}

func TestMergeFields(t *testing.T) {
	cur := map[string]any{"name": "Cash", "note": "", "debt": nil, "amount": 12.5, "other": "skip"}
	got := mergeFields(cur, []string{"name", "note", "debt", "amount", "missing"}, map[string]string{"name": "Wallet", "note": ""})
	want := map[string]string{"name": "Wallet", "note": "", "amount": "12.5"}
	if !maps.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
