package api

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gatecha-org/gatecha/internal/his"
	"github.com/gatecha-org/gatecha/internal/models"
	"github.com/gatecha-org/gatecha/internal/testutil"
	"gorm.io/gorm"
)

func TestRecordHISMonitor_SamplingOptIn(t *testing.T) {
	db := testutil.SetupTestDB(t)

	sampled := &models.APIKey{KeyID: "gk_sampled", HMACSecret: "x", HISSampling: true, Enabled: true}
	plain := &models.APIKey{KeyID: "gk_plain", HMACSecret: "x", HISSampling: false, Enabled: true}
	db.Create(sampled)
	db.Create(plain)

	signals := &his.Signals{DurationMs: 50, TimeToFirstMs: -1, PointerEvents: 0}

	recordHISMonitor(db, sampled, signals)
	recordHISMonitor(db, plain, signals)
	recordHISMonitor(db, nil, signals) // must be a safe no-op
	recordHISMonitor(db, sampled, nil) // nil signals: no-op

	var sampledRows, plainRows int64
	db.Model(&models.HISSample{}).Where("api_key_id = ?", sampled.ID).Count(&sampledRows)
	db.Model(&models.HISSample{}).Where("api_key_id = ?", plain.ID).Count(&plainRows)

	if sampledRows != 1 {
		t.Errorf("sampled key rows = %d, want 1", sampledRows)
	}
	if plainRows != 0 {
		t.Errorf("opted-out key rows = %d, want 0", plainRows)
	}

	// Monitor counters bump for every non-nil sample regardless of sampling.
	var sample models.HISSample
	if err := db.Where("api_key_id = ?", sampled.ID).First(&sample).Error; err != nil {
		t.Fatalf("load stored sample: %v", err)
	}
	if sample.DurationMs != 50 || !sample.BotSuspected {
		t.Errorf("stored sample = %+v, want DurationMs 50 and bot-suspected", sample)
	}
}

func TestHISCalibrationEndpoint(t *testing.T) {
	router, db := setupTestRouter(t)

	key := &models.APIKey{KeyID: "gk_cal", HMACSecret: "x", HISSampling: true, Enabled: true}
	db.Create(key)
	db.Create(&models.HISSample{APIKeyID: key.ID, Score: 0.9, BotSuspected: true})

	req := httptest.NewRequest("GET", "/api/admin/his/calibration", nil)
	req.Header.Set("Authorization", "Bearer "+getAdminToken(t))
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var cal models.HISCalibration
	if err := json.NewDecoder(w.Body).Decode(&cal); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if cal.Samples != 1 || cal.Suspected != 1 {
		t.Errorf("cal = %+v, want 1 sample / 1 suspected", cal)
	}
	if len(cal.ScoreHistogram) != 10 || cal.ScoreHistogram[9].Count != 1 {
		t.Errorf("histogram = %+v, want bucket9 == 1", cal.ScoreHistogram)
	}
}

// seedHISSamples stores two samples for one key and one for another, oldest
// first, shaped like the two populations the export exists to tell apart.
func seedHISSamples(t *testing.T, db *gorm.DB) (keyID, otherID int64) {
	t.Helper()
	key := &models.APIKey{KeyID: "gk_export", HMACSecret: "x", HISSampling: true, Enabled: true}
	other := &models.APIKey{KeyID: "gk_other", HMACSecret: "x", HISSampling: true, Enabled: true}
	db.Create(key)
	db.Create(other)

	now := time.Now().UTC()
	rows := []models.HISSample{
		{APIKeyID: key.ID, CreatedAt: now.Add(-2 * time.Hour), Score: 0, DurationMs: 19021, TimeToFirstMs: 20,
			PointerEvents: 204, PointerDistance: 2520, Keydowns: 46, KeyIntervalStdevMs: 236,
			TextFields: 3},
		{APIKeyID: key.ID, CreatedAt: now.Add(-1 * time.Hour), Score: 0.9, BotSuspected: true, DurationMs: 10, TimeToFirstMs: -1},
		{APIKeyID: other.ID, CreatedAt: now.Add(-30 * time.Minute), Score: 0.2, DurationMs: 8230, TimeToFirstMs: 632,
			PointerEvents: 1, Scrolls: 2},
		// Outside every window the tests ask for.
		{APIKeyID: key.ID, CreatedAt: now.AddDate(0, 0, -40), Score: 0.5},
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatalf("seed samples: %v", err)
	}
	return key.ID, other.ID
}

func getAdmin(t *testing.T, router http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("GET", path, nil)
	req.Header.Set("Authorization", "Bearer "+getAdminToken(t))
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func TestHISSamplesExport_JSON(t *testing.T) {
	router, db := setupTestRouter(t)
	keyID, _ := seedHISSamples(t, db)

	w := getAdmin(t, router, fmt.Sprintf("/api/admin/his/samples?key_id=%d", keyID))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var body struct {
		Samples   []models.HISSample `json:"samples"`
		Truncated bool               `json:"truncated"`
		Limit     int                `json:"limit"`
	}
	if err := json.NewDecoder(w.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Samples) != 2 {
		t.Fatalf("got %d samples, want the key's 2 inside the window", len(body.Samples))
	}
	if body.Samples[0].Keydowns != 46 || body.Samples[1].Score != 0.9 {
		t.Errorf("samples out of order or wrong: %+v", body.Samples)
	}
	if body.Truncated || body.Limit != models.HISSamplesExportLimit {
		t.Errorf("truncated = %v, limit = %d", body.Truncated, body.Limit)
	}
}

func TestHISSamplesExport_CSV(t *testing.T) {
	router, db := setupTestRouter(t)
	keyID, _ := seedHISSamples(t, db)

	w := getAdmin(t, router, fmt.Sprintf("/api/admin/his/samples?key_id=%d&days=7&format=csv", keyID))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); ct != "text/csv; charset=utf-8" {
		t.Errorf("Content-Type = %q", ct)
	}
	wantName := fmt.Sprintf(`attachment; filename="gatecha-his-samples-key-%d-7d.csv"`, keyID)
	if cd := w.Header().Get("Content-Disposition"); cd != wantName {
		t.Errorf("Content-Disposition = %q, want %q", cd, wantName)
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store like every other admin response", cc)
	}
	if tr := w.Header().Get(truncatedHeader); tr != "false" {
		t.Errorf("%s = %q, want false", truncatedHeader, tr)
	}

	records, err := csv.NewReader(w.Body).ReadAll()
	if err != nil {
		t.Fatalf("parse csv: %v", err)
	}
	if len(records) != 3 {
		t.Fatalf("got %d lines, want header + 2 rows", len(records))
	}
	if got := strings.Join(records[0], ","); got != strings.Join(hisSampleColumns, ",") {
		t.Errorf("header = %s", got)
	}
	// created_at is checked for shape only: its value is the seeding time.
	if _, err := time.Parse(time.RFC3339, records[1][0]); err != nil {
		t.Errorf("created_at %q is not RFC3339: %v", records[1][0], err)
	}
	wantHuman := []string{strconv.FormatInt(keyID, 10), "0", "false", "19021", "20", "204", "2520", "0", "0", "46", "236", "3"}
	if got := records[1][1:]; !slices.Equal(got, wantHuman) {
		t.Errorf("first row = %v, want %v", got, wantHuman)
	}
	wantBot := []string{strconv.FormatInt(keyID, 10), "0.9", "true", "10", "-1", "0", "0", "0", "0", "0", "0", "0"}
	if got := records[2][1:]; !slices.Equal(got, wantBot) {
		t.Errorf("second row = %v, want %v", got, wantBot)
	}
}

func TestHISSamplesExport_AllKeysWhenNoKeyGiven(t *testing.T) {
	router, db := setupTestRouter(t)
	seedHISSamples(t, db)

	w := getAdmin(t, router, "/api/admin/his/samples?format=csv")
	records, err := csv.NewReader(w.Body).ReadAll()
	if err != nil {
		t.Fatalf("parse csv: %v", err)
	}
	if len(records) != 4 {
		t.Errorf("got %d lines, want header + the 3 rows of the last 30 days", len(records))
	}
	if cd := w.Header().Get("Content-Disposition"); !strings.Contains(cd, "all-keys-30d") {
		t.Errorf("Content-Disposition = %q", cd)
	}
}

func TestHISSamplesExport_RejectsBadInput(t *testing.T) {
	router, _ := setupTestRouter(t)

	for _, path := range []string{
		"/api/admin/his/samples?key_id=abc",
		"/api/admin/his/samples?format=xml",
	} {
		if w := getAdmin(t, router, path); w.Code != http.StatusBadRequest {
			t.Errorf("%s: expected 400, got %d", path, w.Code)
		}
	}
}

func TestHISSamplesExport_RequiresAdmin(t *testing.T) {
	router, _ := setupTestRouter(t)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("GET", "/api/admin/his/samples", nil))
	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected 401 without a token, got %d", w.Code)
	}
}
