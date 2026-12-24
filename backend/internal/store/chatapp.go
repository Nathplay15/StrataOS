package store

// ChatApp holds the administrator's settings of the family chat (the
// conversations themselves live in their own folder, internal/chat).
type ChatApp struct {
	// Off hides the app and refuses its API (on by default: nothing runs
	// while nobody has it open).
	Off bool `json:"off,omitempty"`
	// FileMB: largest photo or file sent (0: the default, 50).
	FileMB int `json:"fileMb,omitempty"`
	// QuotaMB: space for the files each account sends (0: the default, 2048).
	QuotaMB int `json:"quotaMb,omitempty"`
	// VoiceMaxSec: longest voice message in seconds (0: the default, 300).
	VoiceMaxSec int `json:"voiceMaxSec,omitempty"`
}
