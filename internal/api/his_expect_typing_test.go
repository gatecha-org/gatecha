package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gatecha-org/gatecha/internal/models"
)

// typelessSignals is the shape reported in #309: a pointer path that reads as
// hand-driven, scrolling, an unhurried window, and not one keystroke. On its
// own it scores 0.
func typelessSignals() map[string]interface{} {
	return map[string]interface{}{
		"duration_ms":      29050,
		"time_to_first_ms": 1821,
		"pointer_events":   162,
		"pointer_distance": 6465,
		"scrolls":          5,
		"keydowns":         0,
	}
}

func expectTypingKey(t *testing.T, fields map[string]any) (http.Handler, *models.APIKey) {
	t.Helper()
	router, db := setupTestRouter(t)
	key, err := models.CreateAPIKey(db, "Contact form", "", 100, 60, "SHA-256")
	if err != nil {
		t.Fatalf("create key: %v", err)
	}
	if len(fields) > 0 {
		if err := models.UpdateAPIKeyFields(db, key.ID, fields); err != nil {
			t.Fatalf("configure key: %v", err)
		}
	}
	return router, key
}

// A key nobody configured keeps scoring this sample 0: the setting is a
// statement about the form, and an upgrade must not make it for the operator.
func TestHISExpectTyping_OffByDefault(t *testing.T) {
	router, key := expectTypingKey(t, nil)

	raw := postVerify(t, router, key, solvedBodyWith(t, key, typelessSignals()))
	if raw["ok"] != true || raw["his_bot_score"] != 0.0 || raw["his_bot_suspected"] != false {
		t.Errorf("got ok=%v score=%v suspected=%v, want true / 0 / false",
			raw["ok"], raw["his_bot_score"], raw["his_bot_suspected"])
	}
}

// Switched on without enforcement, it changes what is reported and nothing
// else: the verification still succeeds.
func TestHISExpectTyping_SuspectsATypelessSampleInMonitorMode(t *testing.T) {
	router, key := expectTypingKey(t, map[string]any{"his_expect_typing": true})

	raw := postVerify(t, router, key, solvedBodyWith(t, key, typelessSignals()))
	if raw["ok"] != true {
		t.Fatalf("ok = %v, want true without enforcement (error %v)", raw["ok"], raw["error"])
	}
	if raw["his_bot_score"] != 0.8 || raw["his_bot_suspected"] != true {
		t.Errorf("score=%v suspected=%v, want 0.8 / true", raw["his_bot_score"], raw["his_bot_suspected"])
	}
}

func TestHISExpectTyping_WithEnforcementRejectsATypelessSample(t *testing.T) {
	router, key := expectTypingKey(t, map[string]any{"his_expect_typing": true, "his_enforce": true})

	raw := postVerify(t, router, key, solvedBodyWith(t, key, typelessSignals()))
	if raw["ok"] != false || raw["error"] != "bot_suspected" {
		t.Errorf("got ok=%v error=%v, want a bot_suspected rejection", raw["ok"], raw["error"])
	}
}

func TestHISExpectTyping_WithEnforcementLetsATypedSampleThrough(t *testing.T) {
	router, key := expectTypingKey(t, map[string]any{"his_expect_typing": true, "his_enforce": true})

	typed := typelessSignals()
	typed["keydowns"] = 46
	typed["key_interval_stdev_ms"] = 236
	raw := postVerify(t, router, key, solvedBodyWith(t, key, typed))
	if raw["ok"] != true || raw["his_bot_score"] != 0.0 {
		t.Errorf("got ok=%v score=%v error=%v, want true / 0", raw["ok"], raw["his_bot_score"], raw["error"])
	}
}

// A request that carried no signals at all is never scored, so the setting
// cannot lock out an integration that has no collector.
func TestHISExpectTyping_IgnoresRequestsWithoutSignals(t *testing.T) {
	router, key := expectTypingKey(t, map[string]any{"his_expect_typing": true, "his_enforce": true})

	raw := postVerify(t, router, key, solvedBodyWith(t, key, nil))
	if raw["ok"] != true {
		t.Errorf("ok = %v, want true for a request without his_signals (error %v)", raw["ok"], raw["error"])
	}
}

func adminKeyRequest(t *testing.T, router http.Handler, method, path string, body map[string]any) (int, map[string]any) {
	t.Helper()
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(encoded))
	req.Header.Set("Authorization", "Bearer "+getAdminToken(t))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	var out map[string]any
	if err := json.NewDecoder(w.Body).Decode(&out); err != nil {
		t.Fatalf("decode %s %s: %v", method, path, err)
	}
	return w.Code, out
}

func TestHISExpectTyping_AdminAPICreatesAndUpdatesIt(t *testing.T) {
	router, db := setupTestRouter(t)

	code, created := adminKeyRequest(t, router, "POST", "/api/admin/keys", map[string]any{
		"name": "Contact form", "his_expect_typing": true,
	})
	if code != http.StatusCreated || created["his_expect_typing"] != true {
		t.Fatalf("create: status %d, his_expect_typing = %v", code, created["his_expect_typing"])
	}
	id := int64(created["id"].(float64))
	path := fmt.Sprintf("/api/admin/keys/%d", id)

	// An update that does not name the field leaves it as it was.
	code, renamed := adminKeyRequest(t, router, "PUT", path, map[string]any{"name": "Renamed"})
	if code != http.StatusOK || renamed["his_expect_typing"] != true {
		t.Errorf("rename: status %d, his_expect_typing = %v, want it untouched", code, renamed["his_expect_typing"])
	}

	code, cleared := adminKeyRequest(t, router, "PUT", path, map[string]any{"his_expect_typing": false})
	if code != http.StatusOK || cleared["his_expect_typing"] != false {
		t.Errorf("clear: status %d, his_expect_typing = %v, want false", code, cleared["his_expect_typing"])
	}
	stored, err := models.GetAPIKeyByID(db, id)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if stored.HISExpectTyping || stored.Name != "Renamed" {
		t.Errorf("stored row = expect typing %v, name %q", stored.HISExpectTyping, stored.Name)
	}
}

func TestHISExpectTyping_DefaultsToOffOnCreate(t *testing.T) {
	router, _ := setupTestRouter(t)

	code, created := adminKeyRequest(t, router, "POST", "/api/admin/keys", map[string]any{"name": "Plain"})
	if code != http.StatusCreated || created["his_expect_typing"] != false {
		t.Errorf("create: status %d, his_expect_typing = %v, want false", code, created["his_expect_typing"])
	}
}

func TestMCPUpdateKeyWritesExpectTyping(t *testing.T) {
	session, db, _ := connectWithTools(t, false)

	key, err := models.CreateAPIKey(db, "Fleet", "", 10000, 60, "SHA-256")
	if err != nil {
		t.Fatalf("CreateAPIKey failed: %v", err)
	}

	var updated mcpKeyView
	mustCall(t, session, "update_key", map[string]any{"id": key.ID, "his_expect_typing": true}, &updated)
	if !updated.HISExpectTyping {
		t.Error("answer must report his_expect_typing on")
	}
	stored, err := models.GetAPIKeyByID(db, key.ID)
	if err != nil {
		t.Fatalf("GetAPIKeyByID failed: %v", err)
	}
	if !stored.HISExpectTyping {
		t.Error("stored row must have his_expect_typing on")
	}

	// Renaming afterwards must not switch it back off.
	mustCall(t, session, "update_key", map[string]any{"id": key.ID, "name": "Fleet 2"}, &updated)
	if !updated.HISExpectTyping {
		t.Error("an update that omits his_expect_typing must leave it on")
	}
}
