// Package parental is the network parental control of StrataOS: per child
// device (identified by its MAC address), Internet time slots (bedtime,
// school nights), a pause button and a content filter.
//
// It only acts on the traffic that goes through the NAS (its WiFi hotspot,
// or a device using the NAS as its gateway): the NAS is not the router of
// the home, so a device on the router's own WiFi, on mobile data or behind a
// VPN is out of its reach. The UI says so plainly.
//
// Everything is one nftables table of its own (inet strata_parental), loaded
// in one transaction: a forward chain that drops the traffic of the paused
// devices, and a NAT chain that sends the DNS queries of the filtered
// devices to a family resolver. The table never has an input or output
// chain: the NAS itself (its web interface, shares, SSH) stays reachable
// from every device whatever the rules say, so the administrator can never
// be locked out by them.
package parental

import (
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Content filter levels.
const (
	FilterOff    = ""
	FilterFamily = "family" // adult and malicious sites blocked
	FilterStrict = "strict" // also forces SafeSearch, blocks proxies and VPN sites
)

// Resolver is a public DNS service that filters by itself.
type Resolver struct {
	Name string
	V4   string
	V6   string
}

// Resolvers of each filter level. Public services on purpose: nothing to
// install, nothing to keep up to date on the NAS.
var Resolvers = map[string]Resolver{
	FilterFamily: {Name: "Cloudflare for Families", V4: "1.1.1.3", V6: "2606:4700:4700::1113"},
	FilterStrict: {Name: "CleanBrowsing Family", V4: "185.228.168.168", V6: "2a0d:2a00:1::"},
}

// Limits.
const (
	MaxDevices = 100
	MaxRules   = 20
	MaxName    = 64
	// MaxPause is the longest pause with an end (a week); longer: until resumed.
	MaxPause = 7 * 24 * time.Hour
	// MaxBonus is the longest extra time granted at once.
	MaxBonus = 12 * time.Hour
)

// Rule is a time slot without Internet: from From on each of Days until To
// (the next day when To is not after From, e.g. 21:00 → 07:00).
type Rule struct {
	Days []int  `json:"days"` // 0 = Sunday … 6 = Saturday: the day the slot starts
	From string `json:"from"` // HH:MM
	To   string `json:"to"`   // HH:MM
}

// Device is a child's device.
type Device struct {
	MAC    string `json:"mac"`             // aa:bb:cc:dd:ee:ff (lower case)
	Name   string `json:"name"`            // "Léa's tablet"
	Child  string `json:"child,omitempty"` // "Léa": groups the devices of one child
	Filter string `json:"filter,omitempty"`
	Rules  []Rule `json:"rules"`
	// Paused: no Internet until PausedUntil (zero: until resumed).
	Paused      bool      `json:"paused,omitempty"`
	PausedUntil time.Time `json:"pausedUntil,omitzero"`
	// BonusUntil: Internet allowed despite the time slots until then.
	BonusUntil time.Time `json:"bonusUntil,omitzero"`
}

// Config is the parental control (State.Parental).
type Config struct {
	// Enabled: the rules are applied (off: everything is allowed, nothing
	// is lost).
	Enabled bool     `json:"enabled"`
	Devices []Device `json:"devices"`
}

// NormMAC returns the canonical form of an EUI-48 address.
func NormMAC(s string) (string, error) {
	hw, err := net.ParseMAC(strings.TrimSpace(s))
	if err != nil || len(hw) != 6 {
		return "", fmt.Errorf("invalid MAC address %q", s)
	}
	if hw[0]&1 == 1 {
		return "", fmt.Errorf("%s is a group (multicast) address, not a device", hw)
	}
	if slices.Equal([]byte(hw), make([]byte, 6)) {
		return "", fmt.Errorf("invalid MAC address %q", s)
	}
	return hw.String(), nil
}

// Randomized reports whether a MAC address is locally administered: the
// "private address" phones and computers make up for each WiFi network.
func Randomized(mac string) bool {
	hw, err := net.ParseMAC(mac)
	return err == nil && len(hw) > 0 && hw[0]&2 == 2
}

// parseClock reads HH:MM into minutes after midnight.
func parseClock(s string) (int, bool) {
	t, err := time.Parse("15:04", s)
	if err != nil || len(s) != 5 {
		return 0, false
	}
	return t.Hour()*60 + t.Minute(), true
}

func cleanText(s string, max int, what string, required bool) (string, error) {
	s = strings.TrimSpace(s)
	if required && s == "" {
		return "", fmt.Errorf("the %s is required", what)
	}
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > max {
		return "", fmt.Errorf("the %s is %d characters at most", what, max)
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("the %s contains a control character", what)
		}
	}
	return s, nil
}

// Protected tells why a MAC address must never be blocked ("" when it can
// be): the NAS's own interfaces and the router (blocking the router's
// address would cut the Internet of everything that goes through the NAS).
type Protected map[string]string

// Validate checks and normalizes the configuration.
func (c *Config) Validate(protected Protected) error {
	if len(c.Devices) > MaxDevices {
		return fmt.Errorf("%d devices at most", MaxDevices)
	}
	seen := map[string]bool{}
	for i := range c.Devices {
		d := &c.Devices[i]
		mac, err := NormMAC(d.MAC)
		if err != nil {
			return err
		}
		d.MAC = mac
		if why := protected[mac]; why != "" {
			return fmt.Errorf("%s is %s: it cannot be controlled", mac, why)
		}
		if seen[mac] {
			return fmt.Errorf("the device %s is in the list twice", mac)
		}
		seen[mac] = true
		if d.Name, err = cleanText(d.Name, MaxName, "device name", true); err != nil {
			return err
		}
		if d.Child, err = cleanText(d.Child, MaxName, "child's name", false); err != nil {
			return err
		}
		if _, ok := Resolvers[d.Filter]; d.Filter != FilterOff && !ok {
			return fmt.Errorf("unknown filter %q", d.Filter)
		}
		if len(d.Rules) > MaxRules {
			return fmt.Errorf("%d time slots per device at most", MaxRules)
		}
		if d.Rules == nil {
			d.Rules = []Rule{}
		}
		for j := range d.Rules {
			r := &d.Rules[j]
			if len(r.Days) == 0 || len(r.Days) > 7 {
				return fmt.Errorf("%s: choose at least one day for each time slot", d.Name)
			}
			days := map[int]bool{}
			for _, x := range r.Days {
				if x < 0 || x > 6 || days[x] {
					return fmt.Errorf("%s: invalid day", d.Name)
				}
				days[x] = true
			}
			slices.Sort(r.Days)
			f, ok1 := parseClock(r.From)
			t, ok2 := parseClock(r.To)
			if !ok1 || !ok2 {
				return fmt.Errorf("%s: times are written HH:MM", d.Name)
			}
			if f == t {
				return fmt.Errorf("%s: a time slot cannot start and end at the same time", d.Name)
			}
		}
	}
	if c.Devices == nil {
		c.Devices = []Device{}
	}
	return nil
}

// Device returns the device with this MAC address.
func (c *Config) Device(mac string) *Device {
	for i := range c.Devices {
		if c.Devices[i].MAC == mac {
			return &c.Devices[i]
		}
	}
	return nil
}

// KeepRuntime copies the pause and extra time of the devices of prev into
// c: they are changed by their own buttons, never by saving the settings.
func (c *Config) KeepRuntime(prev Config) {
	for i := range c.Devices {
		d := &c.Devices[i]
		d.Paused, d.PausedUntil, d.BonusUntil = false, time.Time{}, time.Time{}
		if p := prev.Device(d.MAC); p != nil {
			d.Paused, d.PausedUntil, d.BonusUntil = p.Paused, p.PausedUntil, p.BonusUntil
		}
	}
}

// Expire clears the pauses and extra times that are over; it reports
// whether something changed.
func (c *Config) Expire(now time.Time) bool {
	changed := false
	for i := range c.Devices {
		d := &c.Devices[i]
		if d.Paused && !d.PausedUntil.IsZero() && !now.Before(d.PausedUntil) {
			d.Paused, d.PausedUntil = false, time.Time{}
			changed = true
		}
		if !d.BonusUntil.IsZero() && !now.Before(d.BonusUntil) {
			d.BonusUntil = time.Time{}
			changed = true
		}
	}
	return changed
}

// Reasons a device has no Internet.
const (
	ReasonPaused   = "paused"
	ReasonSchedule = "schedule"
)

// Status is what a device may do now.
type Status struct {
	MAC     string    `json:"mac"`
	Blocked bool      `json:"blocked"`
	Reason  string    `json:"reason,omitempty"`
	Until   time.Time `json:"until,omitzero"`   // when the block ends (zero: until resumed)
	NextOff time.Time `json:"nextOff,omitzero"` // next time slot without Internet (within a week)
	Bonus   time.Time `json:"bonus,omitzero"`   // extra time running until then
}

// window returns the slot of r that contains now, if any, and its end.
func (r Rule) window(now time.Time) (bool, time.Time) {
	f, _ := parseClock(r.From)
	t, _ := parseClock(r.To)
	for _, back := range []int{0, -1} {
		day := time.Date(now.Year(), now.Month(), now.Day()+back, 0, 0, 0, 0, now.Location())
		if !slices.Contains(r.Days, int(day.Weekday())) {
			continue
		}
		start := time.Date(day.Year(), day.Month(), day.Day(), f/60, f%60, 0, 0, now.Location())
		endDay := day.Day()
		if t <= f {
			endDay++
		}
		end := time.Date(day.Year(), day.Month(), endDay, t/60, t%60, 0, 0, now.Location())
		if !now.Before(start) && now.Before(end) {
			return true, end
		}
	}
	return false, time.Time{}
}

// nextStart returns the next start of a slot of r strictly after now
// (within 8 days).
func (r Rule) nextStart(now time.Time) time.Time {
	f, _ := parseClock(r.From)
	for i := 0; i <= 8; i++ {
		day := time.Date(now.Year(), now.Month(), now.Day()+i, 0, 0, 0, 0, now.Location())
		if !slices.Contains(r.Days, int(day.Weekday())) {
			continue
		}
		start := time.Date(day.Year(), day.Month(), day.Day(), f/60, f%60, 0, 0, now.Location())
		if start.After(now) {
			return start
		}
	}
	return time.Time{}
}

// scheduleEnd returns whether a time slot is running and when the slots
// that follow each other end (21:00-23:59 then 00:00-07:00 ends at 07:00).
func (d Device) scheduleEnd(now time.Time) (bool, time.Time) {
	in, end := false, time.Time{}
	at := now
	for range 16 {
		found := false
		for _, r := range d.Rules {
			if ok, e := r.window(at); ok && e.After(end) {
				in, end, found = true, e, true
			}
		}
		if !found {
			break
		}
		at = end
	}
	return in, end
}

// State tells whether the device may use the Internet now.
func (d Device) State(now time.Time) Status {
	st := Status{MAC: d.MAC}
	bonus := !d.BonusUntil.IsZero() && now.Before(d.BonusUntil)
	if bonus {
		st.Bonus = d.BonusUntil
	}
	for _, r := range d.Rules {
		if n := r.nextStart(now); !n.IsZero() && (st.NextOff.IsZero() || n.Before(st.NextOff)) {
			st.NextOff = n
		}
	}
	if d.Paused && (d.PausedUntil.IsZero() || now.Before(d.PausedUntil)) {
		st.Blocked, st.Reason, st.Until = true, ReasonPaused, d.PausedUntil
		return st
	}
	if in, end := d.scheduleEnd(now); in && !bonus {
		st.Blocked, st.Reason, st.Until = true, ReasonSchedule, end
	}
	return st
}

// Ruleset is what the nftables table enforces.
type Ruleset struct {
	Blocked []string            // MACs without Internet
	Filter  map[string][]string // level → MACs whose DNS goes to its resolver
}

// Compute returns the ruleset of a configuration at a moment.
func Compute(c Config, now time.Time) Ruleset {
	rs := Ruleset{Filter: map[string][]string{}}
	if !c.Enabled {
		return rs
	}
	for _, d := range c.Devices {
		mac, err := NormMAC(d.MAC)
		if err != nil {
			continue
		}
		if d.State(now).Blocked {
			rs.Blocked = append(rs.Blocked, mac)
		}
		if _, ok := Resolvers[d.Filter]; ok {
			rs.Filter[d.Filter] = append(rs.Filter[d.Filter], mac)
		}
	}
	slices.Sort(rs.Blocked)
	for k := range rs.Filter {
		slices.Sort(rs.Filter[k])
	}
	return rs
}

// Empty reports whether the ruleset has nothing to enforce (no table).
func (rs Ruleset) Empty() bool {
	if len(rs.Blocked) > 0 {
		return false
	}
	for _, l := range rs.Filter {
		if len(l) > 0 {
			return false
		}
	}
	return true
}

// Table is the nftables table of the parental control.
const Table = "strata_parental"

// Render returns the nftables script of a ruleset ("" when it is empty:
// the table is then removed).
func Render(rs Ruleset) string {
	if rs.Empty() {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "table inet %s\ndelete table inet %s\ntable inet %s {\n", Table, Table, Table)
	set := func(name string, macs []string) {
		fmt.Fprintf(&b, "\tset %s {\n\t\ttype ether_addr\n", name)
		if len(macs) > 0 {
			fmt.Fprintf(&b, "\t\telements = { %s }\n", strings.Join(macs, ", "))
		}
		b.WriteString("\t}\n")
	}
	set("paused", rs.Blocked)
	levels := []string{FilterFamily, FilterStrict}
	var filtered []string
	for _, l := range levels {
		set("filter_"+l, rs.Filter[l])
		filtered = append(filtered, rs.Filter[l]...)
	}
	slices.Sort(filtered)
	set("filtered", slices.Compact(filtered))
	// Forward only: the traffic the NAS passes on for the devices. Before
	// the other forward chains (filter - 10), so a drop here is final.
	b.WriteString("\tchain forward {\n\t\ttype filter hook forward priority filter - 10; policy accept;\n")
	b.WriteString("\t\tether saddr @paused counter drop\n")
	// DNS over TLS / QUIC would go around the filter: refused, the device
	// falls back to plain DNS.
	b.WriteString("\t\tether saddr @filtered meta l4proto { tcp, udp } th dport 853 counter drop\n")
	b.WriteString("\t}\n")
	// Every DNS query of a filtered device, whatever server it asked, goes
	// to the resolver of its level.
	b.WriteString("\tchain dns {\n\t\ttype nat hook prerouting priority dstnat - 10; policy accept;\n")
	for _, l := range levels {
		if len(rs.Filter[l]) == 0 {
			continue
		}
		r := Resolvers[l]
		fmt.Fprintf(&b, "\t\tether saddr @filter_%s meta nfproto ipv4 meta l4proto { tcp, udp } th dport 53 counter dnat ip to %s\n", l, r.V4)
		fmt.Fprintf(&b, "\t\tether saddr @filter_%s meta nfproto ipv6 meta l4proto { tcp, udp } th dport 53 counter dnat ip6 to %s\n", l, r.V6)
	}
	b.WriteString("\t}\n}\n")
	return b.String()
}

// ErrUnsafe is returned for a script that could cut the NAS off.
var ErrUnsafe = errors.New("refused: the rules would touch the traffic of the NAS itself")

// Check refuses a script that is not limited to the parental control's own
// table, its forward chain and its DNS redirection: no input or output
// hook (the NAS itself must stay reachable), no other table, no flush of
// the whole ruleset.
func Check(script string) error {
	for _, l := range strings.Split(script, "\n") {
		l = strings.TrimSpace(l)
		switch {
		case l == "", l == "}", strings.HasPrefix(l, "set "), strings.HasPrefix(l, "type ether_addr"),
			strings.HasPrefix(l, "elements = {"), strings.HasPrefix(l, "ether saddr @"):
		case l == "table inet "+Table, l == "delete table inet "+Table, l == "table inet "+Table+" {":
		case l == "chain forward {", l == "chain dns {":
		case l == "type filter hook forward priority filter - 10; policy accept;",
			l == "type nat hook prerouting priority dstnat - 10; policy accept;":
		default:
			return fmt.Errorf("%w (%q)", ErrUnsafe, l)
		}
		if strings.HasPrefix(l, "ether saddr @") && !strings.HasSuffix(l, " drop") && !strings.Contains(l, " th dport 53 counter dnat ") {
			return fmt.Errorf("%w (%q)", ErrUnsafe, l)
		}
	}
	return nil
}

// Clone returns a deep copy of the configuration.
func (c Config) Clone() Config {
	out := Config{Enabled: c.Enabled, Devices: make([]Device, len(c.Devices))}
	for i, d := range c.Devices {
		d.Rules = append([]Rule{}, d.Rules...) // never null in JSON
		for j := range d.Rules {
			d.Rules[j].Days = append([]int{}, d.Rules[j].Days...)
		}
		out.Devices[i] = d
	}
	return out
}

// Targets returns the indexes of the devices named by a MAC address or a
// child's name.
func (c Config) Targets(mac, child string) []int {
	var out []int
	m, _ := NormMAC(mac)
	child = strings.TrimSpace(child)
	for i, d := range c.Devices {
		if (m != "" && d.MAC == m) || (child != "" && strings.EqualFold(d.Child, child)) {
			out = append(out, i)
		}
	}
	return out
}
