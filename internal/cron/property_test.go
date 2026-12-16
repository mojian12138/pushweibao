package cron

import (
	"testing"
	"time"
)

func TestNextMatchesAndIsImmediateProperty(t *testing.T) {
	exprs := []string{
		"* * * * *", "*/5 * * * *", "0 9 * * *", "0 9 1 * *",
		"30 8 1,15 * *", "0 9-17 * * mon-fri", "0 0 29 2 *",
		"0 9 * jan-mar *", "0 0 1 1 *", "0 9 * * 7", "0 9 * * 0",
		"0 0 31 * *", "0 0 1 1 0", "@every 6h", "@hourly", "@daily",
		"@weekly", "@monthly", "@yearly",
	}
	starts := []time.Time{
		time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 2, 28, 23, 59, 30, 0, time.UTC),
		time.Date(2096, 3, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2024, 2, 29, 12, 34, 56, 0, time.FixedZone("CST", 8*3600)),
	}
	for _, expr := range exprs {
		s, err := Parse(expr)
		if err != nil {
			t.Fatalf("parse %q: %v", expr, err)
		}
		for _, from := range starts {
			next := s.Next(from)
			if next.IsZero() {
				t.Errorf("%q from %v: no next time", expr, from)
				continue
			}
			if !next.After(from) {
				t.Errorf("%q from %v: next %v is not after from", expr, from, next)
			}
			if !s.Matches(next) {
				t.Errorf("%q from %v: next %v does not match", expr, from, next)
			}
			if next.Location() != from.Location() {
				t.Errorf("%q: location changed from %v to %v", expr, from.Location(), next.Location())
			}
			// The minute immediately before next must not match, and Next
			// from there must return next again.
			prev := s.Next(next.Add(-time.Minute))
			if !prev.Equal(next) {
				t.Errorf("%q: Next(%v-1m) = %v, want %v", expr, next, prev, next)
			}
		}
	}
	// A leap day after the skipped century is eight years away, which the
	// old five-year bound missed.
	s, err := Parse("0 0 29 2 *")
	if err != nil {
		t.Fatal(err)
	}
	from := time.Date(2096, 3, 1, 0, 0, 0, 0, time.UTC)
	want := time.Date(2104, 2, 29, 0, 0, 0, 0, time.UTC)
	if got := s.Next(from); !got.Equal(want) {
		t.Fatalf("leap day after 2096 = %v, want %v", got, want)
	}
	// An impossible date has no next time and must not hang.
	impossible, err := Parse("0 0 31 2 *")
	if err != nil {
		t.Fatal(err)
	}
	if got := impossible.Next(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)); !got.IsZero() {
		t.Fatalf("Feb 31 returned %v, want zero", got)
	}
}

func bruteNext(s *Schedule, from time.Time, span time.Duration) time.Time {
	t := from.Truncate(time.Minute).Add(time.Minute)
	end := from.Add(span)
	for !t.After(end) {
		if s.Matches(t) {
			return t
		}
		t = t.Add(time.Minute)
	}
	return time.Time{}
}

// TestNextAgreesWithMinuteByMinuteScan checks the skipping optimisations of
// Next against the definition: the first matching minute after from.
func TestNextAgreesWithMinuteByMinuteScan(t *testing.T) {
	exprs := []string{
		"* * * * *", "*/7 * * * *", "15 3 * * *", "0 9 1 * *",
		"30 8 1,15 * *", "0 9-17 * * mon-fri", "0 0 * * 0",
		"0 9 * jan,jun,dec *", "0 0 31 * *", "0 0 1 1 *",
	}
	starts := []time.Time{
		time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 2, 28, 12, 0, 0, 0, time.UTC),
		time.Date(2026, 6, 30, 23, 58, 0, 0, time.FixedZone("CST", 8*3600)),
		time.Date(2027, 12, 31, 23, 59, 0, 0, time.UTC),
	}
	const window = 20 * 24 * time.Hour
	for _, expr := range exprs {
		s, err := Parse(expr)
		if err != nil {
			t.Fatal(err)
		}
		for _, from := range starts {
			want := bruteNext(s, from, window)
			got := s.Next(from)
			if want.IsZero() {
				if !got.IsZero() && !got.After(from.Add(window)) {
					t.Errorf("%q from %v: Next = %v inside window but brute found none", expr, from, got)
				}
				continue
			}
			if !got.Equal(want) {
				t.Errorf("%q from %v: Next = %v, brute = %v", expr, from, got, want)
			}
		}
	}
}

func TestEveryMacroRange(t *testing.T) {
	for hours := 1; hours <= 24; hours++ {
		expr := "@every " + itoa(hours) + "h"
		s, err := Parse(expr)
		if err != nil {
			t.Errorf("parse %q: %v", expr, err)
			continue
		}
		from := time.Date(2026, 1, 1, 12, 34, 0, 0, time.UTC)
		next := s.Next(from)
		if next.IsZero() || !s.Matches(next) || !next.After(from) {
			t.Errorf("%q: next %v invalid", expr, next)
		}
		if hours == 24 {
			want := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
			if !next.Equal(want) {
				t.Errorf("@every 24h next = %v, want %v", next, want)
			}
		}
	}
	for _, expr := range []string{"@every 0m", "@every 30m", "@every 90m", "@every 25h", "@every 48h", "@every -1h", "@every abc", "@every 1h30m"} {
		if _, err := Parse(expr); err == nil {
			t.Errorf("Parse(%q) should fail", expr)
		}
	}
}

func FuzzParse(f *testing.F) {
	for _, seed := range []string{
		"* * * * *", "0 9 * * 1-5", "*/15 8-18 * * mon-fri",
		"@daily", "@every 2h", "@every 48h", "61 * * * *", "", "0 0 29 2 *",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, expr string) {
		s, err := Parse(expr)
		if err != nil {
			return
		}
		from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		next := s.Next(from)
		if next.IsZero() {
			return
		}
		if !next.After(from) || !s.Matches(next) {
			t.Fatalf("Parse(%q) Next(%v) = %v invalid", expr, from, next)
		}
	})
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	digits := ""
	for n > 0 {
		digits = string(rune('0'+n%10)) + digits
		n /= 10
	}
	return digits
}
