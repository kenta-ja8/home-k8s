package usecase

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// Run only against an isolated, disposable PostgreSQL test database:
// HEALTH_V2_TEST_DSN='host=127.0.0.1 ...' go test ./pkg/usecase -run TestCollectV2Postgres -v
// All test data lives in a connection-local temporary table; no permanent
// schema or records are modified. The production DSN must never be used.
func TestCollectV2Postgres(t *testing.T) {
	dsn := os.Getenv("HEALTH_V2_TEST_DSN")
	if dsn == "" {
		t.Skip("requires an isolated PostgreSQL test server")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
		Logger: gormlogger.Default.LogMode(gormlogger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetMaxOpenConns(1)
	conn.SetMaxIdleConns(1)
	if err := db.Exec(`CREATE TEMP TABLE h_heart_rates (
        id text PRIMARY KEY, created_at timestamptz, updated_at timestamptz,
        value double precision, start_time timestamptz NOT NULL, end_time timestamptz NOT NULL,
        type_code text, unit text, duration text, duration_seconds integer, source text NOT NULL,
        name text
    )`).Error; err != nil {
		t.Fatal(err)
	}
	// Prove the table resolves to our temp schema before calling the handler.
	var temporary bool
	if err := db.Raw(`SELECT relpersistence = 't' FROM pg_class WHERE oid = 'h_heart_rates'::regclass`).Scan(&temporary).Error; err != nil || !temporary {
		t.Fatal("temporary table not selected")
	}
	u := &HealthcareCollectorUsecase{db: db}
	const size = 1001
	b := HealthColumns{Metric: "heartRate"}
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < size; i++ {
		at := base.Add(time.Duration(i) * time.Minute)
		b.Value = append(b.Value, fmt.Sprint(70+i%7))
		b.StartDate = append(b.StartDate, at.Format(time.RFC3339))
		b.EndDate = append(b.EndDate, at.Add(time.Second).Format(time.RFC3339))
		b.Type = append(b.Type, "Heart Rate")
		b.Unit = append(b.Unit, "count/min")
		b.Duration = append(b.Duration, "00:00:01")
		b.Source = append(b.Source, "Synthetic Watch")
		b.Name = append(b.Name, "Heart Rate")
	}
	request := func(body HealthColumns, want int) {
		t.Helper()
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		start := time.Now()
		u.CollectV2(w, httptest.NewRequest(http.MethodPost, "/v2/healthcare-collect", bytes.NewReader(data)))
		if w.Code != http.StatusOK {
			t.Fatalf("response status %d", w.Code)
		}
		var response struct {
			Received int
			Inserted int
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		if response.Received != len(body.Value) || response.Inserted != want {
			t.Fatalf("received %d inserted %d; want %d / %d", response.Received, response.Inserted, len(body.Value), want)
		}
		t.Logf("received=%d inserted=%d elapsed=%s", response.Received, response.Inserted, time.Since(start))
	}
	request(b, size)
	request(b, 0)
	b.Value[0] = "70.000"
	request(b, 0)
	if os.Getenv("HEALTH_V2_COMPARE_LEGACY") == "1" {
		if err := db.Exec("CREATE TEMP TABLE h_heart_rates_legacy_test (LIKE h_heart_rates INCLUDING ALL)").Error; err != nil {
			t.Fatal(err)
		}
		items := make([]Item, size)
		for i := range items {
			items[i] = Item{Value: b.Value[i], StartTime: b.StartDate[i], EndTime: b.EndDate[i],
				Type: b.Type[i], Unit: b.Unit[i], Duration: b.Duration[i], Source: b.Source[i], Name: b.Name[i]}
		}
		for _, name := range []string{"insert", "retry"} {
			start := time.Now()
			if err := u.save(context.Background(), items, "h_heart_rates_legacy_test", nil); err != nil {
				t.Fatal(err)
			}
			t.Logf("legacy %s=%s", name, time.Since(start))
		}
		var n int64
		if err := db.Table("h_heart_rates_legacy_test").Count(&n).Error; err != nil || n != size {
			t.Fatalf("legacy count=%d", n)
		}
	}
	b.Source[0] = "Another Synthetic Watch"
	request(b, 1)
	var count int64
	if err := db.Table("h_heart_rates").Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != size+1 {
		t.Fatalf("count=%d; want %d", count, size+1)
	}
	if os.Getenv("HEALTH_V2_SIZED_TEST") == "1" {
		// Approximate current production table row count with synthetic old data.
		if err := db.Exec(`INSERT INTO h_heart_rates(id,value,start_time,end_time,source)
          SELECT 'synthetic-old-'||n, 70, '2025-01-01'::timestamptz + n*interval '1 minute',
           '2025-01-01'::timestamptz + n*interval '1 minute', 'Synthetic Watch'
          FROM generate_series(1,137000) AS n`).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Exec("ANALYZE h_heart_rates").Error; err != nil {
			t.Fatal(err)
		}
		t.Log("sized table: 138002 synthetic rows")
		request(b, 0)
	}
}
