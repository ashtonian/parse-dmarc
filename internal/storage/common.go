package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/goccy/go-json"

	"github.com/dmarcguardhq/parse-dmarc/internal/parser"
)

type ReportSummary struct {
	ID                int64  `json:"id"`
	ReportID          string `json:"report_id"`
	OrgName           string `json:"org_name"`
	Domain            string `json:"domain"`
	DateBegin         int64  `json:"date_begin"`
	DateEnd           int64  `json:"date_end"`
	TotalMessages     int    `json:"total_messages"`
	CompliantMessages int    `json:"compliant_messages"`
	// ComplianceRate is null for an RFC 7489 null report (no messages):
	// 0 of 0 is not a 0% pass rate.
	ComplianceRate *float64 `json:"compliance_rate"`
	PolicyP        string   `json:"policy_p"`
	// Status is the backend's verdict for display: empty, pass, warn or fail.
	Status string `json:"status"`
}

// Compliance-rate thresholds (percent) behind Status.
const (
	passRate = 100
	warnRate = 80
)

// classify derives ComplianceRate and Status from the message counts.
func (r *ReportSummary) classify() {
	if r.TotalMessages == 0 {
		r.Status = "empty"
		return
	}
	rate := float64(r.CompliantMessages) / float64(r.TotalMessages) * 100
	r.ComplianceRate = &rate
	switch {
	case rate >= passRate:
		r.Status = "pass"
	case rate >= warnRate:
		r.Status = "warn"
	default:
		r.Status = "fail"
	}
}

type Statistics struct {
	TotalReports      int     `json:"total_reports"`
	TotalMessages     int     `json:"total_messages"`
	CompliantMessages int     `json:"compliant_messages"`
	ComplianceRate    float64 `json:"compliance_rate"`
	// EnforcedMessages counts non-compliant mail the receiver already blocked
	// (disposition reject or quarantine): the published policy working, not
	// an authentication gap.
	EnforcedMessages int `json:"enforced_messages"`
	// DeliveredComplianceRate is the pass rate over mail that was actually
	// delivered (total minus enforced). Null when nothing was delivered.
	DeliveredComplianceRate *float64 `json:"delivered_compliance_rate"`
	// Health is the backend's verdict for the dashboard: nodata, secure,
	// warning or critical.
	Health          string `json:"health"`
	UniqueSourceIPs int    `json:"unique_source_ips"`
	UniqueDomains   int    `json:"unique_domains"`
	HasData         bool   `json:"has_data"`
	// UnalignedMessages failed DMARC though SPF or DKIM passed for another
	// domain; UnauthenticatedMessages passed nothing at all.
	UnalignedMessages       int `json:"unaligned_messages"`
	UnauthenticatedMessages int `json:"unauthenticated_messages"`
}

// Delivered-compliance thresholds (percent) behind Health.
const (
	secureRate  = 95
	warningRate = 80
)

// classify derives DeliveredComplianceRate and Health from the counts.
func (st *Statistics) classify() {
	if !st.HasData {
		st.Health = "nodata"
		return
	}
	delivered := st.TotalMessages - st.EnforcedMessages
	if delivered <= 0 {
		// Everything seen was blocked spoofing: nothing unauthenticated got through.
		st.Health = "secure"
		return
	}
	rate := float64(st.CompliantMessages) / float64(delivered) * 100
	st.DeliveredComplianceRate = &rate
	switch {
	case rate >= secureRate:
		st.Health = "secure"
	case rate >= warningRate:
		st.Health = "warning"
	default:
		st.Health = "critical"
	}
}

type TopSourceIP struct {
	SourceIP string `json:"source_ip"`
	Count    int    `json:"count"`
	Pass     int    `json:"pass"`
	Fail     int    `json:"fail"`
	// Fail split by class: SPF or DKIM passed for another domain, or
	// nothing passed.
	Unaligned       int `json:"unaligned"`
	Unauthenticated int `json:"unauthenticated"`
	// What is known about the address; empty until it has been looked up.
	ReverseDNS         string `json:"reverse_dns"`
	ReverseDNSVerified bool   `json:"reverse_dns_verified"`
	Name               string `json:"name"`
	Type               string `json:"type"`
	Country            string `json:"country"`
	ASN                int64  `json:"asn"`
	ASName             string `json:"as_name"`
}

// SaveReport stores an aggregate report and its records. It returns false,
// and stores nothing, when the report is already stored: the same reporter,
// report ID and policy domain.
func (s *Storage) SaveReport(ctx context.Context, feedback *parser.Feedback) (bool, error) {
	rawReport, err := json.Marshal(feedback)
	if err != nil {
		err = fmt.Errorf("marshal report: %w", err)
		return false, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		err = fmt.Errorf("begin transaction: %w", err)
		return false, err
	}
	defer func() { _ = tx.Rollback() }()

	var reportID int64
	pp := feedback.PolicyPublished
	insert := s.queryRow(ctx, tx, `
		INSERT INTO reports (
			report_id, org_name, email, domain,
			date_begin, date_end, created_at,
			policy_p, policy_sp, policy_pct,
			total_messages, compliant_messages,
			raw_report,
			schema_version, generator,
			policy_np, policy_adkim, policy_aspf, policy_fo,
			policy_testing, policy_discovery_method
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (org_name, report_id, domain) DO NOTHING
		RETURNING id
	`,
		feedback.ReportMetadata.ReportID,
		feedback.ReportMetadata.OrgName,
		feedback.ReportMetadata.Email,
		pp.Domain,
		feedback.ReportMetadata.DateRange.Begin,
		feedback.ReportMetadata.DateRange.End,
		time.Now().Unix(),
		pp.P,
		pp.SP,
		pp.PCT,
		feedback.GetTotalMessages(),
		feedback.GetDMARCCompliantCount(),
		rawReport,
		feedback.SchemaVersion(),
		feedback.ReportMetadata.Generator,
		pp.NP, pp.ADKIM, pp.ASPF, pp.FO,
		pp.Testing, pp.DiscoveryMethod,
	)
	err = insert.Scan(&reportID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		err = fmt.Errorf("insert report: %w", err)
		return false, err
	}

	for _, record := range feedback.Records {
		var dkimDomains, spfDomains, reasons []byte
		dkimDomains, err = json.Marshal(record.AuthResults.DKIM)
		if err != nil {
			err = fmt.Errorf("marshal DKIM results: %w", err)
			return false, err
		}
		spfDomains, err = json.Marshal(record.AuthResults.SPF)
		if err != nil {
			err = fmt.Errorf("marshal SPF results: %w", err)
			return false, err
		}

		reasons, err = json.Marshal(record.Row.PolicyEvaluated.Reason)
		if err != nil {
			err = fmt.Errorf("marshal override reasons: %w", err)
			return false, err
		}
		if len(record.Row.PolicyEvaluated.Reason) == 0 {
			reasons = []byte("[]")
		}

		_, err = s.exec(ctx, tx, `
			INSERT INTO records (
				report_id, source_ip, count,
				disposition, dkim_result, spf_result,
				header_from, envelope_from, envelope_to,
				dkim_domains, spf_domains,
				override_reasons, auth_class
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`,
			reportID,
			record.Row.SourceIP,
			record.Row.Count,
			record.Row.PolicyEvaluated.Disposition,
			record.Row.PolicyEvaluated.DKIM,
			record.Row.PolicyEvaluated.SPF,
			record.Identifiers.HeaderFrom,
			record.Identifiers.EnvelopeFrom,
			record.Identifiers.EnvelopeTo,
			dkimDomains,
			spfDomains,
			reasons,
			record.Class(),
		)
		if err != nil {
			err = fmt.Errorf("insert record: %w", err)
			return false, err
		}
	}

	err = tx.Commit()
	if err != nil {
		err = fmt.Errorf("commit transaction: %w", err)
		return false, err
	}
	return true, nil
}

// MaxReportLimit caps the page size GetReports callers may ask for, so one
// request cannot buffer the whole table into memory.
const MaxReportLimit = 100

func (s *Storage) GetReports(ctx context.Context, limit, offset int) ([]ReportSummary, error) {
	rows, err := s.query(ctx, s.db, `
		SELECT id, report_id, org_name, domain,
		       date_begin, date_end,
		       total_messages, compliant_messages,
		       policy_p
		FROM reports
		ORDER BY date_begin DESC
		LIMIT ? OFFSET ?
	`, limit, offset)

	if err != nil {
		err = fmt.Errorf("query reports: %w", err)
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var reports []ReportSummary
	for rows.Next() {
		var r ReportSummary
		err = rows.Scan(
			&r.ID, &r.ReportID, &r.OrgName, &r.Domain,
			&r.DateBegin, &r.DateEnd,
			&r.TotalMessages, &r.CompliantMessages,
			&r.PolicyP,
		)
		if err != nil {
			err = fmt.Errorf("scan report row: %w", err)
			return nil, err
		}

		r.classify()
		reports = append(reports, r)
	}

	return reports, nil
}

func (s *Storage) GetReportByID(ctx context.Context, id int64) (*parser.Feedback, error) {
	var rawReport string
	row := s.queryRow(ctx, s.db, "SELECT raw_report FROM reports WHERE id = ?", id)
	err := row.Scan(&rawReport)
	if err != nil {
		err = fmt.Errorf("query report %d: %w", id, err)
		return nil, err
	}

	var feedback parser.Feedback
	raw := []byte(rawReport)
	err = json.Unmarshal(raw, &feedback)
	if err != nil {
		err = fmt.Errorf("unmarshal report %d: %w", id, err)
		return nil, err
	}

	return &feedback, nil
}

func (s *Storage) GetStatistics(ctx context.Context) (*Statistics, error) {
	var stats Statistics

	row := s.queryRow(ctx, s.db, `
		SELECT
			COUNT(*) as total_reports,
			COALESCE(SUM(total_messages), 0) as total_messages,
			COALESCE(SUM(compliant_messages), 0) as compliant_messages
		FROM reports
	`)
	err := row.Scan(&stats.TotalReports, &stats.TotalMessages, &stats.CompliantMessages)

	if err != nil {
		err = fmt.Errorf("query report statistics: %w", err)
		return nil, err
	}

	stats.HasData = stats.TotalReports > 0

	if stats.TotalMessages > 0 {
		stats.ComplianceRate = float64(stats.CompliantMessages) / float64(stats.TotalMessages) * 100
	}

	row = s.queryRow(ctx, s.db, `
		SELECT COALESCE(SUM(count), 0)
		FROM records
		WHERE disposition IN ('reject', 'quarantine')
		  AND dkim_result != 'pass'
		  AND spf_result != 'pass'
	`)
	err = row.Scan(&stats.EnforcedMessages)
	if err != nil {
		err = fmt.Errorf("query enforced messages: %w", err)
		return nil, err
	}

	row = s.queryRow(ctx, s.db, `
		SELECT
			COALESCE(SUM(CASE WHEN auth_class = 'unaligned' THEN count ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN auth_class = 'unauthenticated' THEN count ELSE 0 END), 0)
		FROM records
	`)
	err = row.Scan(&stats.UnalignedMessages, &stats.UnauthenticatedMessages)
	if err != nil {
		err = fmt.Errorf("query record classes: %w", err)
		return nil, err
	}

	row = s.queryRow(ctx, s.db, "SELECT COUNT(DISTINCT source_ip) FROM records")
	err = row.Scan(&stats.UniqueSourceIPs)
	if err != nil {
		err = fmt.Errorf("query unique source IPs: %w", err)
		return nil, err
	}

	row = s.queryRow(ctx, s.db, "SELECT COUNT(DISTINCT domain) FROM reports")
	err = row.Scan(&stats.UniqueDomains)
	if err != nil {
		err = fmt.Errorf("query unique domains: %w", err)
		return nil, err
	}

	stats.classify()
	return &stats, nil
}

func (s *Storage) GetTopSourceIPs(ctx context.Context, limit int) ([]TopSourceIP, error) {
	rows, err := s.query(ctx, s.db, `
		SELECT
			t.source_ip, t.total_count, t.pass_count, t.fail_count, t.unaligned_count, t.unauthenticated_count,
			COALESCE(src.reverse_dns, ''), COALESCE(src.reverse_dns_verified, `+s.falseLiteral()+`),
			COALESCE(src.name, ''), COALESCE(src.type, ''), COALESCE(src.country, ''),
			COALESCE(src.asn, 0), COALESCE(src.as_name, '')
		FROM (
			SELECT
				source_ip,
				SUM(count) as total_count,
				SUM(CASE WHEN (dkim_result = 'pass' OR spf_result = 'pass') THEN count ELSE 0 END) as pass_count,
				SUM(CASE WHEN (dkim_result != 'pass' AND spf_result != 'pass') THEN count ELSE 0 END) as fail_count,
				SUM(CASE WHEN auth_class = 'unaligned' THEN count ELSE 0 END) as unaligned_count,
				SUM(CASE WHEN auth_class = 'unauthenticated' THEN count ELSE 0 END) as unauthenticated_count
			FROM records
			GROUP BY source_ip
			ORDER BY total_count DESC
			LIMIT ?
		) t
		LEFT JOIN sources src ON src.ip = t.source_ip
		ORDER BY t.total_count DESC
	`, limit)

	if err != nil {
		err = fmt.Errorf("query top source IPs: %w", err)
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var results []TopSourceIP
	for rows.Next() {
		var r TopSourceIP
		err = rows.Scan(&r.SourceIP, &r.Count, &r.Pass, &r.Fail, &r.Unaligned, &r.Unauthenticated,
			&r.ReverseDNS, &r.ReverseDNSVerified, &r.Name, &r.Type, &r.Country, &r.ASN, &r.ASName)
		if err != nil {
			err = fmt.Errorf("scan source IP row: %w", err)
			return nil, err
		}
		results = append(results, r)
	}

	err = rows.Err()
	return results, err
}

// DomainStats holds statistics for a single domain
type DomainStats struct {
	Domain                  string  `json:"domain"`
	TotalMessages           int     `json:"total_messages"`
	CompliantMessages       int     `json:"compliant_messages"`
	ComplianceRate          float64 `json:"compliance_rate"`
	UnalignedMessages       int     `json:"unaligned_messages"`
	UnauthenticatedMessages int     `json:"unauthenticated_messages"`
	// LastReport is the end of the newest report for the domain;
	// LastUnaligned and LastUnauthenticated the end of the newest report
	// with such a record, 0 for none. Unix seconds.
	LastReport                 int64 `json:"last_report"`
	LastUnaligned              int64 `json:"last_unaligned"`
	LastUnauthenticated        int64 `json:"last_unauthenticated"`
	ConsecutiveCleanReportDays int   `json:"consecutive_clean_report_days"`
}

// OrgStats holds statistics for a reporting organization
type OrgStats struct {
	OrgName string `json:"org_name"`
	Reports int    `json:"reports"`
}

// DispositionStats holds statistics for a disposition type
type DispositionStats struct {
	Disposition string `json:"disposition"`
	Count       int    `json:"count"`
}

// AuthResultStats holds authentication result statistics
type AuthResultStats struct {
	Result string `json:"result"`
	Count  int    `json:"count"`
}

// GetDomainStats returns statistics grouped by domain
func (s *Storage) GetDomainStats(ctx context.Context) ([]DomainStats, error) {
	rows, err := s.query(ctx, s.db, `
		WITH classes AS (
			SELECT report_id,
			       SUM(count) AS recorded,
			       MIN(CASE WHEN auth_class = 'pass' AND count > 0 THEN 1 ELSE 0 END) AS all_pass,
			       SUM(CASE WHEN auth_class = 'unaligned' THEN count ELSE 0 END) AS unaligned,
			       SUM(CASE WHEN auth_class = 'unauthenticated' THEN count ELSE 0 END) AS unauthenticated
			FROM records
			GROUP BY report_id
		), stats AS (
			SELECT r.domain,
			       COALESCE(SUM(r.total_messages), 0) AS messages,
			       COALESCE(SUM(r.compliant_messages), 0) AS compliant,
			       MAX(r.date_end) AS last_report,
			       COALESCE(SUM(c.unaligned), 0) AS unaligned,
			       COALESCE(SUM(c.unauthenticated), 0) AS unauthenticated,
			       COALESCE(MAX(CASE WHEN c.unaligned > 0 THEN r.date_end END), 0) AS last_unaligned,
			       COALESCE(MAX(CASE WHEN c.unauthenticated > 0 THEN r.date_end END), 0) AS last_unauthenticated,
			       -- Older writers may leave auth_class unset. Require agreement
			       -- between the report totals and the records for every receiver.
			       COALESCE(MAX(CASE WHEN r.total_messages = r.compliant_messages
			                          AND r.total_messages = COALESCE(c.recorded, 0)
			                          AND COALESCE(c.all_pass, 1) = 1
			                         THEN NULL ELSE r.date_end END), 0) AS last_failure
			FROM reports r
			LEFT JOIN classes c ON c.report_id = r.id
			GROUP BY r.domain
		), days AS (
			-- Receivers end a UTC day at 23:59:59 or the next midnight.
			-- A failure from any receiver rules out every day it could cover.
			SELECT DISTINCT r.domain, (s.last_report - 1) / 86400 - r.date_begin / 86400 AS age
			FROM stats s
			JOIN reports r ON r.domain = s.domain
			WHERE r.date_begin >= s.last_failure
			  AND r.date_begin % 86400 = 0 AND r.date_end - r.date_begin IN (86399, 86400)
			  AND r.total_messages > 0
			  AND r.date_begin / 86400 > (s.last_report - 1) / 86400 - 90
		), ranked AS (
			SELECT domain, age, ROW_NUMBER() OVER (PARTITION BY domain ORDER BY age) AS ordinal
			FROM days
		), coverage AS (
			-- From the newest report backwards, these diverge at the first gap.
			SELECT domain, COUNT(*) AS clean_days
			FROM ranked
			WHERE age = ordinal - 1
			GROUP BY domain
		)
		SELECT s.domain, s.messages, s.compliant, s.last_report, s.unaligned, s.unauthenticated,
		       s.last_unaligned, s.last_unauthenticated, COALESCE(c.clean_days, 0)
		FROM stats s
		LEFT JOIN coverage c ON c.domain = s.domain
		ORDER BY s.domain
	`)
	if err != nil {
		err = fmt.Errorf("query domain stats: %w", err)
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var stats []DomainStats
	for rows.Next() {
		var ds DomainStats
		err = rows.Scan(&ds.Domain, &ds.TotalMessages, &ds.CompliantMessages, &ds.LastReport,
			&ds.UnalignedMessages, &ds.UnauthenticatedMessages, &ds.LastUnaligned, &ds.LastUnauthenticated,
			&ds.ConsecutiveCleanReportDays)
		if err != nil {
			err = fmt.Errorf("scan domain stats row: %w", err)
			return nil, err
		}
		if ds.TotalMessages > 0 {
			ds.ComplianceRate = float64(ds.CompliantMessages) / float64(ds.TotalMessages) * 100
		}
		stats = append(stats, ds)
	}
	err = rows.Err()
	return stats, err
}

// GetOrgStats returns statistics grouped by reporting organization
func (s *Storage) GetOrgStats(ctx context.Context) ([]OrgStats, error) {
	rows, err := s.query(ctx, s.db, `
		SELECT org_name, COUNT(*) as reports
		FROM reports
		GROUP BY org_name
	`)
	if err != nil {
		err = fmt.Errorf("query org stats: %w", err)
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var stats []OrgStats
	for rows.Next() {
		var os OrgStats
		err = rows.Scan(&os.OrgName, &os.Reports)
		if err != nil {
			err = fmt.Errorf("scan org stats row: %w", err)
			return nil, err
		}
		stats = append(stats, os)
	}
	return stats, nil
}

// GetDispositionStats returns message counts grouped by disposition
func (s *Storage) GetDispositionStats(ctx context.Context) ([]DispositionStats, error) {
	rows, err := s.query(ctx, s.db, `
		SELECT COALESCE(disposition, 'unknown') as disposition,
		       SUM(count) as total_count
		FROM records
		GROUP BY disposition
	`)
	if err != nil {
		err = fmt.Errorf("query disposition stats: %w", err)
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var stats []DispositionStats
	for rows.Next() {
		var ds DispositionStats
		err = rows.Scan(&ds.Disposition, &ds.Count)
		if err != nil {
			err = fmt.Errorf("scan disposition stats row: %w", err)
			return nil, err
		}
		stats = append(stats, ds)
	}
	return stats, nil
}

// GetSPFStats returns SPF authentication result statistics
func (s *Storage) GetSPFStats(ctx context.Context) ([]AuthResultStats, error) {
	rows, err := s.query(ctx, s.db, `
		SELECT COALESCE(spf_result, 'unknown') as result,
		       SUM(count) as total_count
		FROM records
		GROUP BY spf_result
	`)
	if err != nil {
		err = fmt.Errorf("query SPF stats: %w", err)
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var stats []AuthResultStats
	for rows.Next() {
		var as AuthResultStats
		err = rows.Scan(&as.Result, &as.Count)
		if err != nil {
			err = fmt.Errorf("scan SPF stats row: %w", err)
			return nil, err
		}
		stats = append(stats, as)
	}
	return stats, nil
}

// GetDKIMStats returns DKIM authentication result statistics
func (s *Storage) GetDKIMStats(ctx context.Context) ([]AuthResultStats, error) {
	rows, err := s.query(ctx, s.db, `
		SELECT COALESCE(dkim_result, 'unknown') as result,
		       SUM(count) as total_count
		FROM records
		GROUP BY dkim_result
	`)
	if err != nil {
		err = fmt.Errorf("query DKIM stats: %w", err)
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var stats []AuthResultStats
	for rows.Next() {
		var as AuthResultStats
		err = rows.Scan(&as.Result, &as.Count)
		if err != nil {
			err = fmt.Errorf("scan DKIM stats row: %w", err)
			return nil, err
		}
		stats = append(stats, as)
	}
	return stats, nil
}
