package store

// NotesApp holds the administrator's settings of the Notes app (the notes
// themselves live in their own folder, internal/notes).
type NotesApp struct {
	// Off hides the app and refuses its API (on by default: it costs
	// nothing while nobody uses it).
	Off bool `json:"off,omitempty"`
	// Versions: earlier versions kept per note (0: the default, 20).
	Versions int `json:"versions,omitempty"`
	// QuotaMB: space for the notes of each account, attachments and
	// versions included (0: the default, 1024).
	QuotaMB int `json:"quotaMb,omitempty"`
	// FileMB: largest attachment (0: the default, 25).
	FileMB int `json:"fileMb,omitempty"`
}
