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

// Shape of the automated submissions seen on production forms (#309): scroll
// activity, no keystrokes, and a pointer "path" of several hundred pixels made
// of two events. Before the fix the travel credit brought this to 0, the most
// human score there is.
func TestScore_PointerJumpIsNotCreditedAsTravel(t *testing.T) {
	jump := Signals{
		DurationMs:      8471,
		TimeToFirstMs:   104,
		PointerEvents:   2,
		PointerDistance: 840,
		Scrolls:         5,
	}
	if got := Score(jump); got != wPointerJump {
		t.Errorf("pointer jump = %v, want %v", got, wPointerJump)
	}
}

// The same distance travelled by hand, as measured on real submissions, keeps
// scoring 0.
func TestScore_SpreadPointerPathStillScoresZero(t *testing.T) {
	human := Signals{
		DurationMs:         19021,
		TimeToFirstMs:      20,
		PointerEvents:      204,
		PointerDistance:    2520,
		Keydowns:           46,
		KeyIntervalStdevMs: 236,
	}
	if got := Score(human); got != 0 {
		t.Errorf("hand-driven path = %v, want 0", got)
	}
}

func TestScore_PointerPathBoundaries(t *testing.T) {
	base := Signals{DurationMs: 5000, TimeToFirstMs: 800, Scrolls: 1}
	tests := []struct {
		name     string
		events   int
		distance float64
		touches  int
		want     float64
	}{
		// A quick flick: too few, too long steps for credit, too many for a jump.
		{"flick earns neither credit nor penalty", 4, 900, 0, 0},
		{"enough events but steps too long", 5, 601, 0, 0},
		{"three events are not a jump", 3, 840, 0, 0},
		{"two events are a jump", 2, 840, 0, wPointerJump},
		{"one event carrying a distance is a jump", 1, 840, 0, wPointerJump},
		// At or under pointerTravelPx there is no meaningful travel to judge.
		{"short hop is not a jump", 2, 50, 0, 0},
		{"taps far apart are left alone", 2, 840, 2, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := base
			s.PointerEvents, s.PointerDistance, s.Touches = tc.events, tc.distance, tc.touches
			if got := Score(s); got != tc.want {
				t.Errorf("Score = %v, want %v", got, tc.want)
			}
		})
	}
}

// The credit itself is only visible against a penalty: a fast window costs
// 0.20, and travel spread over enough small steps is what cancels it.
func TestScore_TravelCreditNeedsASpreadPath(t *testing.T) {
	fast := Signals{DurationMs: 150, TimeToFirstMs: 60, Scrolls: 1}

	spread := fast
	spread.PointerEvents, spread.PointerDistance = 5, 600 // 4 steps of 150 px
	if got := Score(spread); got != 0 {
		t.Errorf("spread path = %v, want the credit to cancel the fast window", got)
	}

	sparse := fast
	sparse.PointerEvents, sparse.PointerDistance = 4, 600
	if got := Score(sparse); got != wInstantSolve {
		t.Errorf("sparse path = %v, want %v with no credit", got, wInstantSolve)
	}
}

// A jump alone must stay under the no-evidence tier, so that it never ranks a
// visitor above the one whose collector observed nothing.
func TestScore_PointerJumpStaysBelowNoEvidence(t *testing.T) {
	got := Score(Signals{DurationMs: 5000, TimeToFirstMs: 800, PointerEvents: 2, PointerDistance: 840})
	if got >= noEvidenceScore {
		t.Errorf("pointer jump alone = %v, want below %v", got, noEvidenceScore)
	}
}

// From a base of 0 a wrongly granted credit is invisible, since the score is
// floored there. Against the fast-window penalty, one pixel past the average
// step limit has to cost the credit.
func TestScore_TravelCreditStopsAtTheStepLimit(t *testing.T) {
	s := Signals{DurationMs: 150, TimeToFirstMs: 60, Scrolls: 1, PointerEvents: 5, PointerDistance: 601}
	if got := Score(s); got != wInstantSolve {
		t.Errorf("4 steps averaging over 150 px = %v, want %v with no credit", got, wInstantSolve)
	}
}

// A jump is only kept under the suspect threshold on its own. Landing inside
// an instant window with an instant first event, it stacks to exactly the
// default threshold and is suspected.
func TestScore_PointerJumpStacksWithTimingPenalties(t *testing.T) {
	s := Signals{DurationMs: 150, TimeToFirstMs: 20, PointerEvents: 2, PointerDistance: 840}
	got := Score(s)
	if got != 0.8 {
		t.Errorf("jump in an instant window = %v, want 0.8", got)
	}
	if !IsBotSuspected(got) {
		t.Errorf("jump in an instant window should be suspected, got %v", got)
	}
}

// Mouse-simulating form fillers previously scored 0: pointer travel credit wiped
// every other signal, and zero keystrokes were ignored. On a form with text
// fields that silence has to move the score off 0 without reaching the default
// suspect threshold, because autofill looks the same.
func TestScore_ZeroKeystrokesOnFormIsModerate(t *testing.T) {
	s := Signals{
		DurationMs:      3500,
		TimeToFirstMs:   400,
		PointerEvents:   42,
		PointerDistance: 640,
		Scrolls:         2,
		Keydowns:        0,
		TextFields:      4,
	}
	got := Score(s)
	if got != 0.5 {
		t.Errorf("zero keystrokes on a form with pointer travel = %v, want 0.5", got)
	}
	if IsBotSuspected(got) {
		t.Errorf("autofill-like silence must not be bot-suspected by default, got %.2f", got)
	}
	if !IsBotSuspectedAt(got, 0.5) {
		t.Errorf("zero keystrokes on a form should meet a 0.5 threshold, got %.2f", got)
	}
}

func TestScore_TypedFormKeepsCleanScore(t *testing.T) {
	s := Signals{
		DurationMs:         3500,
		TimeToFirstMs:      400,
		PointerEvents:      42,
		PointerDistance:    640,
		Scrolls:            2,
		Keydowns:           12,
		KeyIntervalStdevMs: 35,
		TextFields:         4,
	}
	if got := Score(s); got != 0 {
		t.Errorf("typed form with pointer travel = %v, want 0", got)
	}
}

func TestScore_BareWidgetZeroKeystrokesStayClean(t *testing.T) {
	// Keydowns are 0 on a bare widget by design. Without text fields the
	// previous human-like score must not change.
	s := Signals{
		DurationMs:      5000,
		TimeToFirstMs:   800,
		PointerEvents:   40,
		PointerDistance: 400,
	}
	if got := Score(s); got != 0 {
		t.Errorf("bare widget with pointer travel = %v, want 0", got)
	}
}

func TestScore_ZeroKeystrokesWithoutMotionStayOnNoEvidenceTier(t *testing.T) {
	// Keyboard-only visitors already sit at 0.70. Adding the keystroke penalty
	// on top would push autofill-plus-keyboard-only over the default threshold.
	s := Signals{
		DurationMs:    4000,
		TimeToFirstMs: -1,
		TextFields:    4,
	}
	if got := Score(s); got != 0.7 {
		t.Errorf("no-motion form with zero keystrokes = %v, want 0.7", got)
	}
}

// zeroKeystrokeFormSample is a form with text fields submitted with pointer
// travel spread over many small steps, scrolling, and not one keystroke.
func zeroKeystrokeFormSample() Signals {
	s := typelessSample()
	s.TextFields = 4
	return s
}

// Without any setting, text fields and zero keydowns add the automatic 0.50,
// and the withheld travel credit is what keeps it there.
func TestScoreWith_TextFieldsZeroKeydownsAddHalfWithoutSetting(t *testing.T) {
	s := zeroKeystrokeFormSample()
	got := ScoreWith(s, Options{})
	if got != wNoKeystrokes {
		t.Errorf("text fields with zero keydowns and no setting = %v, want %v", got, wNoKeystrokes)
	}
	if IsBotSuspected(got) {
		t.Errorf("the automatic weight must stay under the default threshold, got %v", got)
	}
}

// The per-key setting is added after the clamp, on top of the automatic weight,
// so the 0.80 floor holds and the sample is suspected at the default threshold.
func TestScoreWith_ExpectTypingStillFloorsTextFieldsZeroKeydowns(t *testing.T) {
	s := zeroKeystrokeFormSample()
	got := ScoreWith(s, Options{ExpectTyping: true})
	if got < wNoTyping {
		t.Errorf("text fields with zero keydowns and the setting on = %v, want at least %v", got, wNoTyping)
	}
	if !IsBotSuspected(got) {
		t.Errorf("the setting must still suspect the sample at the default threshold, got %v", got)
	}

	// A typed form is left alone by both.
	typed := s
	typed.Keydowns = 12
	typed.KeyIntervalStdevMs = 35
	if got := ScoreWith(typed, Options{ExpectTyping: true}); got != 0 {
		t.Errorf("typed form = %v, want 0", got)
	}
}

// A pointer jump keeps its own weight next to the zero-keystroke weight: the
// two describe different things and stack, up to the automatic rule's cap.
func TestScore_PointerJumpStillAddsItsWeightOnAZeroKeystrokeForm(t *testing.T) {
	jump := Signals{
		DurationMs:      8471,
		TimeToFirstMs:   104,
		PointerEvents:   2,
		PointerDistance: 840,
		Scrolls:         5,
	}
	if got := Score(jump); got != wPointerJump {
		t.Fatalf("precondition: pointer jump without text fields = %v, want %v", got, wPointerJump)
	}
	jump.TextFields = 4
	if got := Score(jump); got != noEvidenceScore {
		t.Errorf("pointer jump on a form with text fields and zero keydowns = %v, want %v", got, noEvidenceScore)
	}

	// The same distance spread over many events is not a jump and scores lower.
	spread := jump
	spread.PointerEvents = 42
	if got := Score(spread); got != wNoKeystrokes {
		t.Errorf("spread path on a form with text fields and zero keydowns = %v, want %v", got, wNoKeystrokes)
	}
}

func TestScore_ZeroKeystrokeRuleIsCapped(t *testing.T) {
	tests := []struct {
		name        string
		signals     Signals
		withoutRule float64
		want        float64
	}{
		{
			name:        "below the cap is unchanged",
			signals:     Signals{DurationMs: 3500, TimeToFirstMs: 400, PointerEvents: 42, PointerDistance: 640},
			withoutRule: 0,
			want:        0.5,
		},
		{
			name:        "above the cap stops at 0.70",
			signals:     Signals{DurationMs: 8471, TimeToFirstMs: 104, PointerEvents: 2, PointerDistance: 840, Scrolls: 5},
			withoutRule: 0.5,
			want:        0.7,
		},
		{
			name:        "score without the rule already above 0.70 is kept",
			signals:     Signals{DurationMs: 150, TimeToFirstMs: 20, PointerEvents: 2, PointerDistance: 840},
			withoutRule: 0.8,
			want:        0.8,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Score(tc.signals); got != tc.withoutRule {
				t.Fatalf("precondition: score without the rule = %v, want %v", got, tc.withoutRule)
			}
			s := tc.signals
			s.TextFields = 4
			if got := Score(s); got != tc.want {
				t.Errorf("Score = %v, want %v", got, tc.want)
			}
			if got := ScoreWith(s, Options{ExpectTyping: true}); got != 1 {
				t.Errorf("ScoreWith expect typing = %v, want 1", got)
			}
		})
	}
}
