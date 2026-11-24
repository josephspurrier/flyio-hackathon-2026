package main

// voice is one of Deepgram's Aura-2 English voices, as its model page
// describes it (developers.deepgram.com/docs/tts-models). The list is kept
// here, not fetched: the Sprites gateway does not pass /v1/models through,
// and the list doubles as the allowlist for ?voice=.
type voice struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Accent string `json:"accent"`
	About  string `json:"about"`
}

// voices puts Deepgram's six featured voices first, then the rest by name.
var voices = []voice{
	{"aura-2-thalia-en", "Thalia", "American", "clear, confident, energetic"},
	{"aura-2-andromeda-en", "Andromeda", "American", "casual, expressive"},
	{"aura-2-helena-en", "Helena", "American", "caring, natural, raspy"},
	{"aura-2-apollo-en", "Apollo", "American", "confident, casual"},
	{"aura-2-arcas-en", "Arcas", "American", "natural, smooth, clear"},
	{"aura-2-aries-en", "Aries", "American", "warm, energetic"},
	{"aura-2-amalthea-en", "Amalthea", "Filipino", "engaging, cheerful"},
	{"aura-2-asteria-en", "Asteria", "American", "clear, knowledgeable"},
	{"aura-2-athena-en", "Athena", "American", "calm, professional, mature"},
	{"aura-2-atlas-en", "Atlas", "American", "enthusiastic, friendly, mature"},
	{"aura-2-aurora-en", "Aurora", "American", "cheerful, expressive"},
	{"aura-2-callista-en", "Callista", "American", "clear, professional"},
	{"aura-2-cora-en", "Cora", "American", "smooth, melodic"},
	{"aura-2-cordelia-en", "Cordelia", "American", "warm, polite, young"},
	{"aura-2-delia-en", "Delia", "American", "casual, cheerful, breathy"},
	{"aura-2-draco-en", "Draco", "British", "warm, trustworthy, baritone"},
	{"aura-2-electra-en", "Electra", "American", "professional, engaging"},
	{"aura-2-harmonia-en", "Harmonia", "American", "empathetic, calm"},
	{"aura-2-hera-en", "Hera", "American", "smooth, warm, professional"},
	{"aura-2-hermes-en", "Hermes", "American", "expressive, professional"},
	{"aura-2-hyperion-en", "Hyperion", "Australian", "caring, warm"},
	{"aura-2-iris-en", "Iris", "American", "cheerful, positive, young"},
	{"aura-2-janus-en", "Janus", "American (Southern)", "smooth, trustworthy"},
	{"aura-2-juno-en", "Juno", "American", "natural, melodic, breathy"},
	{"aura-2-jupiter-en", "Jupiter", "American", "expressive, baritone"},
	{"aura-2-luna-en", "Luna", "American", "friendly, natural, young"},
	{"aura-2-mars-en", "Mars", "American", "patient, baritone"},
	{"aura-2-minerva-en", "Minerva", "American", "positive, friendly"},
	{"aura-2-neptune-en", "Neptune", "American", "professional, patient"},
	{"aura-2-odysseus-en", "Odysseus", "American", "calm, smooth"},
	{"aura-2-ophelia-en", "Ophelia", "American", "enthusiastic, cheerful"},
	{"aura-2-orion-en", "Orion", "American", "approachable, calm"},
	{"aura-2-orpheus-en", "Orpheus", "American", "professional, clear"},
	{"aura-2-pandora-en", "Pandora", "British", "smooth, calm, melodic"},
	{"aura-2-phoebe-en", "Phoebe", "American", "energetic, warm"},
	{"aura-2-pluto-en", "Pluto", "American", "calm, empathetic, baritone"},
	{"aura-2-saturn-en", "Saturn", "American", "knowledgeable, baritone"},
	{"aura-2-selene-en", "Selene", "American", "expressive, energetic"},
	{"aura-2-theia-en", "Theia", "Australian", "expressive, sincere"},
	{"aura-2-vesta-en", "Vesta", "American", "natural, patient"},
	{"aura-2-zeus-en", "Zeus", "American", "deep, trustworthy"},
}

// ttsVoice checks a voice chosen in the page; anything not listed (or
// nothing) means the server's TTS_VOICE.
func ttsVoice(id string) string {
	for _, v := range voices {
		if v.ID == id {
			return id
		}
	}
	return ""
}
