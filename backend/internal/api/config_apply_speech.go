package api

import (
	"os"

	"strataos/internal/confbackup"
	"strataos/internal/stt"
)

// speech imports the speech-to-text settings (0.21). Voice-note folders
// missing here are left out; without the component here, the background
// work stays off (its settings are kept for when it is installed).
func (im *importer) speech() {
	p := *im.p.full.Speech
	im.each("speech", func(it confbackup.Item) error {
		var folders []string
		for _, f := range p.VoiceFolders {
			if st, err := os.Stat(f); err == nil && st.IsDir() {
				folders = append(folders, f)
			} else {
				im.j.Logf("speech: voice-note folder %s not found here: left out", f)
			}
		}
		p.VoiceFolders = folders
		if (p.Auto || len(folders) > 0) && !stt.Installed() {
			p.Auto, p.VoiceFolders = false, nil
			im.j.Logf("speech: speech to text is not installed here: settings imported, background work left off")
		}
		_, err := im.rp.call("PUT", "/api/stt/settings", p)
		return err
	})
}
