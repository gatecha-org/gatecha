package api

import (
	"encoding/csv"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/gatecha-org/gatecha/internal/models"
)

// truncatedHeader tells a CSV consumer what the JSON form says in its body:
// the window held more rows than one export carries.
const truncatedHeader = "X-GateCHA-Truncated"

// hisSampleColumns is the CSV header. The names are the JSON field names, so a
// row reads the same in either format and matches `his_signals` on /verify.
var hisSampleColumns = []string{
	"created_at", "api_key_id", "score", "bot_suspected",
	"duration_ms", "time_to_first_ms", "pointer_events", "pointer_distance",
	"scrolls", "touches", "keydowns", "key_interval_stdev_ms", "text_fields",
}

// hisWindowFromQuery reads the `days` and `key_id` parameters shared by the HIS
// admin endpoints. A missing or unusable `days` falls back to 30; a `key_id`
// that is not a number is an error, since silently widening the query to every
// key would answer a different question from the one asked.
func hisWindowFromQuery(r *http.Request) (days int, keyID *int64, err error) {
	days = 30
	if d := r.URL.Query().Get("days"); d != "" {
		if parsed, perr := strconv.Atoi(d); perr == nil && parsed > 0 {
			days = parsed
		}
	}
	if k := r.URL.Query().Get("key_id"); k != "" {
		parsed, perr := strconv.ParseInt(k, 10, 64)
		if perr != nil {
			return 0, nil, perr
		}
		keyID = &parsed
	}
	return days, keyID, nil
}

// GET /api/admin/his/samples
//
// Exports the stored samples behind the calibration histogram, one row per
// scored submission, so a score can be traced back to the signals that produced
// it. JSON by default, like the rest of the admin API; `?format=csv` returns
// the same rows as a spreadsheet-ready attachment.
//
// The score in each row is the one assigned when the sample came in. It is not
// recomputed, so rows stored before a change to the heuristic keep the score
// the old heuristic gave them.
func (h *AdminHandler) HISSamples(w http.ResponseWriter, r *http.Request) {
	days, keyID, err := hisWindowFromQuery(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": errInvalidKeyID})
		return
	}

	format := r.URL.Query().Get("format")
	if format != "" && format != "json" && format != "csv" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "format must be json or csv"})
		return
	}

	samples, truncated, err := models.ListHISSamples(h.DB, keyID, days, models.HISSamplesExportLimit)
	if err != nil {
		slog.Error("failed to export HIS samples", "error", err, "key_id", keyID, "days", days)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to fetch samples"})
		return
	}

	if format == "csv" {
		writeHISSamplesCSV(w, samples, truncated, keyID, days)
		return
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"samples":   samples,
		"truncated": truncated,
		"limit":     models.HISSamplesExportLimit,
	})
}

func writeHISSamplesCSV(w http.ResponseWriter, samples []models.HISSample, truncated bool, keyID *int64, days int) {
	scope := "all-keys"
	if keyID != nil {
		scope = "key-" + strconv.FormatInt(*keyID, 10)
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="gatecha-his-samples-%s-%dd.csv"`, scope, days))
	w.Header().Set(truncatedHeader, strconv.FormatBool(truncated))
	// Same policy as writeJSON: an authenticated, per-request payload that no
	// browser or intermediary should keep.
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)

	cw := csv.NewWriter(w)
	_ = cw.Write(hisSampleColumns)
	for _, s := range samples {
		_ = cw.Write(hisSampleRecord(s))
	}
	cw.Flush()
	// The status line is already on the wire, so a failure here can only be
	// logged: the client sees a short file.
	if err := cw.Error(); err != nil {
		slog.Error("failed to write HIS samples CSV", "error", err)
	}
}

func hisSampleRecord(s models.HISSample) []string {
	float := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	return []string{
		s.CreatedAt.UTC().Format(time.RFC3339),
		strconv.FormatInt(s.APIKeyID, 10),
		float(s.Score),
		strconv.FormatBool(s.BotSuspected),
		strconv.Itoa(s.DurationMs),
		strconv.Itoa(s.TimeToFirstMs),
		strconv.Itoa(s.PointerEvents),
		float(s.PointerDistance),
		strconv.Itoa(s.Scrolls),
		strconv.Itoa(s.Touches),
		strconv.Itoa(s.Keydowns),
		float(s.KeyIntervalStdevMs),
		strconv.Itoa(s.TextFields),
	}
}
