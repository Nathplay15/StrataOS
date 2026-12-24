package store

// Speech are the settings of speech to text (0.21): the language and the
// format of the subtitles it writes, and the background work that
// generates the missing subtitles of the films and transcribes voice notes.
// The background work always waits while the NAS is busy or runs on
// battery (a UPS or a laptop battery); Limits set its threads and hours.
type Speech struct {
	// Language spoken in the media ("" = detected by the model).
	Language string `json:"language,omitempty"`
	// Format of the subtitle files written: "srt" ("" too) or "vtt".
	Format string `json:"format,omitempty"`
	// Auto: generate in the background the subtitles of the cinema
	// library's videos that have no subtitle track at all.
	Auto bool `json:"auto,omitempty"`
	// VoiceFolders: folders whose audio files (voice notes) are transcribed
	// in the background, so the search finds them by their words.
	VoiceFolders []string `json:"voiceFolders,omitempty"`
	// Limits of the background work (AnyLoad is ignored: never while busy).
	Limits BackgroundLimits `json:"limits,omitzero"`
}
