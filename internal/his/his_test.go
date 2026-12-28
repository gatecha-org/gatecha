package his

import "testing"

func TestScore_HumanLikeIsLow(t *testing.T) {
	// Real pointer travel over a sensible window, with typing jitter.
	s := Signals{
		DurationMs:         3500,
		TimeToFirstMs:      400,
		PointerEvents:      42,
		PointerDistance:    640,
		Scrolls:            2,
		Keydowns:           12,
		KeyIntervalStdevMs: 35,
	}
	got := Score(s)
	if got >= 0.3 {
		t.Errorf("human-like interaction should score low, got %.2f", got)
	}
	if IsBotSuspected(got) {
		t.Errorf("human-like interaction must not be bot-suspected, got %.2f", got)
	}
}

func TestScore_NoMotionInstantIsHigh(t *testing.T) {
	// Solved instantly with zero motion of any kind — classic headless bot.
	s := Signals{
		DurationMs:    10,
		TimeToFirstMs: -1, // never interacted
	}
	got := Score(s)
	if !IsBotSuspected(got) {
		t.Errorf("no-motion instant solve should be bot-suspected, got %.2f", got)
	}
}

func TestScore_EmptySignalsLeanBotButNotCertain(t *testing.T) {
	// A completely zero value (collector missing) should lean bot-ward without
	// reaching certainty — absence of data is not proof of automation.
	got := Score(Signals{})
	if got <= 0 {
		t.Errorf("empty signals should lean bot-ward, got %.2f", got)
	}
	if got >= 1 {
		t.Errorf("empty signals must not be certain, got %.2f", got)
	}
}

func TestScore_IsClampedTo01(t *testing.T) {
	// Maximal bot evidence must not exceed 1.
	high := Score(Signals{DurationMs: 0, TimeToFirstMs: 0})
	if high < 0 || high > 1 {
		t.Errorf("score out of range: %.2f", high)
	}
	// Strong human evidence must not go below 0.
	low := Score(Signals{
		DurationMs:         5000,
		TimeToFirstMs:      800,
		PointerEvents:      60,
		PointerDistance:    2000,
		KeyIntervalStdevMs: 50,
	})
	if low < 0 || low > 1 {
		t.Errorf("score out of range: %.2f", low)
	}
}

func TestScore_PointerTravelMitigatesNoMotionAbsence(t *testing.T) {
	// Pointer travel present but a fast window: travel credit should keep it
	// below the suspect threshold.
	s := Signals{DurationMs: 150, TimeToFirstMs: 60, PointerEvents: 20, PointerDistance: 300}
	if got := Score(s); IsBotSuspected(got) {
		t.Errorf("meaningful pointer travel should avoid bot suspicion, got %.2f", got)
	}
}

// The weights are all multiples of 0.1, so scores must land on that ladder
// exactly. Summed as raw float64 this combination is 0.8999999999999999, which
// would reach an integrator's "score >= 0.9" as false.
func TestScore_LandsOnTheTenthsLadder(t *testing.T) {
	got := Score(Signals{DurationMs: 10, TimeToFirstMs: -1})
	if got != 0.9 {
		t.Errorf("score = %v, want exactly 0.9", got)
	}
}

// An empty sample and a sample reporting "no interaction happened" are not the
// same claim, and must not score the same: the first is missing data, the
// second is evidence.
func TestScore_EmptySampleIsNotEvidenceButSilenceIs(t *testing.T) {
	absent := Score(Signals{})
	if absent != noEvidenceScore {
		t.Errorf("empty sample = %v, want the no-evidence tier %v", absent, noEvidenceScore)
	}
	if IsBotSuspected(absent) {
		t.Error("a missing collector must not be suspected on its own")
	}

	// Same emptiness, but the collector ran and reported no first interaction.
	reported := Score(Signals{TimeToFirstMs: -1})
	if !IsBotSuspected(reported) {
		t.Errorf("a collector reporting no interaction should be suspected, got %v", reported)
	}
}

// Shape reported in #309: a pointer path that reads as hand-driven, scrolling,
// an unhurried window, and not one keystroke. It scores 0 on its own.
func typelessSample() Signals {
	return Signals{DurationMs: 29050, TimeToFirstMs: 1821, PointerEvents: 162, PointerDistance: 6465, Scrolls: 5}
}

func TestScoreWith_NoOptionsIsScore(t *testing.T) {
	for _, s := range []Signals{{}, typelessSample(), {DurationMs: 10, TimeToFirstMs: -1}} {
		if got, want := ScoreWith(s, Options{}), Score(s); got != want {
			t.Errorf("ScoreWith(%+v, no options) = %v, want Score = %v", s, got, want)
		}
	}
}

func TestScoreWith_ExpectTypingSuspectsATypelessSample(t *testing.T) {
	s := typelessSample()
	if got := Score(s); got != 0 {
		t.Fatalf("precondition: the sample should score 0 on its own, got %v", got)
	}
	got := ScoreWith(s, Options{ExpectTyping: true})
	if got != wNoTyping {
		t.Errorf("typeless sample = %v, want %v", got, wNoTyping)
	}
	if !IsBotSuspected(got) {
		t.Errorf("typeless sample on a form expecting typing must be suspected at the default threshold, got %v", got)
	}
}

func TestScoreWith_ExpectTypingLeavesTypedSamplesAlone(t *testing.T) {
	opts := Options{ExpectTyping: true}

	// One keystroke is typing: pasting with the keyboard produces two.
	pasted := typelessSample()
	pasted.Keydowns = 2
	if got := ScoreWith(pasted, opts); got != 0 {
		t.Errorf("sample with keystrokes = %v, want 0", got)
	}

	// The visitor this weight was sized around: keyboard only, typed the form.
	keyboardOnly := Signals{DurationMs: 40000, TimeToFirstMs: 900, Keydowns: 180, KeyIntervalStdevMs: 140}
	got := ScoreWith(keyboardOnly, opts)
	if got != Score(keyboardOnly) {
		t.Errorf("keyboard-only typist = %v, want it unchanged at %v", got, Score(keyboardOnly))
	}
	if IsBotSuspected(got) {
		t.Errorf("keyboard-only typist must stay under the default threshold, got %v", got)
	}
}

func TestScoreWith_ExpectTypingStacksAndClamps(t *testing.T) {
	// No motion, no pointer path, no keystroke: 0.70 + 0.80 stops at 1.
	silent := Signals{DurationMs: 20000, TimeToFirstMs: -1}
	if got := ScoreWith(silent, Options{ExpectTyping: true}); got != 1 {
		t.Errorf("silent sample = %v, want 1", got)
	}
}

// An empty sample says the collector saw nothing, which is not the same claim
// as "nothing was typed".
func TestScoreWith_ExpectTypingKeepsEmptySampleAtNoEvidence(t *testing.T) {
	if got := ScoreWith(Signals{}, Options{ExpectTyping: true}); got != noEvidenceScore {
		t.Errorf("empty sample = %v, want the no-evidence tier %v", got, noEvidenceScore)
	}
}

// The setting raises a score; suspicion stays the threshold's call. A key that
// raised its threshold above the weight does not suspect on this ground alone.
func TestScoreWith_ExpectTypingDoesNotOverrideAHigherThreshold(t *testing.T) {
	got := ScoreWith(typelessSample(), Options{ExpectTyping: true})
	if IsBotSuspectedAt(got, 0.9) {
		t.Errorf("score %v must not be suspected at a 0.9 threshold", got)
	}
}

// Two keystrokes give one interval and so no measurable rhythm: the typing
// credit is not earned and a keyboard-only sample stays at the no-motion tier,
// with or without the setting, and under the default threshold.
func TestScoreWith_ExpectTypingLeavesAShortKeyboardOnlySampleAtNoMotion(t *testing.T) {
	s := Signals{DurationMs: 40000, TimeToFirstMs: 900, Keydowns: 2}
	got := ScoreWith(s, Options{ExpectTyping: true})
	if got != Score(s) || got != noEvidenceScore {
		t.Errorf("short keyboard-only sample = %v, want it unchanged at %v", got, noEvidenceScore)
	}
	if IsBotSuspected(got) {
		t.Errorf("short keyboard-only sample must stay under the default threshold, got %v", got)
	}
}
