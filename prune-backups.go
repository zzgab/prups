package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var Version = "1.0.0"

type DurationSpec struct {
	Value int
	Unit  string // "h", "d", "w", "m", "y"
}

func (d DurationSpec) String() string {
	return fmt.Sprintf("%d%s", d.Value, d.Unit)
}

type RangeRule struct {
	Step  DurationSpec
	Limit DurationSpec
	Start time.Time // Older boundary (further in the past)
	End   time.Time // Newer boundary (closer to midnight)
}

func (r RangeRule) String() string {
	return fmt.Sprintf("%s:%s", r.Step, r.Limit)
}

type BackupFile struct {
	Path      string
	Timestamp time.Time
}

var durRegex = regexp.MustCompile(`^(\d+)([hdwmy])$`)

func parseDurationSpec(s string) (DurationSpec, error) {
	m := durRegex.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return DurationSpec{}, fmt.Errorf("invalid duration %q (expected <num><h|d|w|m|y>)", s)
	}
	val, err := strconv.Atoi(m[1])
	if err != nil {
		return DurationSpec{}, err
	}
	return DurationSpec{Value: val, Unit: m[2]}, nil
}

// subtractSpec subtracts a calendar-aware DurationSpec from t (clipping end-of-month dates like gfs).
func subtractSpec(t time.Time, d DurationSpec) time.Time {
	if d.Value == 0 {
		return t
	}
	switch d.Unit {
	case "h":
		return t.Add(-time.Duration(d.Value) * time.Hour)
	case "d":
		return t.AddDate(0, 0, -d.Value)
	case "w":
		return t.AddDate(0, 0, -d.Value*7)
	case "m":
		return addMonthsClipped(t, -d.Value)
	case "y":
		return addMonthsClipped(t, -d.Value*12)
	default:
		return t
	}
}

func addMonthsClipped(t time.Time, months int) time.Time {
	y, m, d := t.Date()
	totalMonths := y*12 + int(m-1) + months
	newY := totalMonths / 12
	newM := time.Month(totalMonths%12 + 1)
	if totalMonths < 0 && totalMonths%12 != 0 {
		newY--
		newM += 12
	}
	maxDay := time.Date(newY, newM+1, 0, 0, 0, 0, 0, t.Location()).Day()
	if d > maxDay {
		d = maxDay
	}
	return time.Date(newY, newM, d, t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), t.Location())
}

func parseRanges(raw string, midnight time.Time) ([]RangeRule, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, fmt.Errorf("ranges string cannot be empty")
	}
	parts := strings.Split(raw, ",")
	rules := make([]RangeRule, 0, len(parts))

	for _, part := range parts {
		kv := strings.Split(strings.TrimSpace(part), ":")
		if len(kv) != 2 {
			return nil, fmt.Errorf("invalid range %q (expected <step>:<limit>)", part)
		}
		step, err := parseDurationSpec(kv[0])
		if err != nil {
			return nil, err
		}
		limit, err := parseDurationSpec(kv[1])
		if err != nil {
			return nil, err
		}
		if limit.Value <= 0 {
			return nil, fmt.Errorf("limit must be > 0 in %q", part)
		}
		rules = append(rules, RangeRule{
			Step:  step,
			Limit: limit,
			Start: subtractSpec(midnight, limit),
		})
	}

	// Sort rules from closest to midnight (newest) to furthest in the past (oldest)
	sort.Slice(rules, func(i, j int) bool {
		return rules[i].Start.After(rules[j].Start)
	})

	cursor := midnight
	for i := range rules {
		rules[i].End = cursor
		if rules[i].Start.Before(cursor) {
			cursor = rules[i].Start
		}
	}
	return rules, nil
}

// bucketKey generates a unique slot identifier for a timestamp within a given RangeRule.
func bucketKey(t time.Time, rule RangeRule, midnight time.Time) string {
	switch rule.Step.Unit {
	case "h", "d", "w":
		var stepDur time.Duration
		switch rule.Step.Unit {
		case "h":
			stepDur = time.Duration(rule.Step.Value) * time.Hour
		case "d":
			stepDur = time.Duration(rule.Step.Value) * 24 * time.Hour
		case "w":
			stepDur = time.Duration(rule.Step.Value) * 7 * 24 * time.Hour
		}
		offset := midnight.Sub(t)
		bucketIdx := int64(offset / stepDur)
		return fmt.Sprintf("%s-%d", rule.Step.Unit, bucketIdx)
	case "m":
		totalMonths := t.Year()*12 + int(t.Month()-1)
		return fmt.Sprintf("m-%d", totalMonths/rule.Step.Value)
	case "y":
		return fmt.Sprintf("y-%d", t.Year()/rule.Step.Value)
	default:
		return t.Format(time.RFC3339)
	}
}

// buildLayoutAndRegex converts either a strftime-style pattern (e.g. %Y-%m-%d_%H-%M-%S)
// or a Go reference time layout (e.g. 2006-01-02_15-04-05) into a Go layout and a lenient regex.
func buildLayoutAndRegex(pattern string) (string, *regexp.Regexp, error) {
	tokens := []struct {
		key   string
		goFmt string
		re    string
	}{
		// strftime tokens
		{"%Y", "2006", `\d{4}`},
		{"%y", "06", `\d{2}`},
		{"%m", "01", `\d{2}`},
		{"%d", "02", `\d{2}`},
		{"%H", "15", `\d{2}`},
		{"%M", "04", `\d{2}`},
		{"%S", "05", `\d{2}`},
		{"%z", "-0700", `[+-]\d{4}`},
		{"%Z", "MST", `[A-Z]{2,5}`},
		// Go reference layout tokens (longest first to avoid partial overlaps)
		{"2006", "2006", `\d{4}`},
		{"15", "15", `\d{2}`},
		{"04", "04", `\d{2}`},
		{"05", "05", `\d{2}`},
		{"01", "01", `\d{2}`},
		{"02", "02", `\d{2}`},
		{"06", "06", `\d{2}`},
	}

	var goLayout strings.Builder
	var reBuilder strings.Builder

	for i := 0; i < len(pattern); {
		matched := false
		for _, tok := range tokens {
			if strings.HasPrefix(pattern[i:], tok.key) {
				goLayout.WriteString(tok.goFmt)
				reBuilder.WriteString(tok.re)
				i += len(tok.key)
				matched = true
				break
			}
		}
		if !matched {
			ch := pattern[i : i+1]
			goLayout.WriteString(ch)
			reBuilder.WriteString(regexp.QuoteMeta(ch))
			i++
		}
	}

	re, err := regexp.Compile(reBuilder.String())
	if err != nil {
		return "", nil, err
	}
	return goLayout.String(), re, nil
}

// extractTimestamp searches for the datetime pattern anywhere inside the file's basename.
func extractTimestamp(fullPath, goLayout string, re *regexp.Regexp, loc *time.Location) (time.Time, error) {
	base := filepath.Base(fullPath)
	matches := re.FindAllString(base, -1)
	for _, m := range matches {
		if t, err := time.ParseInLocation(goLayout, m, loc); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("no valid timestamp matching %q found in %q", goLayout, base)
}

func printHelp() {
	prog := filepath.Base(os.Args[0])
	fmt.Fprintf(os.Stderr, `%s v%s
Usage: find /path/to/backups -type f | %s [options]

Reads backup file paths from stdin and prints paths to delete (one per line)
according to Grandfather-Father-Son (GFS) tiered retention rules.

Options:
  -r, --ranges <rules>
        Comma-separated retention tiers (default: "8h:1d,1d:7d,1w:4w,1m:120y")
  -t, --time-format <pattern>
        Datetime pattern searched anywhere inside the file's basename.
        Supports strftime tokens (%%Y, %%y, %%m, %%d, %%H, %%M, %%S, %%z, %%Z)
        or Go reference layout (2006, 06, 01, 02, 15, 04, 05, -0700, MST).
        If omitted, falls back to the file's filesystem modification time (mtime).
  --verbose
        Print detailed retention/pruning decisions to stderr while still
        outputting paths to delete to stdout.
  --dry-run
        Print the same detailed decisions to stderr as --verbose, while
        suppressing all stdout output.
  -v, --version
        Print version number and exit.
  -h, --help
        Show this help message and exit.

How Retention Rules Work:
  1. Always-Kept Window:
     The single newest backup overall and ALL backups created today (on or after
     00:00:00 local time) are always preserved.
  2. Tiered Rules (<step>:<limit>):
     Older backups are evaluated against comma-separated <step>:<limit> pairs,
     measured backward from today's midnight (00:00:00):
       - <limit> defines how far back from today's midnight the tier extends.
       - <step>  defines the bucket interval inside that window; only the newest
                 backup in each <step> bucket is kept (use 0h, 0d, etc. to keep
                 every backup in that window).
       - Files older than the largest <limit> are marked for deletion.

  Unit Abbreviations:
       h = hours (1h)
       d = days  (24h)
       w = weeks (7d)
       m = calendar months
       y = years (12m)

  Default Rule Breakdown ("8h:1d,1d:7d,1w:4w,1m:120y"):
       (today)  -> Keep every backup since 00:00:00 today
       8h:1d    -> Yesterday (0–1d before midnight): keep 1 per 8 hours (up to 3)
       1d:7d    -> 1–7 days before midnight: keep 1 per day
       1w:4w    -> 1–4 weeks before midnight: keep 1 per week
       1m:120y  -> 4 weeks to 120 years before midnight: keep 1 per month

Examples:
  find /var/backups/mariadb -type f | %s -t '%%Y-%%m-%%d_%%H-%%M-%%S' --dry-run
  find /var/backups/mariadb -type f | %s --time-format '%%Y%%m%%d-%%H%%M' --ranges '8h:1d,1d:7d,1w:4w,1m:120y' --verbose | xargs -r -d '\n' rm -f
`, prog, Version, prog, prog, prog)
}

func main() {
	var rangesStr string
	var timePattern string
	var showVersion bool
	var verbose bool
	var dryRun bool

	const defaultRanges = "8h:1d,1d:7d,1w:4w,1m:120y"

	flag.StringVar(&rangesStr, "r", defaultRanges, "GFS retention ranges (<step>:<limit>,...)")
	flag.StringVar(&rangesStr, "ranges", defaultRanges, "GFS retention ranges (<step>:<limit>,...)")
	flag.StringVar(&timePattern, "t", "", "Datetime pattern in basename")
	flag.StringVar(&timePattern, "time-format", "", "Datetime pattern in basename")
	flag.BoolVar(&showVersion, "v", false, "Print version number and exit")
	flag.BoolVar(&showVersion, "version", false, "Print version number and exit")
	flag.BoolVar(&verbose, "verbose", false, "Log retention decisions to stderr")
	flag.BoolVar(&dryRun, "dry-run", false, "Log retention decisions to stderr and suppress stdout")

	flag.Usage = printHelp
	flag.Parse()

	if showVersion {
		fmt.Println(Version)
		os.Exit(0)
	}

	// Detect if invoked without piped input or file redirection
	stat, err := os.Stdin.Stat()
	if err != nil || (stat.Mode()&os.ModeCharDevice) != 0 {
		printHelp()
		os.Exit(0)
	}

	now := time.Now()
	loc := now.Location()
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)

	rules, err := parseRanges(rangesStr, midnight)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error parsing ranges: %v\n", err)
		os.Exit(1)
	}

	var goLayout string
	var tsRegex *regexp.Regexp
	if timePattern != "" {
		goLayout, tsRegex, err = buildLayoutAndRegex(timePattern)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Invalid datetime pattern: %v\n", err)
			os.Exit(1)
		}
	}

	var files []BackupFile
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}

		var ts time.Time
		if timePattern != "" {
			ts, err = extractTimestamp(line, goLayout, tsRegex, loc)
			if err != nil {
				fmt.Fprintf(os.Stderr, "[SKIP-INPUT] %s: %v\n", line, err)
				continue
			}
		} else {
			info, err := os.Stat(line)
			if err != nil {
				fmt.Fprintf(os.Stderr, "[SKIP-INPUT] %s: %v\n", line, err)
				continue
			}
			ts = info.ModTime()
		}

		files = append(files, BackupFile{Path: line, Timestamp: ts})
	}
	if err := scanner.Err(); err != nil {
		fmt.Fprintf(os.Stderr, "Error reading stdin: %v\n", err)
		os.Exit(1)
	}

	// Sort newest to oldest
	sort.Slice(files, func(i, j int) bool {
		return files[i].Timestamp.After(files[j].Timestamp)
	})

	// Track which file claimed each bucket so pruned files can cite the exact kept file
	keptInBucket := make([]map[string]BackupFile, len(rules))
	for i := range rules {
		keptInBucket[i] = make(map[string]BackupFile)
	}

	trace := verbose || dryRun

	for idx, f := range files {
		keep := false
		var reason string

		// Always keep the newest backup overall and anything from today (>= midnight)
		if !f.Timestamp.Before(midnight) {
			keep = true
			if idx == 0 {
				reason = fmt.Sprintf("always-kept rule: newest backup overall and created today (>= %s)", midnight.Format("2006-01-02 15:04:05"))
			} else {
				reason = fmt.Sprintf("always-kept rule: created today (>= %s)", midnight.Format("2006-01-02 15:04:05"))
			}
		} else if idx == 0 {
			keep = true
			reason = "always-kept rule: newest backup overall"
		} else {
			matchedRule := false
			for i, r := range rules {
				if !f.Timestamp.Before(r.Start) && f.Timestamp.Before(r.End) {
					matchedRule = true
					if r.Step.Value == 0 {
						keep = true
						reason = fmt.Sprintf("rule %s (window %s .. %s): step is %s (keep all)",
							r, r.Start.Format("2006-01-02 15:04"), r.End.Format("2006-01-02 15:04"), r.Step)
					} else {
						bKey := bucketKey(f.Timestamp, r, midnight)
						if keeper, exists := keptInBucket[i][bKey]; !exists {
							keptInBucket[i][bKey] = f
							keep = true
							reason = fmt.Sprintf("rule %s (limit %s: %s .. %s): newest backup in step %s bucket [%s]",
								r, r.Limit, r.Start.Format("2006-01-02 15:04"), r.End.Format("2006-01-02 15:04"), r.Step, bKey)
						} else {
							reason = fmt.Sprintf("rule %s (limit %s: %s .. %s): step %s bucket [%s] already claimed by newer backup %q (%s)",
								r, r.Limit, r.Start.Format("2006-01-02 15:04"), r.End.Format("2006-01-02 15:04"), r.Step, bKey, filepath.Base(keeper.Path), keeper.Timestamp.Format("2006-01-02 15:04:05"))
						}
					}
					break
				}
			}
			if !matchedRule {
				oldestRule := rules[len(rules)-1]
				reason = fmt.Sprintf("rule %s (max limit %s): older than oldest retention boundary (%s)",
					oldestRule, oldestRule.Limit, oldestRule.Start.Format("2006-01-02 15:04:05"))
			}
		}

		if trace {
			status := "PRUNE"
			if keep {
				status = "KEEP "
			}
			fmt.Fprintf(os.Stderr, "[%s] %s (%s) -> %s\n", status, f.Path, f.Timestamp.Format("2006-01-02 15:04:05"), reason)
		}

		if !keep && !dryRun {
			fmt.Println(f.Path)
		}
	}
}
