// Package chat is the family messaging of the NAS: conversations (the whole
// family, groups, one to one) between NAS accounts, their messages, photos
// and files, and who read what. Everything lives in one folder of the data
// dir, readable by the server only. Messages are stored as written, on the
// NAS (they are not end-to-end encrypted): only the members of a
// conversation can read it through the API, administrators included.
package chat

import (
	"bufio"
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"strataos/internal/sys"
)

// Kinds of conversation.
const (
	Family = "family" // every account of the NAS, always there
	Group  = "group"  // the people its creator added
	Direct = "direct" // two people
)

// FamilyID is the ID of the conversation of the whole family.
const FamilyID = "family"

// Limits.
const (
	MaxText       = 4000 // characters of a message
	MaxTitle      = 80   // characters of a conversation name
	MaxMembers    = 100  // people in a group conversation
	MaxCreated    = 200  // conversations an account created
	MaxFileName   = 200  // characters of a file name
	DefaultPage   = 50   // messages returned at once
	MaxPage       = 200
	previewLength = 120
)

var (
	ErrNotFound = errors.New("conversation not found")
	ErrMessage  = errors.New("message not found")
	ErrNotYours = errors.New("only its author can delete a message")
	ErrOwner    = errors.New("only the person who created this conversation can do this")
	ErrQuota    = errors.New("no more space for chat files")
	ErrTooMany  = errors.New("too many conversations")
	ErrFamily   = errors.New("the family conversation cannot be changed")
)

// ValidationError is a refused input (shown to the user as is).
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, a ...any) error { return &ValidationError{Msg: fmt.Sprintf(format, a...)} }

// Conversation is a conversation and where it stands.
type Conversation struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Title string `json:"title,omitempty"`
	// Members: the accounts of a group or direct conversation (the family
	// one has every account of the NAS, worked out when needed).
	Members []string  `json:"members,omitempty"`
	Owner   string    `json:"owner,omitempty"`
	Created time.Time `json:"created"`
	// The last message: its number, time, author and the start of its text.
	LastSeq  int64     `json:"lastSeq"`
	LastTime time.Time `json:"lastTime,omitzero"`
	LastFrom string    `json:"lastFrom,omitempty"`
	Preview  string    `json:"preview,omitempty"`
}

// File is a photo or file sent in a conversation.
type File struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"` // detected from the content
	Size int64  `json:"size"`
	// Voice: a voice message recorded in the conversation (an audio
	// file), Duration its length in seconds as the recorder measured it.
	Voice    bool    `json:"voice,omitempty"`
	Duration float64 `json:"duration,omitempty"`
}

// Message is one message. A deleted message keeps its place, without its
// text or file.
type Message struct {
	Seq  int64     `json:"seq"`
	From string    `json:"from,omitempty"`
	Time time.Time `json:"time"`
	Text string    `json:"text,omitempty"`
	File *File     `json:"file,omitempty"`
	// Transcript: the words of a voice message, written by the local
	// speech-to-text when a member asked for them.
	Transcript string `json:"transcript,omitempty"`
	Deleted    bool   `json:"deleted,omitempty"`
}

// Event is what the members of a conversation are told at once (live
// updates, notifications). To lists who may receive it.
type Event struct {
	Type    string   `json:"type"` // message, updated, deleted, read, conversation, removed
	Conv    string   `json:"conv"`
	Message *Message `json:"message,omitempty"`
	User    string   `json:"user,omitempty"` // read: who; message: author
	Seq     int64    `json:"seq,omitempty"`  // read: up to which message
	To      []string `json:"-"`
}

type state struct {
	Convs []*Conversation `json:"convs"`
	// Read: per account, per conversation, the last message read.
	Read map[string]map[string]int64 `json:"read"`
	// Muted: per account, the conversations without notifications.
	Muted map[string][]string `json:"muted"`
	// Usage: bytes of files sent by each account.
	Usage map[string]int64 `json:"usage"`
}

// Store holds the conversations of one folder.
type Store struct {
	dir string
	// Accounts returns the active accounts of the NAS (the members of the
	// family conversation). Set by the caller.
	Accounts func() []string
	// Notify receives the events, outside the store's lock. Optional.
	Notify func(Event)

	mu   sync.Mutex
	st   state
	msgs map[string][]Message // loaded conversations, oldest first
}

// Open opens (or creates) the store in dir.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(filepath.Join(dir, "msgs"), 0o700); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(dir, "files"), 0o700); err != nil {
		return nil, err
	}
	_ = os.Chmod(dir, 0o700)
	s := &Store{dir: dir, msgs: map[string][]Message{}, Accounts: func() []string { return nil }}
	b, err := os.ReadFile(filepath.Join(dir, "state.json"))
	switch {
	case err == nil:
		if err := json.Unmarshal(b, &s.st); err != nil {
			return nil, fmt.Errorf("chat state: %w", err)
		}
	case !os.IsNotExist(err):
		return nil, err
	}
	if s.st.Read == nil {
		s.st.Read = map[string]map[string]int64{}
	}
	if s.st.Muted == nil {
		s.st.Muted = map[string][]string{}
	}
	if s.st.Usage == nil {
		s.st.Usage = map[string]int64{}
	}
	if s.find(FamilyID) == nil {
		s.st.Convs = append(s.st.Convs, &Conversation{ID: FamilyID, Kind: Family, Created: time.Now().UTC()})
		if err := s.save(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func bySeq(x Message, seq int64) int { return cmp.Compare(x.Seq, seq) }

func newID() string {
	b := make([]byte, 9)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *Store) save() error {
	b, err := json.Marshal(&s.st)
	if err != nil {
		return err
	}
	return sys.WriteFileAtomic(filepath.Join(s.dir, "state.json"), b, 0o600)
}

func (s *Store) find(id string) *Conversation {
	for _, c := range s.st.Convs {
		if c.ID == id {
			return c
		}
	}
	return nil
}

// members lists the accounts of a conversation.
func (s *Store) members(c *Conversation) []string {
	if c.Kind == Family {
		return s.Accounts()
	}
	return c.Members
}

func (s *Store) isMember(c *Conversation, who string) bool {
	return who != "" && slices.Contains(s.members(c), who)
}

// conv returns a conversation the caller is a member of (any other answers
// "not found": its existence is not revealed).
func (s *Store) conv(who, id string) (*Conversation, error) {
	c := s.find(id)
	if c == nil || !s.isMember(c, who) {
		return nil, ErrNotFound
	}
	return c, nil
}

// emit sends events once the lock is released.
func (s *Store) emit(evs ...Event) {
	if s.Notify == nil {
		return
	}
	for _, e := range evs {
		if len(e.To) > 0 {
			s.Notify(e)
		}
	}
}

// View is a conversation as one member sees it.
type View struct {
	Conversation
	Members []string `json:"members"`
	Unread  int      `json:"unread"`
	Muted   bool     `json:"muted"`
	// ReadBy: per other member, the last message they read.
	ReadBy map[string]int64 `json:"readBy"`
}

func (s *Store) viewLocked(c *Conversation, who string) View {
	v := View{Conversation: *c, Members: slices.Clone(s.members(c)), Muted: slices.Contains(s.st.Muted[who], c.ID), ReadBy: map[string]int64{}}
	if v.Members == nil {
		v.Members = []string{}
	}
	v.Conversation.Members = nil
	last := s.st.Read[who][c.ID]
	if c.LastSeq > last {
		// Counting needs the messages; the ones by the reader are not unread.
		n := 0
		for _, m := range s.loadLocked(c.ID) {
			if m.Seq > last && m.From != who && !m.Deleted {
				n++
			}
		}
		v.Unread = n
	}
	for _, m := range v.Members {
		if m != who {
			v.ReadBy[m] = s.st.Read[m][c.ID]
		}
	}
	return v
}

// List returns the conversations of an account, most recent first.
func (s *Store) List(who string) []View {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []View{}
	for _, c := range s.st.Convs {
		if s.isMember(c, who) {
			out = append(out, s.viewLocked(c, who))
		}
	}
	slices.SortStableFunc(out, func(a, b View) int {
		ta, tb := a.LastTime, b.LastTime
		if ta.IsZero() {
			ta = a.Created
		}
		if tb.IsZero() {
			tb = b.Created
		}
		return tb.Compare(ta)
	})
	return out
}

// Get returns one conversation of an account.
func (s *Store) Get(who, id string) (View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.conv(who, id)
	if err != nil {
		return View{}, err
	}
	return s.viewLocked(c, who), nil
}

// Unread counts the unread messages of an account, all conversations.
func (s *Store) Unread(who string) int {
	n := 0
	for _, v := range s.List(who) {
		n += v.Unread
	}
	return n
}

// CleanTitle checks a conversation name.
func CleanTitle(t string) (string, error) {
	t = strings.Join(strings.Fields(strings.Map(dropControl, t)), " ")
	if utf8.RuneCountInString(t) > MaxTitle {
		return "", invalid("the name is too long (%d characters at most)", MaxTitle)
	}
	return t, nil
}

func dropControl(r rune) rune {
	if r == '\n' || r == '\t' {
		return r
	}
	if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' || (r >= '\u202a' && r <= '\u202e') || (r >= '\u2066' && r <= '\u2069') {
		return -1
	}
	return r
}

// CleanText checks the text of a message: plain text (it is never read as
// HTML), without control characters or direction overrides, at most MaxText
// characters, at most two empty lines in a row.
func CleanText(t string) (string, error) {
	t = strings.ReplaceAll(t, "\r\n", "\n")
	t = strings.ReplaceAll(t, "\r", "\n")
	t = strings.Map(dropControl, t)
	if !utf8.ValidString(t) {
		t = strings.ToValidUTF8(t, "")
	}
	for strings.Contains(t, "\n\n\n\n") {
		t = strings.ReplaceAll(t, "\n\n\n\n", "\n\n\n")
	}
	t = strings.TrimSpace(t)
	if utf8.RuneCountInString(t) > MaxText {
		return "", invalid("the message is too long (%d characters at most)", MaxText)
	}
	return t, nil
}

// cleanMembers keeps the known accounts, without duplicates; an unknown
// name refuses everything (a typo must not add a stranger, or nobody).
func (s *Store) cleanMembers(who string, names []string) ([]string, error) {
	known := s.Accounts()
	out := []string{who}
	for _, n := range names {
		n = strings.TrimSpace(n)
		if n == "" || slices.Contains(out, n) {
			continue
		}
		if !slices.Contains(known, n) {
			return nil, invalid("unknown account: %s", n)
		}
		out = append(out, n)
	}
	if len(out) > MaxMembers {
		return nil, invalid("too many people (%d at most)", MaxMembers)
	}
	return out, nil
}

// CreateGroup starts a group conversation of who with members.
func (s *Store) CreateGroup(who, title string, members []string) (View, error) {
	title, err := CleanTitle(title)
	if err != nil {
		return View{}, err
	}
	if title == "" {
		return View{}, invalid("give the conversation a name")
	}
	s.mu.Lock()
	ms, err := s.cleanMembers(who, members)
	if err != nil {
		s.mu.Unlock()
		return View{}, err
	}
	if len(ms) < 2 {
		s.mu.Unlock()
		return View{}, invalid("add at least one person")
	}
	n := 0
	for _, c := range s.st.Convs {
		if c.Owner == who {
			n++
		}
	}
	if n >= MaxCreated {
		s.mu.Unlock()
		return View{}, ErrTooMany
	}
	c := &Conversation{ID: newID(), Kind: Group, Title: title, Members: ms, Owner: who, Created: time.Now().UTC()}
	s.st.Convs = append(s.st.Convs, c)
	if err := s.save(); err != nil {
		s.st.Convs = s.st.Convs[:len(s.st.Convs)-1]
		s.mu.Unlock()
		return View{}, err
	}
	v := s.viewLocked(c, who)
	s.mu.Unlock()
	s.emit(Event{Type: "conversation", Conv: c.ID, To: slices.Clone(ms)})
	return v, nil
}

// Direct returns the conversation of who with other, created on first use.
func (s *Store) Direct(who, other string) (View, error) {
	other = strings.TrimSpace(other)
	if other == who || other == "" {
		return View{}, invalid("choose someone else")
	}
	s.mu.Lock()
	if !slices.Contains(s.Accounts(), other) || !slices.Contains(s.Accounts(), who) {
		s.mu.Unlock()
		return View{}, invalid("unknown account: %s", other)
	}
	for _, c := range s.st.Convs {
		if c.Kind == Direct && slices.Contains(c.Members, who) && slices.Contains(c.Members, other) {
			v := s.viewLocked(c, who)
			s.mu.Unlock()
			return v, nil
		}
	}
	c := &Conversation{ID: newID(), Kind: Direct, Members: []string{who, other}, Owner: who, Created: time.Now().UTC()}
	s.st.Convs = append(s.st.Convs, c)
	if err := s.save(); err != nil {
		s.st.Convs = s.st.Convs[:len(s.st.Convs)-1]
		s.mu.Unlock()
		return View{}, err
	}
	v := s.viewLocked(c, who)
	s.mu.Unlock()
	s.emit(Event{Type: "conversation", Conv: c.ID, To: []string{who, other}})
	return v, nil
}

// Update renames a group conversation and changes its members (its
// creator only; the creator always stays in it).
func (s *Store) Update(who, id string, title *string, members *[]string) (View, error) {
	s.mu.Lock()
	c, err := s.conv(who, id)
	if err != nil {
		s.mu.Unlock()
		return View{}, err
	}
	if c.Kind != Group {
		s.mu.Unlock()
		return View{}, ErrFamily
	}
	if c.Owner != who {
		s.mu.Unlock()
		return View{}, ErrOwner
	}
	newTitle, newMembers := c.Title, c.Members
	if title != nil {
		t, err := CleanTitle(*title)
		if err != nil || t == "" {
			s.mu.Unlock()
			if err == nil {
				err = invalid("give the conversation a name")
			}
			return View{}, err
		}
		newTitle = t
	}
	if members != nil {
		ms, err := s.cleanMembers(who, *members)
		if err != nil {
			s.mu.Unlock()
			return View{}, err
		}
		if len(ms) < 2 {
			s.mu.Unlock()
			return View{}, invalid("add at least one person")
		}
		newMembers = ms
	}
	var gone []string
	for _, m := range c.Members {
		if !slices.Contains(newMembers, m) {
			gone = append(gone, m)
		}
	}
	oldTitle, oldMembers := c.Title, c.Members
	c.Title, c.Members = newTitle, newMembers
	if err := s.save(); err != nil {
		c.Title, c.Members = oldTitle, oldMembers
		s.mu.Unlock()
		return View{}, err
	}
	v := s.viewLocked(c, who)
	s.mu.Unlock()
	s.emit(Event{Type: "conversation", Conv: c.ID, To: slices.Clone(newMembers)}, Event{Type: "removed", Conv: c.ID, To: gone})
	return v, nil
}

// Leave takes who out of a group conversation. The last one to leave
// deletes it; when its creator leaves, the next member takes it over.
func (s *Store) Leave(who, id string) error {
	s.mu.Lock()
	c, err := s.conv(who, id)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	if c.Kind != Group {
		s.mu.Unlock()
		return ErrFamily
	}
	rest := slices.DeleteFunc(slices.Clone(c.Members), func(m string) bool { return m == who })
	if len(rest) == 0 {
		s.mu.Unlock()
		return s.Delete(who, id)
	}
	oldMembers, oldOwner := c.Members, c.Owner
	c.Members = rest
	if c.Owner == who {
		c.Owner = rest[0]
	}
	if err := s.save(); err != nil {
		c.Members, c.Owner = oldMembers, oldOwner
		s.mu.Unlock()
		return err
	}
	s.mu.Unlock()
	s.emit(Event{Type: "conversation", Conv: id, To: rest}, Event{Type: "removed", Conv: id, To: []string{who}})
	return nil
}

// Delete deletes a group conversation, its messages and files, for every
// member (its creator only).
func (s *Store) Delete(who, id string) error {
	s.mu.Lock()
	c, err := s.conv(who, id)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	if c.Kind != Group {
		s.mu.Unlock()
		return ErrFamily
	}
	if c.Owner != who && len(c.Members) > 1 {
		s.mu.Unlock()
		return ErrOwner
	}
	to := slices.Clone(c.Members)
	err = s.dropLocked(c)
	s.mu.Unlock()
	if err == nil {
		s.emit(Event{Type: "removed", Conv: id, To: to})
	}
	return err
}

// dropLocked removes a conversation with its messages and files.
func (s *Store) dropLocked(c *Conversation) error {
	for _, m := range s.loadLocked(c.ID) {
		if m.File != nil && !m.Deleted {
			s.st.Usage[m.From] = max(0, s.st.Usage[m.From]-m.File.Size)
		}
	}
	s.st.Convs = slices.DeleteFunc(s.st.Convs, func(x *Conversation) bool { return x == c })
	for u := range s.st.Read {
		delete(s.st.Read[u], c.ID)
	}
	for u := range s.st.Muted {
		s.st.Muted[u] = slices.DeleteFunc(s.st.Muted[u], func(x string) bool { return x == c.ID })
	}
	delete(s.msgs, c.ID)
	if err := s.save(); err != nil {
		return err
	}
	_ = os.Remove(s.msgPath(c.ID))
	_ = os.RemoveAll(filepath.Join(s.dir, "files", c.ID))
	return nil
}

func (s *Store) msgPath(id string) string { return filepath.Join(s.dir, "msgs", id+".jsonl") }

// loadLocked returns the messages of a conversation, read from disk once.
// The file is a journal: each line a message, or a later line deleting it.
func (s *Store) loadLocked(id string) []Message {
	if m, ok := s.msgs[id]; ok {
		return m
	}
	var out []Message
	f, err := os.Open(s.msgPath(id))
	if err == nil {
		defer f.Close()
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
		for sc.Scan() {
			var m Message
			if json.Unmarshal(sc.Bytes(), &m) != nil || m.Seq <= 0 {
				continue
			}
			if n := len(out); n > 0 && m.Seq <= out[n-1].Seq {
				if i, ok := slices.BinarySearchFunc(out, m.Seq, bySeq); ok {
					out[i] = m
				}
				continue
			}
			out = append(out, m)
		}
		if err := sc.Err(); err != nil {
			slog.Warn("chat: read messages", "conv", id, "err", err)
		}
	} else if !os.IsNotExist(err) {
		slog.Warn("chat: open messages", "conv", id, "err", err)
	}
	if out == nil {
		out = []Message{}
	}
	s.msgs[id] = out
	return out
}

func (s *Store) appendLocked(id string, m Message) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(s.msgPath(id), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// History returns messages of a conversation: the latest limit before the
// message number before (0: the latest), oldest first.
func (s *Store) History(who, id string, before int64, limit int) ([]Message, error) {
	if limit <= 0 {
		limit = DefaultPage
	}
	limit = min(limit, MaxPage)
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.conv(who, id); err != nil {
		return nil, err
	}
	all := s.loadLocked(id)
	end := len(all)
	if before > 0 {
		end, _ = slices.BinarySearchFunc(all, before, bySeq)
	}
	start := max(0, end-limit)
	return slices.Clone(all[start:end]), nil
}

// Since returns the messages after a number (what a page missed while it
// was away), at most MaxPage.
func (s *Store) Since(who, id string, after int64) ([]Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.conv(who, id); err != nil {
		return nil, err
	}
	all := s.loadLocked(id)
	i, _ := slices.BinarySearchFunc(all, after+1, bySeq)
	out := all[i:]
	if len(out) > MaxPage {
		out = out[len(out)-MaxPage:]
	}
	return slices.Clone(out), nil
}

func preview(m Message) string {
	if m.Text == "" && m.File != nil && m.File.Voice {
		return "🎤 " + VoiceLength(m.File.Duration)
	}
	if m.Text == "" && m.File != nil {
		return "📎 " + m.File.Name
	}
	p := strings.Join(strings.Fields(m.Text), " ")
	if utf8.RuneCountInString(p) > previewLength {
		p = string([]rune(p)[:previewLength]) + "…"
	}
	return p
}

// post adds a message (the lock is held).
func (s *Store) postLocked(c *Conversation, m Message) (Message, error) {
	m.Seq = c.LastSeq + 1
	m.Time = time.Now().UTC()
	all := s.loadLocked(c.ID)
	if err := s.appendLocked(c.ID, m); err != nil {
		return Message{}, err
	}
	s.msgs[c.ID] = append(all, m)
	c.LastSeq, c.LastTime, c.LastFrom, c.Preview = m.Seq, m.Time, m.From, preview(m)
	// Writing is reading up to there.
	if s.st.Read[m.From] == nil {
		s.st.Read[m.From] = map[string]int64{}
	}
	s.st.Read[m.From][c.ID] = m.Seq
	if m.File != nil {
		s.st.Usage[m.From] += m.File.Size
	}
	return m, s.save()
}

// Post sends a text message.
func (s *Store) Post(who, id, text string) (Message, error) {
	text, err := CleanText(text)
	if err != nil {
		return Message{}, err
	}
	if text == "" {
		return Message{}, invalid("the message is empty")
	}
	s.mu.Lock()
	c, err := s.conv(who, id)
	if err != nil {
		s.mu.Unlock()
		return Message{}, err
	}
	m, err := s.postLocked(c, Message{From: who, Text: text})
	to := slices.Clone(s.members(c))
	s.mu.Unlock()
	if err != nil {
		return Message{}, err
	}
	s.emit(Event{Type: "message", Conv: id, Message: &m, User: who, To: to})
	return m, nil
}

// CleanFileName keeps a file name usable everywhere.
func CleanFileName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`/\:*?"<>|`, r) || (r >= '\u202a' && r <= '\u202e') || (r >= '\u2066' && r <= '\u2069') {
			return -1
		}
		return r
	}, name)
	name = strings.TrimSpace(strings.Trim(name, "."))
	if utf8.RuneCountInString(name) > MaxFileName {
		ext := filepath.Ext(name)
		if utf8.RuneCountInString(ext) > 20 {
			ext = ""
		}
		name = string([]rune(name)[:MaxFileName-utf8.RuneCountInString(ext)]) + ext
	}
	if name == "" || name == "." {
		name = "file"
	}
	return name
}

// PostFile sends a photo or file: r is read up to max bytes; quota checks
// the space left to the sender. ctype is the type detected from the content.
func (s *Store) PostFile(who, id, name, ctype string, r io.Reader, maxSize int64, quota func(int64) error) (Message, error) {
	return s.postFile(who, id, &File{ID: newID(), Name: CleanFileName(name), Type: ctype}, r, maxSize, quota)
}

func (s *Store) postFile(who, id string, f *File, r io.Reader, maxSize int64, quota func(int64) error) (Message, error) {
	s.mu.Lock()
	if _, err := s.conv(who, id); err != nil {
		s.mu.Unlock()
		return Message{}, err
	}
	s.mu.Unlock()
	dir := filepath.Join(s.dir, "files", id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Message{}, err
	}
	path := filepath.Join(dir, f.ID)
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return Message{}, err
	}
	n, err := io.Copy(out, io.LimitReader(r, maxSize+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	fail := func(e error) (Message, error) { _ = os.Remove(path); return Message{}, e }
	switch {
	case err != nil:
		return fail(err)
	case n > maxSize:
		return fail(invalid("the file is too large (%d MB at most)", maxSize>>20))
	case n == 0:
		return fail(invalid("the file is empty"))
	}
	f.Size = n
	if quota != nil {
		if err := quota(n); err != nil {
			return fail(err)
		}
	}
	s.mu.Lock()
	c, err := s.conv(who, id) // still a member?
	if err != nil {
		s.mu.Unlock()
		return fail(err)
	}
	m, err := s.postLocked(c, Message{From: who, File: f})
	to := slices.Clone(s.members(c))
	s.mu.Unlock()
	if err != nil {
		return fail(err)
	}
	s.emit(Event{Type: "message", Conv: id, Message: &m, User: who, To: to})
	return m, nil
}

// OpenFile opens a file of a conversation for one of its members.
func (s *Store) OpenFile(who, id, fid string) (*os.File, File, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.conv(who, id); err != nil {
		return nil, File{}, err
	}
	for _, m := range s.loadLocked(id) {
		if m.File != nil && m.File.ID == fid && !m.Deleted {
			f, err := os.Open(filepath.Join(s.dir, "files", id, fid))
			if err != nil {
				return nil, File{}, ErrMessage
			}
			return f, *m.File, nil
		}
	}
	return nil, File{}, ErrMessage
}

// DeleteMessage deletes a message for everyone (its author only): its text
// and file are gone, "message deleted" stays in its place.
func (s *Store) DeleteMessage(who, id string, seq int64) error {
	s.mu.Lock()
	c, err := s.conv(who, id)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	all := s.loadLocked(id)
	i, ok := slices.BinarySearchFunc(all, seq, bySeq)
	if !ok || all[i].Deleted {
		s.mu.Unlock()
		return ErrMessage
	}
	m := all[i]
	if m.From != who {
		s.mu.Unlock()
		return ErrNotYours
	}
	gone := Message{Seq: m.Seq, From: m.From, Time: m.Time, Deleted: true}
	if err := s.appendLocked(id, gone); err != nil {
		s.mu.Unlock()
		return err
	}
	all[i] = gone
	if m.File != nil {
		_ = os.Remove(filepath.Join(s.dir, "files", id, m.File.ID))
		s.st.Usage[m.From] = max(0, s.st.Usage[m.From]-m.File.Size)
	}
	if c.LastSeq == seq {
		c.Preview = ""
	}
	err = s.save()
	to := slices.Clone(s.members(c))
	s.mu.Unlock()
	s.emit(Event{Type: "deleted", Conv: id, Seq: seq, To: to})
	return err
}

// MarkRead records that who read a conversation up to seq.
func (s *Store) MarkRead(who, id string, seq int64) error {
	s.mu.Lock()
	c, err := s.conv(who, id)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	seq = min(seq, c.LastSeq)
	if s.st.Read[who] == nil {
		s.st.Read[who] = map[string]int64{}
	}
	if seq <= s.st.Read[who][id] {
		s.mu.Unlock()
		return nil
	}
	s.st.Read[who][id] = seq
	err = s.save()
	to := slices.Clone(s.members(c))
	s.mu.Unlock()
	s.emit(Event{Type: "read", Conv: id, User: who, Seq: seq, To: to})
	return err
}

// SetMuted turns the notifications of a conversation off (or on) for who.
func (s *Store) SetMuted(who, id string, muted bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.conv(who, id); err != nil {
		return err
	}
	l := slices.DeleteFunc(s.st.Muted[who], func(x string) bool { return x == id })
	if muted {
		l = append(l, id)
	}
	if len(l) == 0 {
		delete(s.st.Muted, who)
	} else {
		s.st.Muted[who] = l
	}
	return s.save()
}

// Muted tells whether who turned the notifications of a conversation off.
func (s *Store) Muted(who, id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Contains(s.st.Muted[who], id)
}

// Members lists the accounts of a conversation (for notifications).
func (s *Store) Members(id string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.find(id); c != nil {
		return slices.Clone(s.members(c))
	}
	return nil
}

// IsMember tells whether who is in a conversation now.
func (s *Store) IsMember(who, id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.find(id)
	return c != nil && s.isMember(c, who)
}

// Usage is the space taken by the files an account sent.
func (s *Store) Usage(who string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st.Usage[who]
}

// Stats counts the conversations and the space of all files (administrator view).
func (s *Store) Stats() (convs int, bytes int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, u := range s.st.Usage {
		bytes += u
	}
	return len(s.st.Convs), bytes
}

// ForgetUser takes a deleted account out of every conversation: its
// conversations one to one are deleted, it leaves the groups (its messages
// stay in them, under its name), its reading state goes.
func (s *Store) ForgetUser(name string) {
	s.mu.Lock()
	var evs []Event
	for _, c := range slices.Clone(s.st.Convs) {
		switch {
		case c.Kind == Direct && slices.Contains(c.Members, name):
			to := slices.DeleteFunc(slices.Clone(c.Members), func(m string) bool { return m == name })
			if err := s.dropLocked(c); err == nil {
				evs = append(evs, Event{Type: "removed", Conv: c.ID, To: to})
			}
		case c.Kind == Group && slices.Contains(c.Members, name):
			c.Members = slices.DeleteFunc(slices.Clone(c.Members), func(m string) bool { return m == name })
			if len(c.Members) == 0 {
				_ = s.dropLocked(c)
				continue
			}
			if c.Owner == name {
				c.Owner = c.Members[0]
			}
			evs = append(evs, Event{Type: "conversation", Conv: c.ID, To: slices.Clone(c.Members)})
		}
	}
	delete(s.st.Read, name)
	delete(s.st.Muted, name)
	if err := s.save(); err != nil {
		slog.Warn("chat: forget user", "user", name, "err", err)
	}
	s.mu.Unlock()
	s.emit(evs...)
}
