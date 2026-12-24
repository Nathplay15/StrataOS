package api

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"strataos/internal/chat"
	"strataos/internal/store"
	"strataos/internal/stt"
)

// The extras of the family chat (0.21): voice messages, recorded in the
// browser or the Android app and kept like the other files of a
// conversation, their words written down by the local speech to text when
// a member asks; the search of messages, in one conversation or all those
// of the reader (never others: administrators included); and the phones
// with the Android app among the devices notified of new messages.

const (
	// chatVoiceDefault: longest voice message by default (seconds).
	chatVoiceDefault = 300
	// The range an administrator can choose.
	chatVoiceMinSetting = 10
	chatVoiceMaxLimit   = 1800
	// chatVoiceRate: bytes per second a recording may take (generous:
	// browsers record Opus at about 4 KB/s, Safari AAC at up to 16).
	chatVoiceRate = 32 << 10
	// chatTranscribeTimeout: the longest a transcription may run.
	chatTranscribeTimeout = 15 * time.Minute
)

var (
	chatVoiceLimit  = &chat.Limiter{Max: 30, Window: 10 * time.Minute}
	chatSearchLimit = &chat.Limiter{Max: 60, Window: time.Minute}
	chatSTTLimit    = &chat.Limiter{Max: 20, Window: time.Hour}
)

// chatSTTInstalled and chatTranscribe: the local speech to text (variables
// for tests).
var (
	chatSTTInstalled = func() bool { return stt.Installed() }
	chatTranscribe   = func(ctx context.Context, path string) (string, error) {
		res, err := stt.Transcribe(ctx, path, stt.WorkDir, stt.Options{})
		if err != nil {
			return "", err
		}
		return string(res.Text), nil
	}
)

// chatTranscribing: voice messages whose words are being written down
// (asked twice, they run once).
var chatTranscribing sync.Map

func chatVoiceMax(st *store.State) int {
	if v := st.ChatApp.VoiceMaxSec; v > 0 {
		return v
	}
	return chatVoiceDefault
}

// chatPushable: the devices that get the notifications of new messages,
// browsers whose push is encrypted for them (RFC 8291) and phones with an
// app that shows them as chat notifications (from 0.15.2: older ones
// would show them as NAS alerts). A phone whose distributor does not
// encrypt gets a notification without the message (chatPush).
func chatPushable(d store.MobileDevice) bool {
	switch {
	case d.PushURL == "":
		return false
	case d.Browser:
		return d.PushP256DH != ""
	case d.Phone():
		return appAtLeast(d.App, 0, 15, 2)
	}
	return false
}

// appAtLeast compares the version an app reported ("0.15.2", "0.16.0-beta")
// with major.minor.patch.
func appAtLeast(v string, major, minor, patch int) bool {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+ "); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	want := []int{major, minor, patch}
	for i := range 3 {
		n := 0
		if i < len(parts) {
			var err error
			if n, err = strconv.Atoi(parts[i]); err != nil {
				return false
			}
		}
		if n != want[i] {
			return n > want[i]
		}
	}
	return true
}

func (s *Server) chatExtraRoutes() {
	// A voice message: the raw body is the recording, ?duration= its
	// length in seconds. Its type comes from its first bytes.
	s.record("POST /api/chat/conversations/{id}/voice", "user")
	s.userRaw("POST /api/chat/conversations/{id}/voice", func(w http.ResponseWriter, r *http.Request) {
		db, me, err := s.chatCtx(r)
		if err != nil {
			writeErr(w, err)
			return
		}
		id := r.PathValue("id")
		if _, err := db.Get(me, id); err != nil {
			writeErr(w, chatErr(err))
			return
		}
		var fileMax, quota int64
		var maxSec int
		s.store.Read(func(st *store.State) { fileMax, quota = chatLimits(st); maxSec = chatVoiceMax(st) })
		duration, err := strconv.ParseFloat(r.URL.Query().Get("duration"), 64)
		switch {
		case err != nil || duration <= 0:
			writeErr(w, badRequest("the recording is empty"))
			return
		case duration > float64(maxSec)+3: // the recorder stops a moment late
			writeErr(w, badRequest(fmt.Sprintf("the voice message is too long (%s at most)", chat.VoiceLength(float64(maxSec)))))
			return
		}
		maxSize := min(fileMax, int64(maxSec)*chatVoiceRate+1<<20)
		if r.ContentLength > maxSize {
			writeErr(w, &Error{Status: http.StatusRequestEntityTooLarge, Msg: "the voice message is too large"})
			return
		}
		if err := chatAllow(me, chatVoiceLimit, chatMsgHour); err != nil {
			writeErr(w, err)
			return
		}
		head := make([]byte, 16)
		k, _ := io.ReadFull(r.Body, head)
		m, err := db.PostVoice(me, id, head[:k], r.Body, min(duration, float64(maxSec)), maxSize, func(add int64) error {
			if db.Usage(me)+add > quota {
				return chat.ErrQuota
			}
			return nil
		})
		if err != nil {
			writeErr(w, chatErr(err))
			return
		}
		writeJSON(w, http.StatusOK, m)
	})

	// The words of a voice message, written down by the local speech to
	// text (any member can ask; everyone then sees them). Waits for it.
	s.user("POST /api/chat/conversations/{id}/messages/{seq}/transcribe", func(r *http.Request) (any, error) {
		db, me, err := s.chatCtx(r)
		if err != nil {
			return nil, err
		}
		id, seq := r.PathValue("id"), chatSeq(r)
		m, path, err := db.VoiceMessage(me, id, seq)
		if err != nil {
			return nil, chatErr(err)
		}
		if m.Transcript != "" {
			return m, nil
		}
		if !chatSTTInstalled() {
			return nil, errSTTMissing
		}
		if err := chatAllow(me, chatSTTLimit); err != nil {
			return nil, err
		}
		key := id + "/" + strconv.FormatInt(seq, 10)
		if _, busy := chatTranscribing.LoadOrStore(key, true); busy {
			return nil, &Error{Status: http.StatusConflict, Msg: "The words of this voice message are being written down: they will show in a moment."}
		}
		defer chatTranscribing.Delete(key)
		if !sttMu.TryLock() {
			return nil, &Error{Status: http.StatusConflict, Msg: "another transcription is in progress: try again in a moment"}
		}
		defer sttMu.Unlock()
		ctx, cancel := context.WithTimeout(r.Context(), chatTranscribeTimeout)
		defer cancel()
		text, err := chatTranscribe(ctx, path)
		if err != nil {
			return nil, &Error{Status: http.StatusBadGateway, Msg: err.Error()}
		}
		m, err = db.SetTranscript(me, id, seq, text)
		return m, chatErr(err)
	})

	// Search: ?q= the words, ?conv= one conversation (else all those of
	// the caller), ?limit=. The most recent first.
	s.user("GET /api/chat/search", func(r *http.Request) (any, error) {
		db, me, err := s.chatCtx(r)
		if err != nil {
			return nil, err
		}
		if err := chatAllow(me, chatSearchLimit); err != nil {
			return nil, err
		}
		q := r.URL.Query()
		hits, more, err := db.Search(me, q.Get("conv"), q.Get("q"), qInt(r, "limit", chat.DefaultHits))
		if err != nil {
			return nil, chatErr(err)
		}
		return map[string]any{"hits": hits, "more": more}, nil
	})
}
