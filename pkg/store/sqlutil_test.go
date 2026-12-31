package store

import (
	"database/sql"
	"testing"
	"time"
)

func TestNullArgs(t *testing.T) {
	s, n := "x", int64(7)
	if nullable[string](nil) != nil || nullable(&s) != "x" || nullable(&n) != int64(7) {
		t.Fatal("nullable: wrong value")
	}
	if nullIfEmpty("") != nil || nullIfEmpty("a") != "a" {
		t.Fatal("nullIfEmpty: wrong value")
	}
	at := time.Date(2026, 1, 2, 10, 4, 5, 600, time.FixedZone("", 7*3600))
	if nullTime(nil) != nil || nullTime(&at) != "2026-01-02T03:04:05Z" {
		t.Fatalf("nullTime(&at) = %v", nullTime(&at))
	}
}

func TestNullScans(t *testing.T) {
	at := time.Date(2026, 1, 2, 10, 4, 5, 0, time.FixedZone("", 7*3600))
	if nullTS(sql.NullTime{}) != nil || *nullTS(sql.NullTime{Time: at, Valid: true}) != "2026-01-02T03:04:05Z" {
		t.Fatal("nullTS: wrong value")
	}
	if timePtr(sql.NullTime{}) != nil || timePtr(sql.NullTime{Time: at, Valid: true}).Location() != time.UTC {
		t.Fatal("timePtr: want nil or a UTC time")
	}
	if strPtr(sql.NullString{}) != nil || *strPtr(sql.NullString{String: "a", Valid: true}) != "a" {
		t.Fatal("strPtr: wrong value")
	}
	if int64Ptr(sql.NullInt64{}) != nil || *int64Ptr(sql.NullInt64{Int64: 3, Valid: true}) != 3 {
		t.Fatal("int64Ptr: wrong value")
	}
}
