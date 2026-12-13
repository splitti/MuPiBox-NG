package tts

import (
	"regexp"
	"sort"
	"strings"
)

// SpeechRule is one "speak differently than it is shown" rule: text and
// navigation/media names are never touched, only the text that is actually
// synthesized. Match/Replacement operate on the whitespace-normalized text
// (see NormalizeText), scoped to a language so, for example, German
// punctuation spelling is never applied under an English voice.
//
// This is deliberately the smallest useful shape for Phase 5 (built-in
// rules only, see defaultSpeechRules) but is already the shape a later,
// admin-configurable rule set would reuse: language, match, replacement,
// enabled, priority.
type SpeechRule struct {
	// Language is a bare language subtag ("de"), matched as an exact hit or
	// a prefix of the active TTS language ("de-DE") -- see languageMatches.
	Language    string
	Match       *regexp.Regexp
	Replacement string
	Enabled     bool
	// Priority controls application order (ascending) when several rules
	// match the same language, so one rule's output can be shaped before
	// another runs. Rules with equal priority keep their slice order.
	Priority int
}

// defaultSpeechRules are the Phase 5 built-in rules. They are deliberately
// narrow -- anchored to the exact known phrase, not "any ??? anywhere" --
// so a title like "Was???" is never mangled into "Was Fragezeichen".
var defaultSpeechRules = []SpeechRule{
	{
		// "Die drei ???" is a real, very common media series title; only
		// that specific phrase (case-insensitive) is rewritten, nothing
		// else containing question marks.
		Language:    "de",
		Match:       regexp.MustCompile(`(?i)\bdie drei \?\?\?`),
		Replacement: "Die drei Fragezeichen",
		Enabled:     true,
		Priority:    10,
	},
	{
		Language:    "de",
		Match:       regexp.MustCompile(`(?i)\bdie drei !!!`),
		Replacement: "Die drei Ausrufezeichen",
		Enabled:     true,
		Priority:    20,
	},
}

// speechRulesVersion is folded into the TTS cache key (see TextHash) so
// that editing/adding/removing a rule reliably invalidates any audio that
// was already rendered under the previous wording, instead of silently
// keeping stale cached speech around. Bump this whenever
// defaultSpeechRules (or a future configurable rule set) changes in a way
// that can change the spoken text for existing content.
const speechRulesVersion = "speech-rules-v1"

// languageMatches reports whether a rule's bare language subtag applies to
// the given full TTS language/locale (e.g. rule "de" matches locale
// "de-DE", but not "en-US" or "den-XX").
func languageMatches(ruleLanguage, locale string) bool {
	ruleLanguage = strings.ToLower(strings.TrimSpace(ruleLanguage))
	locale = strings.ToLower(strings.TrimSpace(locale))
	if ruleLanguage == "" || locale == "" {
		return false
	}
	return locale == ruleLanguage || strings.HasPrefix(locale, ruleLanguage+"-")
}

// applySpeechRules runs the enabled rules that apply to language, in
// Priority order, over already whitespace-normalized text. No automatic
// language detection: language is always the caller's configured/active
// TTS language, never guessed from the text itself.
func applySpeechRules(text, language string) string {
	var matching []SpeechRule
	for _, rule := range defaultSpeechRules {
		if rule.Enabled && rule.Match != nil && languageMatches(rule.Language, language) {
			matching = append(matching, rule)
		}
	}
	sort.SliceStable(matching, func(i, j int) bool { return matching[i].Priority < matching[j].Priority })
	for _, rule := range matching {
		text = rule.Match.ReplaceAllString(text, rule.Replacement)
	}
	return text
}

// NormalizeForSpeech is the single, central originalText -> spokenText
// pipeline: whitespace normalization (NormalizeText) followed by the
// language-scoped speak-as rules above. Every TTS entry point (categories,
// local media, Spotify metadata, system texts, direct /api/speak,
// pre-rendering, fill-missing) must render and cache-key against this
// function's return value, never the raw display text -- see EnsureText,
// SwitchLanguage, ResolveSpeech and RenderTestClip in tts.go, which are the
// only call sites. Display text, navigation and stored provider/media
// names are read-only inputs here and are never modified themselves.
func NormalizeForSpeech(text, language string) string {
	return applySpeechRules(NormalizeText(text), language)
}
