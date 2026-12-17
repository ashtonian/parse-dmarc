package storage

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/dmarcguardhq/parse-dmarc/internal/parser"
)

const reportDay = 86400

func dailyReport(domain string, day int) *parser.Feedback {
	id := fmt.Sprintf("day-%d", day)
	report := identityReport("receiver.example", id, domain)
	start := int64(day) * reportDay
	report.ReportMetadata.DateRange = parser.DateRange{Begin: start, End: start + reportDay - 1}
	return report
}

func saveDailyReport(t *testing.T, s *Storage, report *parser.Feedback) {
	t.Helper()
	stored, err := s.SaveReport(t.Context(), report)
	if err != nil {
		t.Fatal(err)
	}
	if !stored {
		t.Fatal("unexpected duplicate", report.ReportMetadata.ReportID)
	}
}

func checkReportDays(t *testing.T, s *Storage, want map[string]int) {
	t.Helper()
	stats, err := s.GetDomainStats(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	got := make(map[string]int, len(stats))
	for _, domain := range stats {
		got[domain.Domain] = domain.ConsecutiveCleanReportDays
	}
	assert.Equal(t, want, got)
}

func TestDailyCoverageBackfills(t *testing.T) {
	forEachBackend(t, func(t *testing.T, s *Storage) {
		const domain = "example.org"
		const neighbour = "example.net"
		for day := 1; day <= 14; day++ {
			if day == 8 {
				saveDailyReport(t, s, dailyReport(neighbour, day))
				continue
			}
			report := dailyReport(domain, day)
			saveDailyReport(t, s, report)
			// A second receiver includes the next midnight as the end.
			report.ReportMetadata.OrgName = "second.example"
			report.ReportMetadata.DateRange.End++
			saveDailyReport(t, s, report)
		}
		checkReportDays(t, s, map[string]int{domain: 6, neighbour: 1})

		saveDailyReport(t, s, dailyReport(domain, 8))
		checkReportDays(t, s, map[string]int{domain: 14, neighbour: 1})

		failure := dailyReport(domain, 10)
		failure.ReportMetadata.OrgName = "late.example"
		failure.Records[0].Row.PolicyEvaluated = parser.PolicyEvaluated{DKIM: "fail", SPF: "fail"}
		failure.Records[0].AuthResults.DKIM = []parser.DKIMResult{{Domain: "unrelated.example", Result: "pass"}}
		saveDailyReport(t, s, failure)
		checkReportDays(t, s, map[string]int{domain: 4, neighbour: 1})

		// A shorter report cannot add a day, but a failure in it still counts.
		failure.ReportMetadata.ReportID = "partial"
		failure.ReportMetadata.DateRange = parser.DateRange{Begin: 14 * reportDay, End: 14*reportDay + 60}
		failure.Records[0].AuthResults = parser.AuthResults{}
		saveDailyReport(t, s, failure)
		checkReportDays(t, s, map[string]int{domain: 0, neighbour: 1})
	})
}

func TestDailyCoverageEvidence(t *testing.T) {
	cases := []struct {
		name   string
		change func(*parser.Feedback)
	}{
		{"empty", func(r *parser.Feedback) { r.Records = nil }},
		{"partial", func(r *parser.Feedback) { r.ReportMetadata.DateRange.End-- }},
		{"multi-day", func(r *parser.Feedback) { r.ReportMetadata.DateRange.Begin -= reportDay }},
		{"off midnight", func(r *parser.Feedback) {
			r.ReportMetadata.DateRange.Begin += 60
			r.ReportMetadata.DateRange.End += 60
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			forEachBackend(t, func(t *testing.T, s *Storage) {
				const domain = "example.org"
				saveDailyReport(t, s, dailyReport(domain, 1))
				report := dailyReport(domain, 2)
				tc.change(report)
				saveDailyReport(t, s, report)
				checkReportDays(t, s, map[string]int{domain: 0})
				saveDailyReport(t, s, dailyReport(domain, 3))
				checkReportDays(t, s, map[string]int{domain: 1})
			})
		})
	}
}

func TestDailyCoverageBound(t *testing.T) {
	forEachBackend(t, func(t *testing.T, s *Storage) {
		const domain = "example.org"
		for day := 1; day <= 91; day++ {
			saveDailyReport(t, s, dailyReport(domain, day))
		}
		checkReportDays(t, s, map[string]int{domain: 90})
	})
}

func TestDailyCoverageIncompleteClasses(t *testing.T) {
	cases := []struct {
		name  string
		class any
	}{
		{"unclassified", nil},
		{"unknown class", "unknown"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			forEachBackend(t, func(t *testing.T, s *Storage) {
				const domain = "example.org"
				saveDailyReport(t, s, dailyReport(domain, 1))
				failure := dailyReport(domain, 1)
				failure.ReportMetadata.OrgName = "second.example"
				failure.Records[0].Row.PolicyEvaluated = parser.PolicyEvaluated{DKIM: "fail", SPF: "fail"}
				saveDailyReport(t, s, failure)

				// A writer without classification still reports DMARC failures in the totals.
				_, err := s.exec(t.Context(), s.db, "UPDATE records SET auth_class = ? WHERE auth_class = 'unauthenticated'", tc.class)
				if err != nil {
					t.Fatal(err)
				}
				checkReportDays(t, s, map[string]int{domain: 0})
			})
		})
	}
}
