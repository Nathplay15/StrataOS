package api

import (
	"mime"
	"net/http"
	"strings"
	"sync"
	"time"

	"strataos/internal/agenda"
	"strataos/internal/davcal"
)

// agendaCache keeps the parsed events of a calendar folder while it does
// not change (Coll.Stamp): listings and the reminder loop read it often.
var agendaCache = struct {
	sync.Mutex
	m map[string]agendaParsed
}{m: map[string]agendaParsed{}}

type agendaParsed struct {
	stamp string
	objs  []davcal.Object
}

func agendaObjects(c davcal.Coll) ([]davcal.Object, error) {
	stamp := c.Stamp()
	agendaCache.Lock()
	p, ok := agendaCache.m[c.Dir]
	agendaCache.Unlock()
	if ok && stamp != "" && p.stamp == stamp {
		return p.objs, nil
	}
	objs, err := c.List()
	if err != nil {
		return nil, err
	}
	agendaCache.Lock()
	if len(agendaCache.m) > 2000 {
		agendaCache.m = map[string]agendaParsed{}
	}
	agendaCache.m[c.Dir] = agendaParsed{stamp: stamp, objs: objs}
	agendaCache.Unlock()
	return objs, nil
}

// agendaOccurrences lists the occurrences of a calendar in [from, to).
func agendaOccurrences(id string, c davcal.Coll, from, to time.Time, loc *time.Location) ([]agenda.Occurrence, error) {
	objs, err := agendaObjects(c)
	if err != nil {
		return nil, err
	}
	var out []agenda.Occurrence
	for _, o := range objs {
		occ, err := agenda.Expand(o.Data, from, to, loc)
		if err != nil {
			continue
		}
		for i := range occ {
			occ[i].Calendar, occ[i].ID = id, o.Name
		}
		out = append(out, occ...)
		if len(out) > agenda.MaxOccurrences {
			break
		}
	}
	return out, nil
}

// agendaRange reads ?start=&end= (days or RFC 3339 times).
func agendaRange(r *http.Request, loc *time.Location) (time.Time, time.Time, error) {
	parse := func(v string) (time.Time, error) {
		if t, err := time.ParseInLocation("2006-01-02", v, loc); err == nil {
			return t, nil
		}
		return time.Parse(time.RFC3339, v)
	}
	from, err1 := parse(r.URL.Query().Get("start"))
	to, err2 := parse(r.URL.Query().Get("end"))
	if err1 != nil || err2 != nil || !to.After(from) || to.Sub(from) > agenda.MaxRange {
		return from, to, badRequest("invalid period")
	}
	return from, to, nil
}

type agendaEventReq struct {
	Event    agenda.Event `json:"event"`
	ETag     string       `json:"etag"`
	Calendar string       `json:"calendar"` // PUT: move to this calendar
}

func (s *Server) agendaEventRoutes() {
	// Occurrences of every calendar of the caller, and the birthdays of
	// its contacts, in a period.
	s.agendaUser("GET /api/agenda/events", func(r *http.Request) (any, error) {
		loc := agendaLoc()
		from, to, err := agendaRange(r, loc)
		if err != nil {
			return nil, err
		}
		out := []agenda.Occurrence{}
		for _, c := range s.agendaReachable(r) {
			occ, err := agendaOccurrences(c.id, c.coll, from, to, loc)
			if err != nil {
				continue
			}
			out = append(out, occ...)
		}
		cards, _ := agendaObjects(s.davHandler().UserContacts(userOf(r)))
		for _, o := range cards {
			card, err := agenda.DecodeCard(o.Data)
			if err != nil {
				continue
			}
			ct := agenda.ParseContact(card)
			if b, ok := agenda.ParseBirthday(ct.Birthday); ok && ct.Birthday != "" {
				out = append(out, agenda.Birthdays(o.Name, ct.Name, b, from, to, loc)...)
			}
		}
		agenda.Sort(out)
		if len(out) > agenda.MaxOccurrences {
			out = out[:agenda.MaxOccurrences]
		}
		return out, nil
	})

	s.agendaUser("GET /api/agenda/calendars/{id}/events/{name}", func(r *http.Request) (any, error) {
		c, err := s.agendaCalendar(r, r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		o, err := c.coll.Read(r.PathValue("name"))
		if err != nil {
			return nil, agendaErr(err)
		}
		ev, err := agenda.Parse(o.Data, agendaLoc())
		if err != nil {
			return nil, badRequest("this event cannot be read here")
		}
		return map[string]any{"calendar": c.id, "id": o.Name, "etag": o.ETag(), "event": ev}, nil
	})

	s.agendaUser("POST /api/agenda/calendars/{id}/events", func(r *http.Request) (any, error) {
		c, err := s.agendaCalendar(r, r.PathValue("id"))
		if err == nil {
			err = c.writable()
		}
		if err != nil {
			return nil, err
		}
		var req agendaEventReq
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		req.Event.UID = ""
		data, err := agenda.Apply(nil, req.Event, agendaLoc(), time.Now())
		if err != nil {
			return nil, agendaErr(err)
		}
		ev, _ := agenda.Parse(data, agendaLoc())
		o, err := c.coll.Put(ev.UID+".ics", data, "", davcal.Any)
		if err != nil {
			return nil, agendaErr(err)
		}
		return map[string]string{"calendar": c.id, "id": o.Name, "etag": o.ETag()}, nil
	})

	s.agendaUser("PUT /api/agenda/calendars/{id}/events/{name}", func(r *http.Request) (any, error) {
		c, err := s.agendaCalendar(r, r.PathValue("id"))
		if err == nil {
			err = c.writable()
		}
		if err != nil {
			return nil, err
		}
		var req agendaEventReq
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		name := r.PathValue("name")
		cur, err := c.coll.Read(name)
		if err != nil {
			return nil, agendaErr(err)
		}
		if req.ETag != "" && req.ETag != cur.ETag() {
			return nil, agendaErr(davcal.ErrChanged)
		}
		data, err := agenda.Apply(cur.Data, req.Event, agendaLoc(), time.Now())
		if err != nil {
			return nil, agendaErr(err)
		}
		if req.Calendar != "" && req.Calendar != c.id {
			// Moved to another calendar: written there, then removed here.
			dst, err := s.agendaCalendar(r, req.Calendar)
			if err == nil {
				err = dst.writable()
			}
			if err != nil {
				return nil, err
			}
			o, err := dst.coll.Put(name, data, "", davcal.Any)
			if err != nil {
				return nil, agendaErr(err)
			}
			if err := c.coll.Delete(name, davcal.Match(cur.ETag())); err != nil {
				_ = dst.coll.Delete(name, "")
				return nil, agendaErr(err)
			}
			return map[string]string{"calendar": dst.id, "id": o.Name, "etag": o.ETag()}, nil
		}
		o, err := c.coll.Put(name, data, davcal.Match(cur.ETag()), "")
		if err != nil {
			return nil, agendaErr(err)
		}
		return map[string]string{"calendar": c.id, "id": o.Name, "etag": o.ETag()}, nil
	})

	// Deletes an event, or with ?occurrence= one time of a repeated one.
	s.agendaUser("DELETE /api/agenda/calendars/{id}/events/{name}", func(r *http.Request) (any, error) {
		c, err := s.agendaCalendar(r, r.PathValue("id"))
		if err == nil {
			err = c.writable()
		}
		if err != nil {
			return nil, err
		}
		name := r.PathValue("name")
		etag := r.URL.Query().Get("etag")
		if occ := r.URL.Query().Get("occurrence"); occ != "" {
			loc := agendaLoc()
			at, err := time.Parse(time.RFC3339, occ)
			if err != nil {
				if at, err = time.ParseInLocation("2006-01-02", occ, loc); err != nil {
					return nil, badRequest("invalid occurrence")
				}
			}
			cur, err := c.coll.Read(name)
			if err != nil {
				return nil, agendaErr(err)
			}
			if etag != "" && etag != cur.ETag() {
				return nil, agendaErr(davcal.ErrChanged)
			}
			data, err := agenda.Exclude(cur.Data, at, loc, time.Now())
			if err != nil {
				return nil, agendaErr(err)
			}
			_, err = c.coll.Put(name, data, davcal.Match(cur.ETag()), "")
			return nil, agendaErr(err)
		}
		if err := c.coll.Delete(name, davcal.Match(etag)); err != nil {
			return nil, agendaErr(err)
		}
		return nil, nil
	})

	// The whole calendar as one .ics file.
	s.userRaw("GET /api/agenda/calendars/{id}/export", func(w http.ResponseWriter, r *http.Request) {
		if err := s.agendaOn(); err != nil {
			writeErrLang(w, err, s.reqLang(r))
			return
		}
		c, err := s.agendaCalendar(r, r.PathValue("id"))
		if err != nil {
			writeErrLang(w, err, s.reqLang(r))
			return
		}
		objs, err := c.coll.List()
		if err != nil {
			writeErrLang(w, agendaErr(err), s.reqLang(r))
			return
		}
		var all [][]byte
		for _, o := range objs {
			all = append(all, o.Data)
		}
		data, err := agenda.MergeICS(all, c.name)
		if err != nil {
			writeErrLang(w, err, s.reqLang(r))
			return
		}
		agendaAttachment(w, "text/calendar; charset=utf-8", agendaFileName(c.name, "calendar")+".ics", data)
	})

	// Imports an .ics file: one object per event (an event already there,
	// same UID, is replaced).
	s.agendaUser("POST /api/agenda/calendars/{id}/import", func(r *http.Request) (any, error) {
		c, err := s.agendaCalendar(r, r.PathValue("id"))
		if err == nil {
			err = c.writable()
		}
		if err != nil {
			return nil, err
		}
		var req struct {
			Data string `json:"data"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		items, err := agenda.SplitICS([]byte(req.Data), maxAgendaImport)
		if err != nil {
			return nil, badRequest("this file is not a calendar (.ics) the NAS can read")
		}
		n, skipped := 0, 0
		for _, it := range items {
			if _, err := c.coll.Put(agendaObjectName(it.UID, ".ics"), it.Data, "", ""); err != nil {
				skipped++
				continue
			}
			n++
		}
		return map[string]int{"imported": n, "skipped": skipped}, nil
	})
}

// agendaObjectName is the file name of an imported object.
func agendaObjectName(uid, ext string) string {
	var b strings.Builder
	for _, r := range uid {
		if r < 128 && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._@+=~-", r)) {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	n := strings.TrimLeft(b.String(), "._-~+=@")
	if len(n) > 150 {
		n = n[:150]
	}
	if n == "" {
		n = agenda.NewUID()
	}
	return n + ext
}

// agendaFileName is a download name made of the calendar's name.
func agendaFileName(name, def string) string {
	n := strings.Map(func(r rune) rune {
		if r < 0x20 || strings.ContainsRune(`"\/:*?<>|`, r) {
			return -1
		}
		return r
	}, name)
	if n = strings.TrimSpace(n); n == "" {
		return def
	}
	return n
}

// agendaAttachment sends a file to download.
func agendaAttachment(w http.ResponseWriter, ctype, name string, data []byte) {
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	_, _ = w.Write(data)
}
