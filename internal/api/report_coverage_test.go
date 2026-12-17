package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"

	"github.com/dmarcguardhq/parse-dmarc/internal/metrics"
	"github.com/dmarcguardhq/parse-dmarc/internal/parser"
	"github.com/dmarcguardhq/parse-dmarc/internal/storage"
)

func TestReportCoverageAtScrape(t *testing.T) {
	ctx := t.Context()
	store, err := storage.Open(ctx, storage.Options{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	log := zerolog.Nop()
	registry := metrics.New("test", "test", "test")
	server := NewServer(store, "localhost", 0, registry, &log, VersionInfo{})
	scrape := func(want int) {
		t.Helper()
		server.RefreshMetrics(ctx)
		rec := httptest.NewRecorder()
		request := httptest.NewRequestWithContext(ctx, http.MethodGet, "/metrics", nil)
		registry.Handler().ServeHTTP(rec, request)
		assert.Equal(t, http.StatusOK, rec.Code)
		const series = `parse_dmarc_dmarc_consecutive_clean_report_days{domain="example.org"}`
		expected := fmt.Sprintf("%s %d\n", series, want)
		body := rec.Body.String()
		assert.Contains(t, body, expected)
	}

	for day := int64(1); day <= 14; day++ {
		start := day * 86400
		id := fmt.Sprintf("report-%d", day)
		report := parser.Feedback{
			ReportMetadata: parser.ReportMetadata{
				OrgName: "receiver.example", ReportID: id,
				DateRange: parser.DateRange{Begin: start, End: start + 86399},
			},
			PolicyPublished: parser.PolicyPublished{Domain: "example.org", P: "none"},
			Records: []parser.Record{{
				Row: parser.Row{SourceIP: "192.0.2.1", Count: 1, PolicyEvaluated: parser.PolicyEvaluated{DKIM: "pass"}},
			}},
		}
		_, err = store.SaveReport(ctx, &report)
		if err != nil {
			t.Fatal(err)
		}
		if day == 6 {
			scrape(6)
		}
	}
	scrape(14)
}
