package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"strataos/internal/accounts"
	"strataos/internal/chat"
	"strataos/internal/i18n"
	"strataos/internal/store"
)

// The family chat: conversations between the accounts of the NAS
// (internal/chat), kept in <data dir>/chat. Only the members of a
// conversation read it, administrators included: any other account gets
// "not found". Pages that have the chat open receive its events at once
// (GET /api/chat/events, Server-Sent Events); members who have none open
// get a web push notification in the browsers where they turned them on,
// and on their phones with the Android app (chatPushable), unless they
// turned the notifications of that conversation off.
// Messages are plain text, stored on the NAS as written (they are not
// end-to-end encrypted: the NAS can read them).

const (
	chatDefaultFileMB  = 50
	chatDefaultQuotaMB = 2048
	// chatMaxStreams: pages of one account receiving live updates at once.
	chatMaxStreams = 12
	// chatPing: how often an open stream is checked (and kept alive).
	chatPing = 25 * time.Second
	// chatPushGap: at most one notification per conversation and person in
	// this time (a burst of messages makes one notification).
	chatPushGap = 30 * time.Second
)

// Rate limits per account.
var (
	chatMsgMinute = &chat.Limiter{Max: 30, Window: time.Minute}
	chatMsgHour   = &chat.Limiter{Max: 600, Window: time.Hour}
	chatFileLimit = &chat.Limiter{Max: 30, Window: 10 * time.Minute}
	chatConvLimit = &chat.Limiter{Max: 20, Window: time.Hour}
)

var errChatTooFast = &Error{Status: http.StatusTooManyRequests, Msg: "You are sending messages too fast: wait a moment and try again."}

// chatHolder: the store and the live streams of one data folder, opened
// once (a package value rather than a Server field: tests make many servers).
type chatHolder struct {
	once sync.Once
	db   *chat.Store
	err  error

	mu      sync.Mutex
	streams map[string]map[*chatStream]struct{} // account → open pages
	pushed  map[string]time.Time                // account+conversation → last notification
}

type chatStream struct {
	ch   chan []byte
	gone chan struct{} // closed when the stream must end (too slow, app off)
	once sync.Once
}

func (c *chatStream) end() { c.once.Do(func() { close(c.gone) }) }

var chatStores sync.Map // data dir → *chatHolder

func (s *Server) chatHub() *chatHolder {
	v, _ := chatStores.LoadOrStore(s.dataDir, &chatHolder{streams: map[string]map[*chatStream]struct{}{}, pushed: map[string]time.Time{}})
	return v.(*chatHolder)
}

func (s *Server) chatDB() (*chat.Store, error) {
	h := s.chatHub()
	h.once.Do(func() {
		h.db, h.err = chat.Open(filepath.Join(s.dataDir, "chat"))
		if h.db != nil {
			h.db.Accounts = s.chatAccounts
			h.db.Notify = func(e chat.Event) { s.chatEvent(h, e) }
		}
	})
	return h.db, h.err
}

// chatAccounts lists the active accounts (the family conversation).
func (s *Server) chatAccounts() []string {
	var out []string
	s.store.Read(func(st *store.State) {
		for _, u := range st.Users {
			if !u.Disabled {
				out = append(out, u.Username)
			}
		}
	})
	slices.Sort(out)
	return out
}

// chatEvent sends an event to the open pages of its recipients, and a
// notification to the members who have none open.
func (s *Server) chatEvent(h *chatHolder, e chat.Event) {
	b, err := json.Marshal(e)
	if err != nil {
		return
	}
	var offline []string
	h.mu.Lock()
	for _, u := range e.To {
		subs := h.streams[u]
		if len(subs) == 0 && e.Type == "message" && u != e.User {
			offline = append(offline, u)
		}
		for c := range subs {
			select {
			case c.ch <- b:
			default:
				c.end() // too slow: the page reconnects and reloads
			}
		}
	}
	h.mu.Unlock()
	if len(offline) > 0 && e.Message != nil {
		s.bg.Add(1)
		go func() {
			defer s.bg.Done()
			s.chatPush(h, e.Conv, *e.Message, offline)
		}()
	}
}

// chatPushTag: the same number for every notification of a conversation,
// so that a new one replaces the previous one on the device.
func chatPushTag(conv string) int64 {
	f := fnv.New32a()
	_, _ = f.Write([]byte("chat:" + conv))
	return int64(f.Sum32())
}

// chatPush notifies the browsers of members who turned web push on, and
// their phones with the app.
func (s *Server) chatPush(h *chatHolder, conv string, m chat.Message, to []string) {
	db, err := s.chatDB()
	if err != nil {
		return
	}
	view, err := db.Get(m.From, conv)
	if err != nil {
		return
	}
	now := time.Now()
	for _, u := range to {
		if db.Muted(u, conv) || !db.IsMember(u, conv) {
			continue
		}
		key := u + "\x00" + conv
		h.mu.Lock()
		last := h.pushed[key]
		if now.Sub(last) < chatPushGap {
			h.mu.Unlock()
			continue
		}
		h.pushed[key] = now
		if len(h.pushed) > 10000 {
			for k, t := range h.pushed {
				if now.Sub(t) > chatPushGap {
					delete(h.pushed, k)
				}
			}
		}
		h.mu.Unlock()
		var devs []store.MobileDevice
		lang := ""
		s.store.Read(func(st *store.State) {
			lang = st.Settings.NotifyLang
			if us := st.User(u); us != nil && !us.Disabled {
				if us.Lang != "" {
					lang = us.Lang
				}
				for _, d := range us.MobileDevices {
					if chatPushable(d) {
						devs = append(devs, d)
					}
				}
			}
		})
		if len(devs) == 0 {
			continue
		}
		for _, d := range devs {
			ev := chatPushEvent(lang, view, m, d)
			if err := s.pushDevice(u, d, ev); err != nil {
				slog.Debug("chat push", "user", u, "err", err)
			}
		}
	}
}

// chatPushEvent is the notification of a message for one device.
func chatPushEvent(lang string, view chat.View, m chat.Message, d store.MobileDevice) mobileEvent {
	ev := mobileEvent{ID: chatPushTag(view.ID), Time: m.Time, Level: "info", Kind: "chat", Link: "/chat?c=" + url.QueryEscape(view.ID)}
	if d.PushP256DH == "" {
		// A phone whose push distributor does not encrypt: neither the
		// message nor its author travel through it.
		ev.Subject, ev.Message = i18n.T(lang, "Chat"), i18n.T(lang, "New message")
		return ev
	}
	subject := m.From
	switch view.Kind {
	case chat.Family:
		subject = m.From + " · " + i18n.T(lang, "Family")
	case chat.Group:
		subject = m.From + " · " + view.Title
	}
	body := m.Text
	if m.File != nil {
		switch {
		case m.File.Voice:
			body = i18n.T(lang, "Sent a voice message") + " (" + chat.VoiceLength(m.File.Duration) + ")"
		case strings.HasPrefix(m.File.Type, "image/"):
			body = i18n.T(lang, "Sent a photo")
		default:
			body = i18n.T(lang, "Sent a file") + ": " + m.File.Name
		}
	}
	if utf8.RuneCountInString(body) > 300 {
		body = string([]rune(body)[:300]) + "…"
	}
	ev.Subject, ev.Message = subject, body
	return ev
}

// chatOff tells whether an administrator turned the app off.
func (s *Server) chatOff() bool {
	off := false
	s.store.Read(func(st *store.State) { off = st.ChatApp.Off })
	return off
}

// chatCtx checks that the app is on and returns the store and the caller.
func (s *Server) chatCtx(r *http.Request) (*chat.Store, string, error) {
	if s.chatOff() {
		return nil, "", &Error{Status: http.StatusForbidden, Msg: "The chat is turned off by the administrator."}
	}
	db, err := s.chatDB()
	if err != nil {
		return nil, "", err
	}
	return db, userOf(r), nil
}

func chatLimits(st *store.State) (file, quota int64) {
	f, q := st.ChatApp.FileMB, st.ChatApp.QuotaMB
	if f <= 0 {
		f = chatDefaultFileMB
	}
	if q <= 0 {
		q = chatDefaultQuotaMB
	}
	return int64(f) << 20, int64(q) << 20
}

// chatErr turns the errors of the chat store into API errors.
func chatErr(err error) error {
	var ve *chat.ValidationError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ve):
		return badRequest(ve.Msg)
	case errors.Is(err, chat.ErrNotFound), errors.Is(err, chat.ErrMessage):
		return notFound(err.Error())
	case errors.Is(err, chat.ErrNotYours), errors.Is(err, chat.ErrOwner), errors.Is(err, chat.ErrFamily):
		return &Error{Status: http.StatusForbidden, Msg: err.Error()}
	case errors.Is(err, chat.ErrQuota):
		return &Error{Status: http.StatusRequestEntityTooLarge, Msg: "No more space for your chat photos and files: delete some you sent, or ask an administrator for more."}
	case errors.Is(err, chat.ErrTooMany):
		return badRequest(err.Error())
	}
	return err
}

// chatAllow applies the rate limits of an action.
func chatAllow(user string, limits ...*chat.Limiter) error {
	for _, l := range limits {
		if !l.Allow(user) {
			return errChatTooFast
		}
	}
	return nil
}

// chatGroupsOf lists the NAS groups and their members (a variable for tests).
var chatGroupsOf = func() []accounts.Group {
	gl, _ := accounts.ListGroups()
	return gl
}

// chatInlineTypes: files shown in the conversation (never SVG or HTML:
// they can hold scripts).
var chatInlineTypes = map[string]bool{
	"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true,
	"video/mp4": true, "video/webm": true, "audio/mpeg": true, "audio/ogg": true, "audio/wave": true,
	"audio/webm": true, "audio/mp4": true, // voice messages
	"application/pdf": true,
}

// chatSeq reads the message number of the path.
func chatSeq(r *http.Request) int64 {
	n, _ := strconv.ParseInt(r.PathValue("seq"), 10, 64)
	return n
}

func (s *Server) chatRoutes() {
	// The conversations of the caller, the space used and the limits.
	s.user("GET /api/chat", func(r *http.Request) (any, error) {
		db, me, err := s.chatCtx(r)
		if err != nil {
			return nil, err
		}
		var file, quota int64
		s.store.Read(func(st *store.State) { file, quota = chatLimits(st) })
		list := db.List(me)
		unread := 0
		for _, c := range list {
			unread += c.Unread
		}
		var voiceMax int
		s.store.Read(func(st *store.State) { voiceMax = chatVoiceMax(st) })
		return map[string]any{
			"conversations": list, "me": me, "unread": unread,
			"space":  map[string]int64{"used": db.Usage(me), "limit": quota},
			"fileMb": file >> 20,
			// Voice messages: their longest length, and whether a member
			// can have their words written down (speech to text installed).
			"voiceMaxSec": voiceMax, "transcribe": chatSTTInstalled(),
		}, nil
	})

	// Who one can write to: the other active accounts and the NAS groups
	// (to add a whole group at once).
	s.user("GET /api/chat/people", func(r *http.Request) (any, error) {
		db, me, err := s.chatCtx(r)
		if err != nil {
			return nil, err
		}
		_ = db
		all := s.chatAccounts()
		users := slices.DeleteFunc(slices.Clone(all), func(u string) bool { return u == me })
		type group struct {
			Name    string   `json:"name"`
			Members []string `json:"members"`
		}
		groups := []group{}
		for _, g := range chatGroupsOf() {
			ms := []string{}
			for _, m := range g.Members {
				if slices.Contains(all, m) && m != me {
					ms = append(ms, m)
				}
			}
			if len(ms) > 0 {
				groups = append(groups, group{g.Name, ms})
			}
		}
		return map[string]any{"users": nonNil(users), "groups": groups}, nil
	})

	// A group conversation: a name and people.
	s.user("POST /api/chat/conversations", func(r *http.Request) (any, error) {
		db, me, err := s.chatCtx(r)
		if err != nil {
			return nil, err
		}
		var req struct {
			Title   string   `json:"title"`
			Members []string `json:"members"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if err := chatAllow(me, chatConvLimit); err != nil {
			return nil, err
		}
		v, err := db.CreateGroup(me, req.Title, req.Members)
		return v, chatErr(err)
	})

	// The conversation with one person (created on first use).
	s.user("POST /api/chat/direct", func(r *http.Request) (any, error) {
		db, me, err := s.chatCtx(r)
		if err != nil {
			return nil, err
		}
		var req struct {
			User string `json:"user"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if err := chatAllow(me, chatConvLimit); err != nil {
			return nil, err
		}
		v, err := db.Direct(me, req.User)
		return v, chatErr(err)
	})

	s.user("GET /api/chat/conversations/{id}", func(r *http.Request) (any, error) {
		db, me, err := s.chatCtx(r)
		if err != nil {
			return nil, err
		}
		v, err := db.Get(me, r.PathValue("id"))
		return v, chatErr(err)
	})

	// Renames a group or changes its people (its creator).
	s.user("PUT /api/chat/conversations/{id}", func(r *http.Request) (any, error) {
		db, me, err := s.chatCtx(r)
		if err != nil {
			return nil, err
		}
		var req struct {
			Title   *string   `json:"title"`
			Members *[]string `json:"members"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		v, err := db.Update(me, r.PathValue("id"), req.Title, req.Members)
		return v, chatErr(err)
	})

	// Deletes a group with its messages, for everyone (its creator).
	s.user("DELETE /api/chat/conversations/{id}", func(r *http.Request) (any, error) {
		db, me, err := s.chatCtx(r)
		if err != nil {
			return nil, err
		}
		return nil, chatErr(db.Delete(me, r.PathValue("id")))
	})

	s.user("POST /api/chat/conversations/{id}/leave", func(r *http.Request) (any, error) {
		db, me, err := s.chatCtx(r)
		if err != nil {
			return nil, err
		}
		return nil, chatErr(db.Leave(me, r.PathValue("id")))
	})

	s.user("PUT /api/chat/conversations/{id}/mute", func(r *http.Request) (any, error) {
		db, me, err := s.chatCtx(r)
		if err != nil {
			return nil, err
		}
		var req struct {
			Muted bool `json:"muted"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if err := db.SetMuted(me, r.PathValue("id"), req.Muted); err != nil {
			return nil, chatErr(err)
		}
		v, err := db.Get(me, r.PathValue("id"))
		return v, chatErr(err)
	})

	// Messages: the latest (or those before ?before=), or those after
	// ?after= (what a page missed), oldest first.
	s.user("GET /api/chat/conversations/{id}/messages", func(r *http.Request) (any, error) {
		db, me, err := s.chatCtx(r)
		if err != nil {
			return nil, err
		}
		q := r.URL.Query()
		var list []chat.Message
		more := false
		if a := q.Get("after"); a != "" {
			after, _ := strconv.ParseInt(a, 10, 64)
			list, err = db.Since(me, r.PathValue("id"), after)
		} else {
			before, _ := strconv.ParseInt(q.Get("before"), 10, 64)
			limit := qInt(r, "limit", chat.DefaultPage)
			list, err = db.History(me, r.PathValue("id"), before, limit+1)
			if err == nil && len(list) > limit {
				list, more = list[1:], true
			}
		}
		if err != nil {
			return nil, chatErr(err)
		}
		return map[string]any{"messages": nonNil(list), "more": more}, nil
	})

	s.user("POST /api/chat/conversations/{id}/messages", func(r *http.Request) (any, error) {
		db, me, err := s.chatCtx(r)
		if err != nil {
			return nil, err
		}
		r.Body = http.MaxBytesReader(nil, r.Body, 64<<10)
		var req struct {
			Text string `json:"text"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		id := r.PathValue("id")
		if _, err := db.Get(me, id); err != nil {
			return nil, chatErr(err)
		}
		if err := chatAllow(me, chatMsgMinute, chatMsgHour); err != nil {
			return nil, err
		}
		m, err := db.Post(me, id, req.Text)
		return m, chatErr(err)
	})

	s.user("DELETE /api/chat/conversations/{id}/messages/{seq}", func(r *http.Request) (any, error) {
		db, me, err := s.chatCtx(r)
		if err != nil {
			return nil, err
		}
		return nil, chatErr(db.DeleteMessage(me, r.PathValue("id"), chatSeq(r)))
	})

	s.user("PUT /api/chat/conversations/{id}/read", func(r *http.Request) (any, error) {
		db, me, err := s.chatCtx(r)
		if err != nil {
			return nil, err
		}
		var req struct {
			Seq int64 `json:"seq"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return nil, chatErr(db.MarkRead(me, r.PathValue("id"), req.Seq))
	})

	// A photo or file: the raw body is the file, ?name= its name. Its type
	// comes from its content, never from the browser.
	s.record("POST /api/chat/conversations/{id}/files", "user")
	s.userRaw("POST /api/chat/conversations/{id}/files", func(w http.ResponseWriter, r *http.Request) {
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
		var maxSize, quota int64
		s.store.Read(func(st *store.State) { maxSize, quota = chatLimits(st) })
		if r.ContentLength > maxSize {
			writeErr(w, &Error{Status: http.StatusRequestEntityTooLarge, Msg: fmt.Sprintf("the file is too large (%d MB at most)", maxSize>>20)})
			return
		}
		if err := chatAllow(me, chatFileLimit, chatMsgHour); err != nil {
			writeErr(w, err)
			return
		}
		head := make([]byte, 512)
		k, _ := io.ReadFull(r.Body, head)
		ctype, _, _ := strings.Cut(http.DetectContentType(head[:k]), ";")
		body := io.MultiReader(strings.NewReader(string(head[:k])), r.Body)
		m, err := db.PostFile(me, id, r.URL.Query().Get("name"), ctype, body, maxSize, func(add int64) error {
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

	s.record("GET /api/chat/conversations/{id}/files/{fid}", "user")
	s.userRaw("GET /api/chat/conversations/{id}/files/{fid}", func(w http.ResponseWriter, r *http.Request) {
		db, me, err := s.chatCtx(r)
		if err != nil {
			writeErr(w, err)
			return
		}
		f, a, err := db.OpenFile(me, r.PathValue("id"), r.PathValue("fid"))
		if err != nil {
			writeErr(w, chatErr(err))
			return
		}
		defer f.Close()
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; media-src 'self'; style-src 'unsafe-inline'; sandbox")
		h.Set("Cache-Control", "private, max-age=86400")
		disp, ct := "attachment", "application/octet-stream"
		if chatInlineTypes[a.Type] && r.URL.Query().Get("download") == "" {
			disp, ct = "inline", a.Type
		}
		h.Set("Content-Disposition", disp+"; filename*=UTF-8''"+url.PathEscape(a.Name))
		h.Set("Content-Type", ct)
		http.ServeContent(w, r, "", time.Time{}, f)
	})

	s.chatExtraRoutes()

	// Live updates of the caller's conversations (Server-Sent Events): only
	// the events of the conversations the caller is a member of.
	s.record("GET /api/chat/events", "user")
	s.userRaw("GET /api/chat/events", s.chatEvents)

	s.admin("GET /api/chat/settings", func(r *http.Request) (any, error) {
		return s.chatSettings(), nil
	})

	s.admin("PUT /api/chat/settings", func(r *http.Request) (any, error) {
		var req store.ChatApp
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if req.FileMB < 0 || req.FileMB > 2048 || req.QuotaMB < 0 || req.QuotaMB > 1<<20 || req.VoiceMaxSec < 0 || req.VoiceMaxSec > chatVoiceMaxLimit ||
			(req.VoiceMaxSec > 0 && req.VoiceMaxSec < chatVoiceMinSetting) {
			return nil, badRequest("invalid value")
		}
		if err := s.store.Update(func(st *store.State) error { st.ChatApp = req; return nil }); err != nil {
			return nil, err
		}
		if req.Off {
			s.chatCloseStreams()
			s.audit(r, "chat", "Chat turned off")
		} else {
			s.audit(r, "chat", "Chat settings saved")
		}
		return s.chatSettings(), nil
	})
}

// chatSettings is the administrator's view of the app: settings and totals
// (never the conversations themselves).
func (s *Server) chatSettings() map[string]any {
	var set store.ChatApp
	s.store.Read(func(st *store.State) { set = st.ChatApp })
	convs, used := 0, int64(0)
	if db, err := s.chatDB(); err == nil {
		convs, used = db.Stats()
	}
	if set.FileMB <= 0 {
		set.FileMB = chatDefaultFileMB
	}
	if set.QuotaMB <= 0 {
		set.QuotaMB = chatDefaultQuotaMB
	}
	voiceMax := 0
	s.store.Read(func(st *store.State) { voiceMax = chatVoiceMax(st) })
	return map[string]any{"off": set.Off, "fileMb": set.FileMB, "quotaMb": set.QuotaMB, "voiceMaxSec": voiceMax, "conversations": convs, "used": used}
}

// chatCloseStreams ends every live stream (the app was turned off).
func (s *Server) chatCloseStreams() {
	h := s.chatHub()
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, subs := range h.streams {
		for c := range subs {
			c.end()
		}
	}
}

// chatUserGone forgets a deleted account and ends its streams.
func (s *Server) chatUserGone(name string) {
	h := s.chatHub()
	h.mu.Lock()
	for c := range h.streams[name] {
		c.end()
	}
	h.mu.Unlock()
	if db, err := s.chatDB(); err == nil {
		db.ForgetUser(name)
	}
}

// chatStillAllowed: the account still exists and is enabled, its web
// session (if any) still open, the app still on.
func (s *Server) chatStillAllowed(r *http.Request, me string) bool {
	if s.chatOff() {
		return false
	}
	ok := false
	s.store.Read(func(st *store.State) {
		u := st.User(me)
		ok = u != nil && !u.Disabled
	})
	if !ok {
		return false
	}
	if c, err := r.Cookie(cookieName); err == nil && !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
		if ss := s.sessions.get(c.Value); ss == nil || ss.User != me {
			return false
		}
	}
	return true
}

func (s *Server) chatEvents(w http.ResponseWriter, r *http.Request) {
	_, me, err := s.chatCtx(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	h := s.chatHub()
	st := &chatStream{ch: make(chan []byte, 64), gone: make(chan struct{})}
	h.mu.Lock()
	if len(h.streams[me]) >= chatMaxStreams {
		h.mu.Unlock()
		writeErr(w, &Error{Status: http.StatusTooManyRequests, Msg: "too many open chat pages"})
		return
	}
	if h.streams[me] == nil {
		h.streams[me] = map[*chatStream]struct{}{}
	}
	h.streams[me][st] = struct{}{}
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.streams[me], st)
		if len(h.streams[me]) == 0 {
			delete(h.streams, me)
		}
		h.mu.Unlock()
	}()

	hd := w.Header()
	hd.Set("Content-Type", "text/event-stream")
	hd.Set("Cache-Control", "no-store")
	hd.Set("X-Accel-Buffering", "no")
	hd.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	send := func(b []byte) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(20 * time.Second))
		if _, err := w.Write(b); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	if !send([]byte("retry: 4000\nevent: hello\ndata: {}\n\n")) {
		return
	}
	tick := time.NewTicker(chatPing)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-st.gone:
			return
		case <-s.loopStop:
			return
		case <-tick.C:
			if !s.chatStillAllowed(r, me) || !send([]byte(": ping\n\n")) {
				return
			}
		case b := <-st.ch:
			if !send(append(append([]byte("data: "), b...), '\n', '\n')) {
				return
			}
		}
	}
}
