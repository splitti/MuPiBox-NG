package tts

import "strings"

// StaticSystemTexts is the small, fixed set of touch-UI phrases that are not
// data-driven by navigation/media content and should therefore be ready
// with HIGH priority right after any language/voice switch (see
// docs/tts.md). Kept deliberately minimal: MuPiBox-NG's player UI is
// data-driven (categories/media come from navigation, not hardcoded
// strings -- see CLAUDE.md), so today the only genuinely fixed, spoken
// phrase is the welcome greeting used as the canonical "voice test" sample.
// Keep one short canonical phrase for every language offered by the voice
// catalog. Besides the Admin preview this is also the first HIGH-priority
// cache item after a language switch, so users immediately notice a wrong
// language/voice pairing instead of discovering it later in navigation.
type StaticSystemTexts struct{}

var staticTexts = map[string]map[string]string{
	"ar": {"welcome": "مرحبًا! أنا MuPiBox الخاصة بك."},
	"ca": {"welcome": "Hola! Sóc la teva MuPiBox."},
	"cs": {"welcome": "Ahoj! Jsem tvoje MuPiBox."},
	"da": {"welcome": "Hej! Jeg er din MuPiBox."},
	"de": {"welcome": "Hallo! Ich bin deine MuPiBox."},
	"el": {"welcome": "Γεια! Είμαι το MuPiBox σου."},
	"en": {"welcome": "Hello! I am your MuPiBox."},
	"es": {"welcome": "¡Hola! Soy tu MuPiBox."},
	"fi": {"welcome": "Hei! Olen sinun MuPiBoxisi."},
	"fr": {"welcome": "Bonjour ! Je suis ta MuPiBox."},
	"hi": {"welcome": "नमस्ते! मैं तुम्हारी MuPiBox हूँ।"},
	"hu": {"welcome": "Szia! Én vagyok a MuPiBoxod."},
	"it": {"welcome": "Ciao! Sono la tua MuPiBox."},
	"ja": {"welcome": "こんにちは！ぼくはきみのMuPiBoxだよ。"},
	"nb": {"welcome": "Hei! Jeg er MuPiBox-en din."},
	"nl": {"welcome": "Hallo! Ik ben je MuPiBox."},
	"pl": {"welcome": "Cześć! Jestem twoją MuPiBox."},
	"pt": {"welcome": "Olá! Eu sou a tua MuPiBox."},
	"ro": {"welcome": "Salut! Sunt MuPiBox-ul tău."},
	"ru": {"welcome": "Привет! Я твоя MuPiBox."},
	"sk": {"welcome": "Ahoj! Som tvoj MuPiBox."},
	"sv": {"welcome": "Hej! Jag är din MuPiBox."},
	"tr": {"welcome": "Merhaba! Ben senin MuPiBox'ınım."},
	"uk": {"welcome": "Привіт! Я твоя MuPiBox."},
	"zh": {"welcome": "你好！我是你的 MuPiBox。"},
}

func (StaticSystemTexts) ForLanguage(language string) map[string]string {
	base := strings.ToLower(strings.SplitN(language, "-", 2)[0])
	return staticTexts[base]
}
