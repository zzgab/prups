package main

import (
	"reflect"
	"sort"
	"testing"
	"time"
)

func TestParseDurationSpec(t *testing.T) {
	valid := []struct {
		input string
		want  DurationSpec
	}{
		{"0h", DurationSpec{0, "h"}},
		{"8h", DurationSpec{8, "h"}},
		{"1d", DurationSpec{1, "d"}},
		{"4w", DurationSpec{4, "w"}},
		{"12m", DurationSpec{12, "m"}},
		{"120y", DurationSpec{120, "y"}},
		{"  7d  ", DurationSpec{7, "d"}},
	}

	for _, tc := range valid {
		got, err := parseDurationSpec(tc.input)
		if err != nil {
			t.Errorf("parseDurationSpec(%q) unexpected error: %v", tc.input, err)
			continue
		}
		if got != tc.want {
			t.Errorf("parseDurationSpec(%q) = %+v, want %+v", tc.input, got, tc.want)
		}
	}

	invalid := []string{"", "-5d", "10s", "5", "d", "1.5h", "10d:20d"}
	for _, bad := range invalid {
		if _, err := parseDurationSpec(bad); err == nil {
			t.Errorf("parseDurationSpec(%q) expected error, got nil", bad)
		}
	}
}

func TestSubtractSpecAndMonthClipping(t *testing.T) {
	loc := time.UTC

	// March 31 minus 1 month should clip to Feb 28 (non-leap year 2026)
	mar31 := time.Date(2026, 3, 31, 0, 0, 0, 0, loc)
	gotNonLeap := subtractSpec(mar31, DurationSpec{1, "m"})
	wantNonLeap := time.Date(2026, 2, 28, 0, 0, 0, 0, loc)
	if !gotNonLeap.Equal(wantNonLeap) {
		t.Errorf("March 31 2026 - 1m = %v, want %v", gotNonLeap, wantNonLeap)
	}

	// March 31 minus 1 month in leap year 2024 should clip to Feb 29
	mar31Leap := time.Date(2024, 3, 31, 0, 0, 0, 0, loc)
	gotLeap := subtractSpec(mar31Leap, DurationSpec{1, "m"})
	wantLeap := time.Date(2024, 2, 29, 0, 0, 0, 0, loc)
	if !gotLeap.Equal(wantLeap) {
		t.Errorf("March 31 2024 - 1m = %v, want %v", gotLeap, wantLeap)
	}

	// Feb 29 2024 minus 1 year should clip to Feb 28 2023
	feb29 := time.Date(2024, 2, 29, 0, 0, 0, 0, loc)
	gotYear := subtractSpec(feb29, DurationSpec{1, "y"})
	wantYear := time.Date(2023, 2, 28, 0, 0, 0, 0, loc)
	if !gotYear.Equal(wantYear) {
		t.Errorf("Feb 29 2024 - 1y = %v, want %v", gotYear, wantYear)
	}

	// Zero duration should return identical timestamp
	if gotZero := subtractSpec(mar31, DurationSpec{0, "h"}); !gotZero.Equal(mar31) {
		t.Errorf("subtractSpec with 0h = %v, want %v", gotZero, mar31)
	}
}

func TestParseRangesChainingAndSorting(t *testing.T) {
	loc := time.UTC
	midnight := time.Date(2026, 12, 31, 0, 0, 0, 0, loc)

	// Intentionally pass out-of-order rules to verify sorting from newest to oldest
	rules, err := parseRanges("1w:4w, 8h:1d, 1d:7d", midnight)
	if err != nil {
		t.Fatalf("parseRanges failed: %v", err)
	}
	if len(rules) != 3 {
		t.Fatalf("expected 3 rules, got %d", len(rules))
	}

	// Rule 0: 8h:1d -> [Dec 30 00:00, Dec 31 00:00)
	if rules[0].String() != "8h:1d" || !rules[0].End.Equal(midnight) || !rules[0].Start.Equal(midnight.AddDate(0, 0, -1)) {
		t.Errorf("unexpected rule[0]: %+v", rules[0])
	}

	// Rule 1: 1d:7d -> [Dec 24 00:00, Dec 30 00:00)
	if rules[1].String() != "1d:7d" || !rules[1].End.Equal(rules[0].Start) || !rules[1].Start.Equal(midnight.AddDate(0, 0, -7)) {
		t.Errorf("unexpected rule[1]: %+v", rules[1])
	}

	// Rule 2: 1w:4w -> [Dec 03 00:00, Dec 24 00:00)
	if rules[2].String() != "1w:4w" || !rules[2].End.Equal(rules[1].Start) || !rules[2].Start.Equal(midnight.AddDate(0, 0, -28)) {
		t.Errorf("unexpected rule[2]: %+v", rules[2])
	}

	// Invalid range strings
	for _, bad := range []string{"", "8h", "8h:0d", "8h:1d:2d", "bad:1d"} {
		if _, err := parseRanges(bad, midnight); err == nil {
			t.Errorf("parseRanges(%q) expected error, got nil", bad)
		}
	}
}

func TestExtractTimestampLenient(t *testing.T) {
	loc := time.UTC

	cases := []struct {
		path    string
		pattern string
		want    time.Time
	}{
		{
			path:    "/var/backups/mariadb/2025/prod_db01_2026-12-31_14-30-05.sql.gz",
			pattern: "%Y-%m-%d_%H-%M-%S",
			want:    time.Date(2026, 12, 31, 14, 30, 5, 0, loc),
		},
		{
			path:    "/backups/9999/dump-20261230-0815.sql.zst",
			pattern: "20060102-1504",
			want:    time.Date(2026, 12, 30, 8, 15, 0, 0, loc),
		},
		{
			// Embedded false-positive digits before actual valid date
			path:    "/backups/db_9999-99-99_2026-05-10_03-00-00.sql",
			pattern: "%Y-%m-%d_%H-%M-%S",
			want:    time.Date(2026, 5, 10, 3, 0, 0, 0, loc),
		},
	}

	for _, tc := range cases {
		layout, re, err := buildLayoutAndRegex(tc.pattern)
		if err != nil {
			t.Fatalf("buildLayoutAndRegex(%q) failed: %v", tc.pattern, err)
		}
		got, err := extractTimestamp(tc.path, layout, re, loc)
		if err != nil {
			t.Errorf("extractTimestamp(%q, %q) unexpected error: %v", tc.path, tc.pattern, err)
			continue
		}
		if !got.Equal(tc.want) {
			t.Errorf("extractTimestamp(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}

	// Should ignore timestamp only present in parent directory name
	layout, re, _ := buildLayoutAndRegex("%Y-%m-%d")
	if _, err := extractTimestamp("/backups/2026-12-31/latest.sql.gz", layout, re, loc); err == nil {
		t.Errorf("expected error when timestamp is only in directory path and not basename")
	}
}

// evaluatePrune mirrors the core retention decision loop for deterministic unit testing.
func evaluatePrune(files []BackupFile, rulesStr string, midnight time.Time) ([]string, error) {
	rules, err := parseRanges(rulesStr, midnight)
	if err != nil {
		return nil, err
	}

	sorted := append([]BackupFile(nil), files...)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].Timestamp.After(sorted[j].Timestamp)
	})

	keptInBucket := make([]map[string]BackupFile, len(rules))
	for i := range rules {
		keptInBucket[i] = make(map[string]BackupFile)
	}

	var pruned []string
	for idx, f := range sorted {
		keep := false
		if idx == 0 || !f.Timestamp.Before(midnight) {
			keep = true
		} else {
			for i, r := range rules {
				if !f.Timestamp.Before(r.Start) && f.Timestamp.Before(r.End) {
					if r.Step.Value == 0 {
						keep = true
					} else {
						bKey := bucketKey(f.Timestamp, r, midnight)
						if _, exists := keptInBucket[i][bKey]; !exists {
							keptInBucket[i][bKey] = f
							keep = true
						}
					}
					break
				}
			}
		}
		if !keep {
			pruned = append(pruned, f.Path)
		}
	}
	return pruned, nil
}

func TestRetentionScheduleEndToEnd(t *testing.T) {
	loc := time.UTC
	midnight := time.Date(2026, 12, 31, 0, 0, 0, 0, loc)
	rulesStr := "8h:1d,1d:7d,1w:4w,1m:120y"

	files := []BackupFile{
		// Today (Dec 31): ALL kept
		{Path: "today_14.sql", Timestamp: time.Date(2026, 12, 31, 14, 0, 0, 0, loc)},
		{Path: "today_08.sql", Timestamp: time.Date(2026, 12, 31, 8, 0, 0, 0, loc)},
		{Path: "today_00.sql", Timestamp: time.Date(2026, 12, 31, 0, 0, 0, 0, loc)},

		// Yesterday (Dec 30, 8h:1d): 3 buckets -> [16:00..24:00), [08:00..16:00), [00:00..08:00)
		{Path: "yest_22_keep.sql", Timestamp: time.Date(2026, 12, 30, 22, 0, 0, 0, loc)},
		{Path: "yest_18_prune.sql", Timestamp: time.Date(2026, 12, 30, 18, 0, 0, 0, loc)},
		{Path: "yest_14_keep.sql", Timestamp: time.Date(2026, 12, 30, 14, 0, 0, 0, loc)},
		{Path: "yest_10_prune.sql", Timestamp: time.Date(2026, 12, 30, 10, 0, 0, 0, loc)},
		{Path: "yest_06_keep.sql", Timestamp: time.Date(2026, 12, 30, 6, 0, 0, 0, loc)},
		{Path: "yest_02_prune.sql", Timestamp: time.Date(2026, 12, 30, 2, 0, 0, 0, loc)},

		// Prior 7 days (Dec 27, 1d:7d): keep 1 per day
		{Path: "d4_20_keep.sql", Timestamp: time.Date(2026, 12, 27, 20, 0, 0, 0, loc)},
		{Path: "d4_04_prune.sql", Timestamp: time.Date(2026, 12, 27, 4, 0, 0, 0, loc)},

		// Prior 4 weeks (Dec 15 & Dec 14 in same 7d bucket from midnight, 1w:4w): keep newest
		{Path: "w2_dec15_keep.sql", Timestamp: time.Date(2026, 12, 15, 12, 0, 0, 0, loc)},
		{Path: "w2_dec14_prune.sql", Timestamp: time.Date(2026, 12, 14, 12, 0, 0, 0, loc)},

		// Older than 4 weeks (Nov 25 & Nov 05 in same month, 1m:120y): keep newest in Nov
		{Path: "nov25_keep.sql", Timestamp: time.Date(2026, 11, 25, 12, 0, 0, 0, loc)},
		{Path: "nov05_prune.sql", Timestamp: time.Date(2026, 11, 5, 12, 0, 0, 0, loc)},

		// Older than 120y max limit: pruned
		{Path: "ancient_1900_prune.sql", Timestamp: time.Date(1900, 1, 1, 0, 0, 0, 0, loc)},
	}

	gotPruned, err := evaluatePrune(files, rulesStr, midnight)
	if err != nil {
		t.Fatalf("evaluatePrune failed: %v", err)
	}

	wantPruned := []string{
		"yest_18_prune.sql",
		"yest_10_prune.sql",
		"yest_02_prune.sql",
		"d4_04_prune.sql",
		"w2_dec14_prune.sql",
		"nov05_prune.sql",
		"ancient_1900_prune.sql",
	}

	if !reflect.DeepEqual(gotPruned, wantPruned) {
		t.Errorf("pruned mismatch:\n  got:  %v\n  want: %v", gotPruned, wantPruned)
	}
}

func TestZeroStepKeepAllRule(t *testing.T) {
	loc := time.UTC
	midnight := time.Date(2026, 12, 31, 0, 0, 0, 0, loc)

	files := []BackupFile{
		{Path: "dec30_20.sql", Timestamp: time.Date(2026, 12, 30, 20, 0, 0, 0, loc)},
		{Path: "dec30_10.sql", Timestamp: time.Date(2026, 12, 30, 10, 0, 0, 0, loc)},
		{Path: "dec29_10.sql", Timestamp: time.Date(2026, 12, 29, 10, 0, 0, 0, loc)},
	}

	// Keep everything within 1d before midnight, prune anything older
	gotPruned, err := evaluatePrune(files, "0h:1d", midnight)
	if err != nil {
		t.Fatalf("evaluatePrune failed: %v", err)
	}

	wantPruned := []string{"dec29_10.sql"}
	if !reflect.DeepEqual(gotPruned, wantPruned) {
		t.Errorf("got %v, want %v", gotPruned, wantPruned)
	}
}
