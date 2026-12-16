package cron

import (
	"testing"
	"time"
)

func BenchmarkParse(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := Parse("0 9 1 * *"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMatches(b *testing.B) {
	s, err := Parse("0 9 1 * *")
	if err != nil {
		b.Fatal(err)
	}
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = s.Matches(at)
	}
}

func BenchmarkNextMonthly(b *testing.B) {
	s, err := Parse("0 9 1 * *")
	if err != nil {
		b.Fatal(err)
	}
	from := time.Date(2026, 11, 19, 14, 0, 0, 0, time.UTC)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = s.Next(from)
	}
}

func BenchmarkNextEveryMinute(b *testing.B) {
	s, err := Parse("* * * * *")
	if err != nil {
		b.Fatal(err)
	}
	from := time.Date(2026, 11, 19, 14, 0, 0, 0, time.UTC)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = s.Next(from)
	}
}
