// Package stt transcribes the audio of a video or voice note with a local
// speech-to-text model (whisper.cpp). Since 0.16 it is an optional component
// installed from the interface: packaging/scripts/install-stt.sh puts a
// pinned whisper.cpp build (SHA-256 checked) in BinDir, and DownloadModel
// fetches one of the Models, pinned by its SHA-256 as well. Everything runs
// on the NAS, at low priority, one transcription at a time (the caller holds
// the lock). The callers write the outputs next to the media: subtitles
// (<name>.<lang>.srt, never over an existing file) and a transcript
// (<name>.transcript.txt) that the full-text search indexes with the media.
package stt

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"strataos/internal/sys"
)

// Run executes one command sandboxed in dir (the decoders of untrusted
// media never run as root, and the media itself is handed over as the
// open input file, never as a share path); onLine receives each line of
// its output as it comes (progress), and the combined output is
// returned. Replaced in tests.
var Run = func(ctx context.Context, onLine func(string), dir string, input *os.File, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.SysProcAttr = sys.Sandboxed()
	sys.GroupKill(cmd)
	cmd.Dir = dir
	cmd.Env = sys.SandboxEnv(dir)
	if input != nil {
		if _, err := input.Seek(0, io.SeekStart); err != nil {
			return nil, err
		}
		cmd.Stdin = input
	}
	cmd.WaitDelay = 5 * time.Second
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	var out bytes.Buffer
	done := make(chan struct{})
	go func() {
		defer close(done)
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for sc.Scan() {
			line := sc.Text()
			if out.Len() < 1<<20 {
				out.WriteString(line)
				out.WriteByte('\n')
			}
			if onLine != nil {
				onLine(line)
			}
		}
		_, _ = io.Copy(io.Discard, pr)
	}()
	err := cmd.Start()
	if err == nil {
		if p := pauserOf(ctx); p != nil {
			p.add(cmd.Process.Pid)
			defer p.remove(cmd.Process.Pid)
		}
		err = cmd.Wait()
	}
	pw.Close()
	<-done
	return out.Bytes(), err
}

// Where the component lives.
var (
	// BinDir holds the whisper.cpp build installed by install-stt.sh (its
	// libraries next to it, found through its $ORIGIN run path).
	BinDir = "/usr/local/lib/strata/whisper"
	// ModelDir holds the downloaded models and the choice (model.json).
	// whisper.cpp runs as the sandbox account, which must read the model:
	// the folder and its parents are 0755 and the models 0644 (never under
	// the daemon's 0700 /var/lib/strata, where 0.16-0.18.6 kept them).
	ModelDir = "/usr/local/lib/strata/whisper-models"
	// LegacyModelDir is where the models were before 0.18.7; MigrateModels
	// moves them to ModelDir.
	LegacyModelDir = "/var/lib/strata/stt"
	// WorkDir holds the private folder of one transcription. Not under
	// the daemon's 0700 folders: the sandbox account must traverse it.
	WorkDir = "/var/cache/strata/stt"
)

// Model is a whisper.cpp model StrataOS can download.
type Model struct {
	ID     string `json:"id"`
	File   string `json:"file"`
	URL    string `json:"-"`
	SHA256 string `json:"sha256"` // shown to administrators (advanced mode)
	Size   int64  `json:"size"`
	// RAM is the memory the model needs while it works (bytes, rounded up).
	RAM int64 `json:"ram"`
}

// hfBase: the whisper.cpp models of ggerganov on Hugging Face, at a fixed
// revision (multilingual, 5-bit quantized).
const hfBase = "https://huggingface.co/ggerganov/whisper.cpp/resolve/5359861c739e955e79d9a303bcbc70fb988958b1/"

// Models: "fast" (base, the default and the only sensible one on a
// Raspberry Pi) and "better" (small: clearly better words, about three
// times slower); since 0.21 also "tiny" (the quickest, for small boards
// and clear voice notes) and "best" (large-v3-turbo: the fewest mistakes,
// needs a strong processor and 2 GB of free memory). All of them are
// multilingual (about a hundred languages, detected or chosen). The order
// is kept (older settings and tests rely on fast and better coming first);
// the interface sorts them by size.
var Models = []Model{
	{ID: "fast", File: "ggml-base-q5_1.bin", URL: hfBase + "ggml-base-q5_1.bin", Size: 59707625, RAM: 400 << 20,
		SHA256: "422f1ae452ade6f30a004d7e5c6a43195e4433bc370bf23fac9cc591f01a8898"},
	{ID: "better", File: "ggml-small-q5_1.bin", URL: hfBase + "ggml-small-q5_1.bin", Size: 190085487, RAM: 800 << 20,
		SHA256: "ae85e4a935d7a567bd102fe55afc16bb595bdb618e11b2fc7591bc08120411bb"},
	{ID: "tiny", File: "ggml-tiny-q5_1.bin", URL: hfBase + "ggml-tiny-q5_1.bin", Size: 32152673, RAM: 250 << 20,
		SHA256: "818710568da3ca15689e31a743197b520007872ff9576237bda97bd1b469c3d7"},
	{ID: "best", File: "ggml-large-v3-turbo-q5_0.bin", URL: hfBase + "ggml-large-v3-turbo-q5_0.bin", Size: 574041195, RAM: 2 << 30,
		SHA256: "394221709cd5ad1f40c46e6031ca61bce88931e6e088c188294c6d5a55ffa7e2"},
}

// Languages the interface offers to force (whisper.cpp codes); "" lets the
// model detect the spoken language.
var Languages = []string{"ar", "ca", "cs", "da", "de", "el", "en", "es", "fi", "fr", "he", "hi", "hu", "id", "it", "ja",
	"ko", "nl", "no", "pl", "pt", "ro", "ru", "sv", "th", "tr", "uk", "vi", "zh"}

// ValidLanguage reports whether lang is "" (automatic) or one of Languages.
func ValidLanguage(lang string) bool {
	return lang == "" || slices.Contains(Languages, lang)
}

// legacyModel: the model an administrator could put by hand before 0.16.
const legacyModel = "ggml-base.bin"

// FindModel returns the model with this id.
func FindModel(id string) *Model {
	for i := range Models {
		if Models[i].ID == id {
			return &Models[i]
		}
	}
	return nil
}

// Binary returns the whisper.cpp program: the installed build, else one in
// the PATH (Debian's package in later releases, or a hand install).
func Binary() string {
	p := filepath.Join(BinDir, "whisper-cli")
	if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() && st.Mode()&0o111 != 0 {
		return p
	}
	if p, err := exec.LookPath("whisper-cli"); err == nil {
		return p
	}
	return ""
}

func modelOK(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular() && st.Size() > 1<<20
}

// Chosen returns the id of the model chosen at installation ("" if none).
func Chosen() string {
	var c struct {
		Model string `json:"model"`
	}
	if b, err := os.ReadFile(filepath.Join(ModelDir, "model.json")); err == nil && json.Unmarshal(b, &c) == nil && FindModel(c.Model) != nil {
		return c.Model
	}
	return ""
}

// SetChosen records the model to use.
func SetChosen(id string) error {
	if FindModel(id) == nil {
		return fmt.Errorf("unknown model %q", id)
	}
	if err := os.MkdirAll(ModelDir, 0o755); err != nil {
		return err
	}
	b, _ := json.Marshal(map[string]string{"model": id})
	return sys.WriteFileAtomic(filepath.Join(ModelDir, "model.json"), b, 0o644)
}

// ModelPath returns the model to use: the chosen one, else any downloaded
// one, else a hand-installed ggml-base.bin; "" when there is none.
func ModelPath() string {
	if m := FindModel(Chosen()); m != nil && modelOK(filepath.Join(ModelDir, m.File)) {
		return filepath.Join(ModelDir, m.File)
	}
	for _, m := range Models {
		if p := filepath.Join(ModelDir, m.File); modelOK(p) {
			return p
		}
	}
	if p := filepath.Join(ModelDir, legacyModel); modelOK(p) {
		return p
	}
	return ""
}

// InUse returns the id of the model in use ("custom" for a hand-installed
// one, "" when none).
func InUse() string {
	p := ModelPath()
	for _, m := range Models {
		if p == filepath.Join(ModelDir, m.File) {
			return m.ID
		}
	}
	if p != "" {
		return "custom"
	}
	return ""
}

// MigrateModels moves the models (and the choice) of LegacyModelDir to
// ModelDir, readable by the sandbox account: a pinned model must still
// match its SHA-256 after the move (else it is dropped and has to be
// downloaded again), a hand-installed one is kept as it is. Nothing is
// replaced in ModelDir. Run once at start; the old folder is removed when
// it is empty.
func MigrateModels() error {
	ents, err := os.ReadDir(LegacyModelDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if err := os.MkdirAll(ModelDir, 0o755); err != nil {
		return err
	}
	_ = os.Chmod(ModelDir, 0o755)
	sums := map[string]string{legacyModel: "", "model.json": ""}
	for _, m := range Models {
		sums[m.File] = m.SHA256
	}
	var errs []error
	for _, e := range ents {
		sum, known := sums[e.Name()]
		if !known || !e.Type().IsRegular() {
			continue
		}
		src, dst := filepath.Join(LegacyModelDir, e.Name()), filepath.Join(ModelDir, e.Name())
		if _, err := os.Lstat(dst); err == nil {
			os.Remove(src) // already there (an earlier move, or a new download)
			continue
		}
		if err := moveFile(src, dst); err != nil {
			errs = append(errs, err)
			continue
		}
		if sum != "" {
			if ok, _ := FileMatches(dst, sum); !ok {
				os.Remove(dst)
				errs = append(errs, fmt.Errorf("%s does not match its checksum: removed, download it again", e.Name()))
				continue
			}
		}
		if err := os.Chmod(dst, 0o644); err != nil {
			errs = append(errs, err)
		}
	}
	_ = os.Remove(LegacyModelDir) // only when empty
	if len(errs) > 0 {
		return fmt.Errorf("speech-to-text models: %v", errs)
	}
	return nil
}

// moveFile renames src to dst, copying when they are on different file
// systems (/var and /usr/local may be). Symlinks are never followed.
func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	in, _, err := sys.OpenRegularNoFollow(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".move-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := io.Copy(tmp, in); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), dst); err != nil {
		return err
	}
	return os.Remove(src)
}

// Downloaded tells which models are on the NAS.
func Downloaded() map[string]bool {
	out := map[string]bool{}
	for _, m := range Models {
		out[m.ID] = modelOK(filepath.Join(ModelDir, m.File))
	}
	return out
}

// RemoveModel deletes a downloaded model (to free space). The model in use
// is refused: choose another one first.
func RemoveModel(id string) error {
	m := FindModel(id)
	if m == nil {
		return fmt.Errorf("unknown model %q", id)
	}
	if InUse() == id {
		return &Error{"this model is in use: choose another one first"}
	}
	if err := os.Remove(filepath.Join(ModelDir, m.File)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// Installed reports whether ffmpeg, whisper.cpp and a model are present.
var Installed = func() bool {
	return sys.Has("ffmpeg") && Binary() != "" && ModelPath() != ""
}

// Slow reports a processor on which transcription takes about as long as
// the media itself or more (ARM boards such as the Raspberry Pi).
func Slow() bool { return runtime.GOARCH == "arm64" || runtime.GOARCH == "arm" }

// modelClient downloads the models (no overall deadline: 190 MB on a slow
// line; the job can be stopped).
var modelClient = &http.Client{Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, ResponseHeaderTimeout: time.Minute}}

// DownloadModel fetches model m into dir, checks its size and SHA-256 and
// only then moves it into place: a corrupted or altered download is
// refused and removed. progress receives the fraction done (0..1).
func DownloadModel(ctx context.Context, m Model, dir string, progress func(float64)) error {
	dst := filepath.Join(dir, m.File)
	if ok, _ := FileMatches(dst, m.SHA256); ok {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	_ = os.Chmod(dir, 0o755) // the sandbox account reads the model
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.URL, nil)
	if err != nil {
		return err
	}
	resp, err := modelClient.Do(req)
	if err != nil {
		return &Error{"the model could not be downloaded: " + err.Error()}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return &Error{fmt.Sprintf("the model could not be downloaded (HTTP %d)", resp.StatusCode)}
	}
	tmp, err := os.CreateTemp(dir, ".download-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	h := sha256.New()
	var got int64
	buf := make([]byte, 256*1024)
	body := io.LimitReader(resp.Body, m.Size+1)
	for {
		n, rerr := body.Read(buf)
		if n > 0 {
			if _, err := tmp.Write(buf[:n]); err != nil {
				return err
			}
			h.Write(buf[:n])
			got += int64(n)
			if progress != nil && m.Size > 0 {
				progress(min(1, float64(got)/float64(m.Size)))
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return &Error{"the model could not be downloaded: " + rerr.Error()}
		}
	}
	if got != m.Size || hex.EncodeToString(h.Sum(nil)) != m.SHA256 {
		return &Error{"the downloaded model does not match its checksum: refused"}
	}
	if err := tmp.Chmod(0o644); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dst)
}

// FileMatches reports whether the file at path has this SHA-256.
func FileMatches(path, sum string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return false, err
	}
	return hex.EncodeToString(h.Sum(nil)) == sum, nil
}

// ExtractAudioArgs builds the ffmpeg command that turns a media file,
// handed over on its standard input (fd:), into a 16 kHz mono WAV for the
// model. The protocol whitelist keeps ffmpeg on that descriptor and the
// output file: a crafted media file cannot make it open a URL, a pipe, a
// device, or embedded crypto/data segments.
func ExtractAudioArgs(out string) []string {
	return []string{"-hide_banner", "-loglevel", "error", "-y",
		"-protocol_whitelist", "fd,file",
		"-i", "fd:", "-vn", "-ac", "1", "-ar", "16000", "-f", "wav", out}
}

// Options of a transcription.
type Options struct {
	Model string // model file ("" = ModelPath())
	// Translate: English subtitles whatever the spoken language (the only
	// translation whisper does).
	Translate bool
	// Language spoken in the media ("" = detected by the model).
	Language string
	// Threads of whisper.cpp (0 = all cores but one, 4 at most).
	Threads int
	// Progress receives the fraction done (0..1).
	Progress func(float64)
}

// threads: whisper.cpp threads, leaving a core to the rest of the NAS.
func threads(n int) int {
	if n > 0 {
		return min(n, runtime.NumCPU())
	}
	return max(1, min(4, runtime.NumCPU()-1))
}

// WhisperArgs builds the whisper.cpp command: it writes <prefix>.srt,
// <prefix>.vtt and <prefix>.txt, detects the spoken language (unless
// o.Language names it) and prints its progress.
func WhisperArgs(model, audio, prefix string, o Options) []string {
	lang := "auto"
	if o.Language != "" && ValidLanguage(o.Language) {
		lang = o.Language
	}
	a := []string{"-m", model, "-f", audio, "-osrt", "-ovtt", "-otxt", "-of", prefix, "-l", lang, "-pp", "-t", strconv.Itoa(threads(o.Threads))}
	if o.Translate {
		a = append(a, "-tr")
	}
	return a
}

// lowPriority prefixes a command so it runs after everything else of the
// NAS (CPU and disk).
func lowPriority(name string, args ...string) (string, []string) {
	if !sys.Has("nice") {
		return name, args
	}
	pre := []string{"-n", "19"}
	if sys.Has("ionice") {
		pre = append(pre, "ionice", "-c", "3")
	}
	return "nice", append(append(pre, name), args...)
}

var (
	progressRe = regexp.MustCompile(`progress\s*=\s*(\d+)%`)
	langRe     = regexp.MustCompile(`auto-detected language:\s*([a-z]{2,3})\b`)
)

// ParseProgress reads a whisper.cpp progress line (-pp).
func ParseProgress(line string) (float64, bool) {
	m := progressRe.FindStringSubmatch(line)
	if m == nil {
		return 0, false
	}
	n, _ := strconv.Atoi(m[1])
	return min(1, float64(n)/100), true
}

// ParseLanguage finds the language whisper.cpp detected in its output.
func ParseLanguage(out []byte) string {
	if m := langRe.FindSubmatch(out); m != nil {
		return string(m[1])
	}
	return ""
}

// Result of a transcription.
type Result struct {
	SRT  []byte
	VTT  []byte // the same cues as WebVTT ("" with an older whisper.cpp)
	Text []byte
	Lang string // spoken language (or "en" when translated), "" if unknown
}

// Transcribe extracts the audio of mediaPath and transcribes it in a new
// private folder under workDir. The caller writes the outputs next to the
// media itself (through the share's root).
func Transcribe(ctx context.Context, mediaPath, workDir string, o Options) (*Result, error) {
	model := o.Model
	if model == "" {
		model = ModelPath()
	}
	bin := Binary()
	if model == "" || bin == "" {
		return nil, &Error{"speech-to-text is not installed: install it in Settings (Speech to text)"}
	}
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		return nil, err
	}
	// The job folder belongs to the sandbox account: ffmpeg and whisper
	// write the WAV and the subtitles there, as that account.
	dir, err := sys.SandboxWorkDir(workDir, "job-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	media, _, err := sys.OpenRegularNoFollow(mediaPath)
	if err != nil {
		return nil, err
	}
	defer media.Close()
	audio := filepath.Join(dir, "audio.wav")
	name, args := lowPriority("ffmpeg", ExtractAudioArgs(audio)...)
	if out, err := Run(ctx, nil, dir, media, name, args...); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &Error{"audio extraction failed: " + tail(out)}
	}
	prefix := filepath.Join(dir, "out")
	name, args = lowPriority(bin, WhisperArgs(model, audio, prefix, o)...)
	out, err := Run(ctx, func(line string) {
		if p, ok := ParseProgress(line); ok && o.Progress != nil {
			o.Progress(p)
		}
	}, dir, nil, name, args...)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &Error{"transcription failed: " + tail(out)}
	}
	res := &Result{Lang: ParseLanguage(out)}
	switch {
	case o.Translate:
		res.Lang = "en"
	case res.Lang == "" && o.Language != "":
		res.Lang = o.Language
	}
	if res.SRT, err = os.ReadFile(prefix + ".srt"); err != nil {
		return nil, &Error{"transcription failed: no subtitles written"}
	}
	res.Text, _ = os.ReadFile(prefix + ".txt")
	res.VTT, _ = os.ReadFile(prefix + ".vtt")
	return res, nil
}

var mediaExts = map[string]bool{
	".mp4": true, ".m4v": true, ".mov": true, ".mkv": true, ".avi": true, ".webm": true,
	".ts": true, ".m2ts": true, ".wmv": true, ".mpg": true, ".mpeg": true, ".flv": true, ".3gp": true,
	".mp3": true, ".m4a": true, ".aac": true, ".flac": true, ".ogg": true, ".oga": true, ".opus": true, ".wav": true, ".wma": true,
}

// IsMedia reports whether the extension is a video or audio file.
func IsMedia(ext string) bool { return mediaExts[strings.ToLower(ext)] }

// TranscriptName is the transcript written next to a media file.
func TranscriptName(mediaPath string) string {
	return strings.TrimSuffix(mediaPath, filepath.Ext(mediaPath)) + ".transcript.txt"
}

// SubtitleName is the subtitle file for a language ("" = no language part).
func SubtitleName(mediaPath, lang string) string {
	return SubtitleFile(mediaPath, lang, "srt")
}

// SubtitleFile is the subtitle file for a language in a format ("srt" or
// "vtt").
func SubtitleFile(mediaPath, lang, format string) string {
	base := strings.TrimSuffix(mediaPath, filepath.Ext(mediaPath))
	if format != "vtt" {
		format = "srt"
	}
	if lang == "" {
		return base + "." + format
	}
	return base + "." + lang + "." + format
}

// Error is a user-readable transcription failure.
type Error struct{ Msg string }

func (e *Error) Error() string { return e.Msg }

func tail(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 300 {
		s = s[len(s)-300:]
	}
	return s
}
