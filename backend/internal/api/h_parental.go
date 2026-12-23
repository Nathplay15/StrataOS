package api

import (
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"strataos/internal/guard"
	"strataos/internal/parental"
	"strataos/internal/store"
)

// Network parental control: per child device, Internet time slots, a pause
// button and a content filter (internal/parental). Administrators only.
//
// Every change goes through parentalChange: the new rules are checked
// (MAC addresses, never the NAS or the router), loaded in one nftables
// transaction and, when that fails, the previous configuration and table
// come back and the change is refused. The table has no input chain: the
// NAS itself stays reachable from every device.

var (
	parentalApplier parental.Applier
	parentalMu      sync.Mutex // one change (or apply) at a time
	parentalWake    = make(chan struct{}, 1)
	parentalErr     struct {
		sync.Mutex
		msg string
	}
	// parentalClients lists the devices seen by the NAS (replaced in tests).
	parentalClients = parental.Clients
	// parentalProtected lists the MACs never controlled (replaced in tests).
	parentalProtected = parental.ProtectedNow
)

func (s *Server) parentalConfig() parental.Config {
	var c parental.Config
	s.store.Read(func(st *store.State) { c = st.Parental.Clone() })
	return c
}

// parentalAPIfaces returns the links of the NAS hotspot.
func (s *Server) parentalAPIfaces() []string {
	var out []string
	s.store.Read(func(st *store.State) {
		if n := st.Network; n != nil && n.AP != nil && n.AP.Enabled && n.AP.Iface != "" {
			out = append(out, n.AP.Iface)
		}
	})
	return out
}

func setParentalErr(err error) {
	parentalErr.Lock()
	defer parentalErr.Unlock()
	parentalErr.msg = ""
	if err != nil {
		parentalErr.msg = err.Error()
	}
}

// applyParentalLocked loads the table for the configuration now (caller
// holds parentalMu).
func (s *Server) applyParentalLocked() error {
	c := s.parentalConfig()
	err := parentalApplier.Apply(parental.Render(parental.Compute(c, time.Now())))
	setParentalErr(err)
	return err
}

// parentalChange applies fn to a copy of the configuration, saves and
// loads it; when loading fails, the previous configuration is saved and
// loaded again and the error returned.
func (s *Server) parentalChange(fn func(c *parental.Config) error) error {
	parentalMu.Lock()
	defer parentalMu.Unlock()
	prev := s.parentalConfig()
	next := prev.Clone()
	if err := fn(&next); err != nil {
		return err
	}
	if err := s.store.Update(func(st *store.State) error { st.Parental = next; return nil }); err != nil {
		return err
	}
	if err := s.applyParentalLocked(); err != nil {
		_ = s.store.Update(func(st *store.State) error { st.Parental = prev; return nil })
		if e2 := s.applyParentalLocked(); e2 != nil {
			slog.Error("parental control: previous rules could not be loaded again", "error", e2)
		}
		return badRequest("the rules could not be applied, the previous ones are kept: " + err.Error())
	}
	return nil
}

// parentalLoop keeps the table in step with the clock (time slots, end of
// pauses and extra time) and loads it again if something removed it.
func (s *Server) parentalLoop() {
	select {
	case <-time.After(5 * time.Second):
	case <-s.loopStop:
		return
	}
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		parentalMu.Lock()
		now := time.Now()
		if c := s.parentalConfig(); c.Expire(now) {
			_ = s.store.Update(func(st *store.State) error { st.Parental.Expire(now); return nil })
		}
		if err := s.applyParentalLocked(); err != nil {
			slog.Error("parental control: rules not applied", "error", err)
		}
		parentalMu.Unlock()
		select {
		case <-t.C:
		case <-parentalWake:
		case <-s.loopStop:
			return
		}
	}
}

// parentalView is the page's data.
type parentalView struct {
	Config    parental.Config            `json:"config"`
	Status    []parental.Status          `json:"status"`
	Clients   []parental.Client          `json:"clients"`
	Hotspot   bool                       `json:"hotspot"` // the NAS WiFi hotspot is on
	MyMAC     string                     `json:"myMac,omitempty"`
	Applied   bool                       `json:"applied"` // the rules are in force
	Error     string                     `json:"error,omitempty"`
	Resolvers map[string]string          `json:"resolvers"`
	Protected map[string]string          `json:"protected"`
	Now       time.Time                  `json:"now"`
	Seen      map[string]parental.Client `json:"seen"` // controlled devices seen now, by MAC
}

func (s *Server) parentalView(r *http.Request) parentalView {
	c := s.parentalConfig()
	aps := s.parentalAPIfaces()
	cl := parentalClients(aps)
	now := time.Now()
	v := parentalView{Config: c, Status: []parental.Status{}, Clients: []parental.Client{}, Hotspot: len(aps) > 0,
		Resolvers: map[string]string{}, Protected: map[string]string{}, Now: now, Seen: map[string]parental.Client{}}
	for k, r := range parental.Resolvers {
		v.Resolvers[k] = r.Name
	}
	for k, why := range parentalProtected(cl) {
		v.Protected[k] = why
	}
	for _, d := range c.Devices {
		v.Status = append(v.Status, d.State(now))
	}
	for _, x := range cl {
		if c.Device(x.MAC) != nil {
			v.Seen[x.MAC] = x
		}
		if v.Protected[x.MAC] == "" {
			v.Clients = append(v.Clients, x)
		}
	}
	if ip, ok := guard.ParseIP(clientIP(r)); ok {
		v.MyMAC = parental.MACOf(cl, ip.String())
	}
	want := parentalApplier.Last() != ""
	v.Applied = !want || parental.Present()
	parentalErr.Lock()
	v.Error = parentalErr.msg
	parentalErr.Unlock()
	return v
}

// myParentalMAC returns the MAC of the device making the request ("" when
// the NAS does not see it on its networks).
func myParentalMAC(r *http.Request, cl []parental.Client) string {
	if ip, ok := guard.ParseIP(clientIP(r)); ok {
		return parental.MACOf(cl, ip.String())
	}
	return ""
}

type parentalTarget struct {
	MAC     string `json:"mac"`
	Child   string `json:"child"`
	Minutes int    `json:"minutes"`
}

func (t parentalTarget) name() string {
	if t.Child != "" {
		return t.Child
	}
	return t.MAC
}

func (s *Server) parentalRoutes() {
	s.admin("GET /api/parental", func(r *http.Request) (any, error) {
		return s.parentalView(r), nil
	})

	// The whole settings (devices, time slots, filters). The pauses and
	// extra time are kept as they are: they have their own buttons.
	s.admin("PUT /api/parental", func(r *http.Request) (any, error) {
		var req parental.Config
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		cl := parentalClients(s.parentalAPIfaces())
		if err := req.Validate(parentalProtected(cl)); err != nil {
			return nil, badErr(err)
		}
		err := s.parentalChange(func(c *parental.Config) error {
			req.KeepRuntime(*c)
			*c = req
			return nil
		})
		if err != nil {
			return nil, err
		}
		s.audit(r, "parental", fmt.Sprintf("Parental control: enabled=%v, %d devices", req.Enabled, len(req.Devices)))
		return s.parentalView(r), nil
	})

	// Pause the Internet of a device, or of every device of a child
	// (minutes 0: until resumed).
	s.admin("POST /api/parental/pause", func(r *http.Request) (any, error) {
		var req parentalTarget
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if req.Minutes < 0 || time.Duration(req.Minutes)*time.Minute > parental.MaxPause {
			return nil, badRequest("invalid duration")
		}
		cl := parentalClients(s.parentalAPIfaces())
		me := myParentalMAC(r, cl)
		err := s.parentalChange(func(c *parental.Config) error {
			if !c.Enabled {
				return badRequest("turn the parental control on first")
			}
			idx := c.Targets(req.MAC, req.Child)
			if len(idx) == 0 {
				return &Error{Status: http.StatusNotFound, Msg: "unknown device"}
			}
			for _, i := range idx {
				if me != "" && c.Devices[i].MAC == me {
					return badRequest("this is the device you are using: it cannot be paused from itself")
				}
			}
			for _, i := range idx {
				d := &c.Devices[i]
				d.Paused, d.PausedUntil = true, time.Time{}
				if req.Minutes > 0 {
					d.PausedUntil = time.Now().Add(time.Duration(req.Minutes) * time.Minute).Truncate(time.Second)
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		s.audit(r, "parental", fmt.Sprintf("Internet paused for %s (%d min, 0 = until resumed)", req.name(), req.Minutes))
		return s.parentalView(r), nil
	})

	s.admin("POST /api/parental/resume", func(r *http.Request) (any, error) {
		var req parentalTarget
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		err := s.parentalChange(func(c *parental.Config) error {
			idx := c.Targets(req.MAC, req.Child)
			if len(idx) == 0 {
				return &Error{Status: http.StatusNotFound, Msg: "unknown device"}
			}
			for _, i := range idx {
				c.Devices[i].Paused, c.Devices[i].PausedUntil = false, time.Time{}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		s.audit(r, "parental", "Internet resumed for "+req.name())
		return s.parentalView(r), nil
	})

	// Extra time: the time slots do not apply until then (0 ends it).
	s.admin("POST /api/parental/bonus", func(r *http.Request) (any, error) {
		var req parentalTarget
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if req.Minutes < 0 || time.Duration(req.Minutes)*time.Minute > parental.MaxBonus {
			return nil, badRequest("invalid duration")
		}
		err := s.parentalChange(func(c *parental.Config) error {
			idx := c.Targets(req.MAC, req.Child)
			if len(idx) == 0 {
				return &Error{Status: http.StatusNotFound, Msg: "unknown device"}
			}
			for _, i := range idx {
				c.Devices[i].BonusUntil = time.Time{}
				if req.Minutes > 0 {
					c.Devices[i].BonusUntil = time.Now().Add(time.Duration(req.Minutes) * time.Minute).Truncate(time.Second)
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		s.audit(r, "parental", fmt.Sprintf("Extra Internet time for %s: %d min", req.name(), req.Minutes))
		return s.parentalView(r), nil
	})

	// Settings of the built-in app (App Center): off = rules not applied.
	s.admin("GET /api/parental/settings", func(r *http.Request) (any, error) {
		return map[string]bool{"off": !s.parentalConfig().Enabled}, nil
	})
	s.admin("PUT /api/parental/settings", func(r *http.Request) (any, error) {
		var req struct {
			Off bool `json:"off"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if err := s.parentalChange(func(c *parental.Config) error { c.Enabled = !req.Off; return nil }); err != nil {
			return nil, err
		}
		s.audit(r, "parental", fmt.Sprintf("Parental control: enabled=%v", !req.Off))
		return map[string]bool{"off": req.Off}, nil
	})
}
