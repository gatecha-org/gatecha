// Package his implements a lightweight, self-hosted "Human Interaction
// Signature": it scores aggregate client interaction signals to estimate the
// probability that a verification was automated.
//
// This is GateCHA's open-source take on the Human Interaction Signature concept
// found in ALTCHA Sentinel. It deliberately consumes only privacy-preserving aggregates
// (counts, distances, durations, timing variance) — never raw coordinates,
// timestamps, or key contents — so it leaks nothing about what the user typed
// or where they pointed.
//
// The score is advisory. In "Monitor" mode callers log it and move on; they
// never change a verification outcome based on it.
package his

import "math"

// Signals is the privacy-preserving aggregate of a single interaction window,
// produced by the client collector. All fields are optional; a zero value means
// "not observed". Negative sentinels (-1) distinguish "no interaction happened"
// from "happened at t=0" for the timing fields.
type Signals struct {
	// DurationMs is how long the interaction window was observed.
	DurationMs int `json:"duration_ms"`
	// TimeToFirstMs is the delay until the first interaction event; -1 if none.
	TimeToFirstMs int `json:"time_to_first_ms"`
	// PointerEvents counts sampled pointer/mouse move events.
	PointerEvents int `json:"pointer_events"`
	// PointerDistance is the total pointer path length in CSS pixels.
	PointerDistance float64 `json:"pointer_distance"`
	// Scrolls counts scroll events.
	Scrolls int `json:"scrolls"`
	// Touches counts touch events.
	Touches int `json:"touches"`
	// Keydowns counts key-down events (host forms only; 0 for a bare widget).
	Keydowns int `json:"keydowns"`
	// KeyIntervalStdevMs is the standard deviation of inter-keydown intervals;
	// genuine typing has natural jitter, scripted input tends toward 0.
	KeyIntervalStdevMs float64 `json:"key_interval_stdev_ms"`
	// TextFields counts typable inputs observed by the collector (text, email,
	// textarea, and similar). A bare widget reports 0. Zero also means an older
	// collector that did not send the field, so those clients keep the previous
	// score.
	TextFields int `json:"text_fields"`
}

// Heuristic weights and thresholds. These are intentionally simple and
// transparent; Monitor mode exists precisely to calibrate them against real
// traffic before any enforcement is considered. Tuning here is expected.
const (
	// BotSuspectThreshold is the probability at/above which a sample is counted
	// as automation-suspected for Monitor statistics.
	BotSuspectThreshold = 0.8

	wNoMotion      = 0.50 // no pointer/scroll/touch motion at all
	wNoPointerPath = 0.20 // solved without any pointer travel or touch
	wInstantSolve  = 0.20 // window closed almost immediately
	wInstantFirst  = 0.10 // first interaction landed implausibly fast
	wPointerJump   = 0.50 // the whole pointer path is a single leap
	wNoKeystrokes  = 0.50 // form with text fields submitted with no keydowns
	mPointerTravel = 0.30 // credit for meaningful pointer travel
	mKeyJitter     = 0.20 // credit for natural typing jitter

	// noEvidenceScore is what a sample carrying no data at all is worth: bot-ward,
	// but short of BotSuspectThreshold, since a missing collector is not proof of
	// automation. Equals wNoMotion + wNoPointerPath by construction.
	noEvidenceScore = 0.70

	instantSolveMs  = 200 // below this, a solve is suspiciously fast
	instantFirstMs  = 50  // below this, the first event is suspiciously early
	pointerTravelPx = 50.0
	keyJitterMs     = 5.0

	// A hand moving a mouse reports its path in many small steps: real
	// submissions measured on production forms carry 200 to 360 pointer events
	// at roughly 10 px each. Scripted input sets the pointer down where it needs
	// it: the automated submissions on the same forms carry one or two events,
	// 550 to 840 px apart. Travel is therefore only credited as human when it is
	// spread over at least minPathEvents events averaging no more than
	// maxPathStepPx each, and a path made of at most jumpMaxEvents events is
	// counted against the sample. The two bounds are far apart on purpose: a
	// quick flick to the submit button, or a collector that samples sparsely,
	// lands in between, where it earns no credit and no penalty.
	minPathEvents = 5
	maxPathStepPx = 150.0
	jumpMaxEvents = 2
)

// pointerPathIsSpread reports whether the pointer travel in s is made of enough
// small steps to be read as a hand-driven path.
func pointerPathIsSpread(s Signals) bool {
	if s.PointerEvents < minPathEvents {
		return false
	}
	// n events describe n-1 segments: the first one has no previous position.
	return s.PointerDistance/float64(s.PointerEvents-1) <= maxPathStepPx
}

// pointerJumped reports whether s shows meaningful pointer travel covered in a
// single leap. Touch input is left alone: successive taps legitimately report
// positions far apart with nothing in between.
func pointerJumped(s Signals) bool {
	return s.Touches == 0 &&
		s.PointerDistance > pointerTravelPx &&
		s.PointerEvents <= jumpMaxEvents
}

// pointerTravelled reports whether s shows pointer travel worth crediting as
// human: long enough, and spread over a hand-driven path.
func pointerTravelled(s Signals) bool {
	return s.PointerDistance > pointerTravelPx && pointerPathIsSpread(s)
}

// motionEvents counts every pointer, scroll and touch event in s.
func motionEvents(s Signals) int {
	return s.PointerEvents + s.Scrolls + s.Touches
}

// filledWithoutKeystrokes reports the programmatic-fill pattern: a form with
// text fields whose fields were populated without typing. It requires motion, so
// keyboard-only visitors stay on the existing 0.70 no-motion tier.
func filledWithoutKeystrokes(s Signals) bool {
	return s.TextFields > 0 && s.Keydowns == 0 && motionEvents(s) > 0
}

// penalties sums the bot-leaning weights that apply to s whatever the form
// around the widget looks like.
func penalties(s Signals) float64 {
	score := 0.0

	if motionEvents(s) == 0 {
		score += wNoMotion
	}
	if s.PointerDistance == 0 && s.Touches == 0 {
		score += wNoPointerPath
	}
	// DurationMs <= 0 means the window was never really open; treat as instant.
	if s.DurationMs >= 0 && s.DurationMs < instantSolveMs {
		score += wInstantSolve
	}
	if s.TimeToFirstMs >= 0 && s.TimeToFirstMs < instantFirstMs {
		score += wInstantFirst
	}

	// Stays below noEvidenceScore on its own: a visitor driving the page by
	// voice control can produce the same leap, and must not score worse than
	// the keyboard-only visitor who moved no pointer at all.
	if pointerJumped(s) {
		score += wPointerJump
	}
	return score
}

// Score returns the estimated probability in [0,1] that the interaction
// described by s was automated. Higher means more bot-like. Missing signals
// (a zero value) lean bot-ward but never reach certainty on their own, since a
// missing collector is not proof of automation.
func Score(s Signals) float64 {
	// A wholly empty sample states one fact, not four: nothing was observed.
	// Charging it every penalty in turn made an absent collector the single most
	// damning signal the heuristic can produce, which contradicts the paragraph
	// above. It only ever stayed under 1.0 by float rounding error. It stops at
	// the no-evidence tier instead, the same score as a sample that reported
	// real timings but no motion at all, and like that one it stays below
	// BotSuspectThreshold.
	if s == (Signals{}) {
		return noEvidenceScore
	}

	uncredited := penalties(s)
	if s.KeyIntervalStdevMs > keyJitterMs {
		uncredited -= mKeyJitter
	}
	score := uncredited
	if pointerTravelled(s) {
		score -= mPointerTravel
	}

	if filledWithoutKeystrokes(s) {
		score = scoreWithoutKeystrokes(uncredited, score)
	}
	return round2(clamp01(score))
}

// scoreWithoutKeystrokes applies the zero-keystroke rule. uncredited is the
// score before any pointer-travel credit, ordinary is the score the sample would
// get without this rule.
//
// The rule adds to uncredited because the travel credit is exactly what let
// mouse-simulating form fillers keep a clean 0. Autofill and paste look the
// same, so its weight stays below the default 0.8 suspect threshold while
// meeting a stricter 0.5 cutoff.
//
// It should not reach the default threshold by stacking either: voice control
// and dictation can produce the same sample. It stops at the no-evidence tier
// unless the ordinary score was already higher, in which case that one is kept.
func scoreWithoutKeystrokes(uncredited, ordinary float64) float64 {
	limit := math.Max(noEvidenceScore, clamp01(ordinary))
	return math.Min(uncredited+wNoKeystrokes, limit)
}

// round2 snaps the score to two decimals. Every weight above is a multiple of
// 0.1, so the heuristic is a ladder in tenths by construction, but summing them
// as float64 lands on values like 0.8999999999999999. Left alone that leaks out
// of the API and quietly breaks the obvious integration ("score >= 0.9"), and it
// misfiles samples one bucket low in the calibration histogram.
func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

// IsBotSuspected reports whether the score meets the default suspect threshold.
func IsBotSuspected(score float64) bool {
	return IsBotSuspectedAt(score, BotSuspectThreshold)
}

// IsBotSuspectedAt reports whether the score meets a caller-chosen threshold.
//
// Comparison is on scores already snapped to two decimals by Score, and the
// threshold arrives from configuration, so a value like 0.7 that has no exact
// binary representation must not decide the comparison by its last bit: a
// sample scoring exactly the threshold has to count as meeting it. The epsilon
// is far below the 0.01 granularity of the score ladder, so it can never pull
// in a neighbouring rung.
func IsBotSuspectedAt(score, threshold float64) bool {
	return score+1e-9 >= threshold
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// Options carries what the operator has declared about the form a sample comes
// from. The signals alone cannot tell a form with five text fields from a bare
// widget next to a single button, and the same sample means different things
// on each.
type Options struct {
	// ExpectTyping states that a genuine submission of this form involves
	// typing. A non-empty sample with no keystroke then scores at least
	// wNoTyping. Whether that is suspected is the key's threshold to say: it is
	// at the default one, and not on a key that raised its threshold above it.
	ExpectTyping bool
}

// wNoTyping is what a sample without a single keystroke is worth on a form
// declared to expect typing. It is added after the base score has been clamped,
// so no amount of pointer travel buys it back: the submissions this exists for
// move a pointer convincingly and never press a key.
//
// It equals BotSuspectThreshold on purpose. A lower weight would only bite on a
// key whose threshold had been lowered to meet it, and at 0.50 that threshold
// also rejects the keyboard-only visitor who typed the whole form (no motion,
// no pointer path, typing jitter: 0.50). Reaching the default threshold on its
// own lets an operator switch this on without trading those visitors away.
const wNoTyping = BotSuspectThreshold

// ScoreWith is Score adjusted for what the operator declared in opts.
//
// A wholly empty sample is left at the no-evidence tier whatever opts says: it
// reports that nothing was observed, not that nothing was typed.
func ScoreWith(s Signals, opts Options) float64 {
	score := Score(s)
	if opts.ExpectTyping && s.Keydowns == 0 && s != (Signals{}) {
		score = round2(clamp01(score + wNoTyping))
	}
	return score
}
