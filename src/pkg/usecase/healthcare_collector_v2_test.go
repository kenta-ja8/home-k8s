package usecase

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func healthColumnsFixture() HealthColumns {
	return HealthColumns{
		Metric: "heartRate", Value: []string{"72", "73"},
		StartDate: []string{"2026-01-01T09:00:00+09:00", "2026-01-01T09:01:00+09:00"},
		EndDate:   []string{"2026-01-01T09:00:01+09:00", "2026-01-01T09:01:01+09:00"},
		Type:      []string{"Heart Rate", "Heart Rate"}, Unit: []string{"count/min", "count/min"},
		Duration: []string{"00:00:01", "00:00:01"}, Source: []string{"Test Watch", "Test Watch"},
		Name: []string{"Heart Rate", "Heart Rate"},
	}
}

func TestHealthColumnsPreserveRows(t *testing.T) {
	b := healthColumnsFixture()
	table, records, err := b.records()
	if err != nil || table != "h_heart_rates" || len(records) != 2 {
		t.Fatalf("unexpected result: %s, %d, %v", table, len(records), err)
	}
	for i, rec := range records {
		want, err := buildHealthRecord(Item{
			Value: b.Value[i], StartTime: b.StartDate[i], EndTime: b.EndDate[i],
			Type: b.Type[i], Unit: b.Unit[i], Duration: b.Duration[i],
			Source: b.Source[i], Name: b.Name[i],
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		want.BaseModel = rec.BaseModel
		if *want != rec {
			t.Fatalf("row %d differs from legacy conversion", i)
		}
	}
}

func TestHealthColumnsValidation(t *testing.T) {
	cases := map[string]func(*HealthColumns){
		"mismatched lengths": func(b *HealthColumns) { b.Source = []string{"one"} },
		"missing column":     func(b *HealthColumns) { b.Name = nil },
		"unknown metric":     func(b *HealthColumns) { b.Metric = "unknown" },
		"malformed date":     func(b *HealthColumns) { b.StartDate[0] = "invalid" },
		"reversed dates":     func(b *HealthColumns) { b.EndDate[0] = "2025-12-31T00:00:00Z" },
		"invalid duration":   func(b *HealthColumns) { b.Duration[0] = "invalid" },
		"too many records":   func(b *HealthColumns) { b.Value = make([]string, maxHealthSamples+1) },
	}
	for name, modify := range cases {
		t.Run(name, func(t *testing.T) {
			b := healthColumnsFixture()
			modify(&b)
			if _, _, err := b.records(); err == nil {
				t.Fatal("expected validation failure")
			}
		})
	}
}

func TestHealthColumnsMetrics(t *testing.T) {
	for metric, want := range map[string]string{
		"sleep": "h_sleep_records", "activeEnergy": "h_active_energies",
		"restingEnergy": "h_resting_energies", "mindfulMinute": "h_mindful_minutes",
	} {
		b := healthColumnsFixture()
		b.Metric = metric
		table, records, err := b.records()
		if err != nil || table != want {
			t.Fatalf("%s: got %s %v", metric, table, err)
		}
		if metric == "mindfulMinute" && records[0].Value != "72" {
			t.Fatal("mindful minute conversion differs from v1")
		}
	}
}

func TestUniqueHealthRecords(t *testing.T) {
	_, records, err := healthColumnsFixture().records()
	if err != nil {
		t.Fatal(err)
	}
	otherSource := records[0]
	otherSource.Source = "Other Test Watch"
	if got := uniqueHealthRecords([]HealthRecord{records[0], records[0], records[1], otherSource}); len(got) != 3 {
		t.Fatalf("got %d, want 3", len(got))
	}
}

func TestCollectV2EmptyAndInvalid(t *testing.T) {
	u := &HealthcareCollectorUsecase{}
	b := HealthColumns{
		Metric: "heartRate", Value: []string{}, StartDate: []string{}, EndDate: []string{},
		Type: []string{}, Unit: []string{}, Duration: []string{}, Source: []string{}, Name: []string{},
	}
	raw, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		body   []byte
		status int
	}{
		{raw, http.StatusOK},
		{[]byte(`{"metric":"heartRate"}`), http.StatusBadRequest},
		{append(append([]byte{}, raw...), []byte("{}")...), http.StatusBadRequest},
		{append(append([]byte{}, raw...), []byte(` "extra"`)...), http.StatusBadRequest},
		{[]byte(`{"metric":"heartRate","unknown":1}`), http.StatusBadRequest},
	} {
		w := httptest.NewRecorder()
		u.CollectV2(w, httptest.NewRequest(http.MethodPost, "/v2/healthcare-collect", bytes.NewReader(tc.body)))
		if w.Code != tc.status {
			t.Errorf("got %d want %d: %s", w.Code, tc.status, w.Body.String())
		}
		if w.Code == http.StatusOK && !strings.Contains(w.Body.String(), `"inserted":0`) {
			t.Errorf("unexpected empty response %s", w.Body.String())
		}
	}
}

func TestV2BulkLookupSQL(t *testing.T) {
	db, err := gorm.Open(postgres.Open("host=localhost user=test dbname=test sslmode=disable"), &gorm.Config{
		DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, records, err := healthColumnsFixture().records()
	if err != nil {
		t.Fatal(err)
	}
	sql, args := healthLookupQuery("h_heart_rates", true, records)
	if !strings.Contains(sql, "JOIN (VALUES") || !strings.Contains(sql, "CAST(? AS double precision)") || len(args) != 6 {
		t.Fatal("unexpected typed lookup")
	}
	insert := db.Table("h_heart_rates").Create(&records).Statement
	if !strings.Contains(insert.SQL.String(), "INSERT INTO") || !strings.Contains(insert.SQL.String(), "),(") {
		t.Fatalf("expected one multi-row insert: %s", insert.SQL.String())
	}
}

func TestHealthColumnsRejectNullElements(t *testing.T) {
	raw, err := json.Marshal(healthColumnsFixture())
	if err != nil {
		t.Fatal(err)
	}
	for _, payload := range []string{
		strings.Replace(string(raw), `"value":["72","73"]`, `"value":[null,"73"]`, 1),
		strings.Replace(string(raw), `"value":["72","73"]`, `"value":[72,"73"]`, 1),
		strings.Replace(string(raw), `"name":["Heart Rate","Heart Rate"]`, `"name":null`, 1),
	} {
		var b HealthColumns
		if err := json.Unmarshal([]byte(payload), &b); err == nil {
			t.Fatal("accepted non-string or null column")
		}
	}
}

func TestNumericDeduplication(t *testing.T) {
	b := healthColumnsFixture()
	b.Value[0] = "72.000"
	b.Value[1] = "7.2e1"
	b.StartDate[1] = b.StartDate[0]
	b.EndDate[1] = b.EndDate[0]
	_, rs, err := b.records()
	if err != nil {
		t.Fatal(err)
	}
	if len(uniqueHealthRecords(rs)) != 1 {
		t.Fatal("numeric aliases must deduplicate")
	}
	b.Value[0] = "NaN"
	if _, _, err = b.records(); err == nil {
		t.Fatal("expected invalid numeric values to fail")
	}
}
