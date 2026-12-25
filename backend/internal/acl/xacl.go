package acl

// The binary form of a POSIX ACL, as the kernel stores it in the
// system.posix_acl_access and system.posix_acl_default extended attributes
// (ext4, Btrfs, XFS, and ZFS with acltype=posixacl): a little-endian u32
// version (2), then entries of {tag u16, perm u16, id u32}, sorted by tag
// then id. Working on this form directly (instead of spawning getfacl and
// setfacl for every file) keeps a recursive apply fast on large trees and
// lets it act on open descriptors only.

import (
	"encoding/binary"
	"errors"
	"sort"
)

// Extended attribute names of the access and default ACLs.
const (
	XattrAccess  = "system.posix_acl_access"
	XattrDefault = "system.posix_acl_default"
)

// Entry tags (linux/posix_acl.h).
const (
	TagUserObj  uint16 = 0x01
	TagUser     uint16 = 0x02
	TagGroupObj uint16 = 0x04
	TagGroup    uint16 = 0x08
	TagMask     uint16 = 0x10
	TagOther    uint16 = 0x20
)

// Permission bits of an entry.
const (
	PermR uint16 = 4
	PermW uint16 = 2
	PermX uint16 = 1
)

const (
	xattrVersion = 2
	undefinedID  = 0xFFFFFFFF
)

// XEntry is one entry of a binary ACL. ID is meaningful for TagUser and
// TagGroup only.
type XEntry struct {
	Tag  uint16
	Perm uint16
	ID   uint32
}

// XACL is a binary ACL.
type XACL []XEntry

// ErrBadXattr: the attribute value is not a POSIX ACL.
var ErrBadXattr = errors.New("not a POSIX ACL")

// DecodeXattr parses an attribute value.
func DecodeXattr(b []byte) (XACL, error) {
	if len(b) < 4 || (len(b)-4)%8 != 0 || binary.LittleEndian.Uint32(b) != xattrVersion {
		return nil, ErrBadXattr
	}
	out := make(XACL, 0, (len(b)-4)/8)
	for off := 4; off+8 <= len(b); off += 8 {
		e := XEntry{Tag: binary.LittleEndian.Uint16(b[off:]), Perm: binary.LittleEndian.Uint16(b[off+2:]) & 7, ID: binary.LittleEndian.Uint32(b[off+4:])}
		if e.Tag != TagUser && e.Tag != TagGroup {
			e.ID = undefinedID
		}
		out = append(out, e)
	}
	return out, nil
}

// Encode renders the attribute value (entries sorted as the kernel wants).
func (a XACL) Encode() []byte {
	s := a.sorted()
	b := make([]byte, 4+8*len(s))
	binary.LittleEndian.PutUint32(b, xattrVersion)
	for i, e := range s {
		off := 4 + 8*i
		id := e.ID
		if e.Tag != TagUser && e.Tag != TagGroup {
			id = undefinedID
		}
		binary.LittleEndian.PutUint16(b[off:], e.Tag)
		binary.LittleEndian.PutUint16(b[off+2:], e.Perm&7)
		binary.LittleEndian.PutUint32(b[off+4:], id)
	}
	return b
}

func (a XACL) sorted() XACL {
	s := append(XACL(nil), a...)
	sort.SliceStable(s, func(i, j int) bool {
		if s[i].Tag != s[j].Tag {
			return s[i].Tag < s[j].Tag
		}
		return s[i].ID < s[j].ID
	})
	return s
}

// FromMode is the ACL equivalent to permission bits (no extended entries).
func FromMode(mode uint32) XACL {
	return XACL{
		{Tag: TagUserObj, Perm: uint16(mode>>6) & 7, ID: undefinedID},
		{Tag: TagGroupObj, Perm: uint16(mode>>3) & 7, ID: undefinedID},
		{Tag: TagOther, Perm: uint16(mode) & 7, ID: undefinedID},
	}
}

func (a XACL) find(tag uint16, id uint32) int {
	for i, e := range a {
		if e.Tag == tag && (e.ID == id || (tag != TagUser && tag != TagGroup)) {
			return i
		}
	}
	return -1
}

// Get returns the permission of an entry.
func (a XACL) Get(tag uint16, id uint32) (uint16, bool) {
	if i := a.find(tag, id); i >= 0 {
		return a[i].Perm, true
	}
	return 0, false
}

// HasNamed reports whether the ACL names a user or a group.
func (a XACL) HasNamed() bool {
	for _, e := range a {
		if e.Tag == TagUser || e.Tag == TagGroup {
			return true
		}
	}
	return false
}

// Valid checks what the kernel checks: one of each base entry, no
// duplicate named entry, a mask when something is named.
func (a XACL) Valid() bool {
	var u, g, o, m int
	seen := map[[2]uint32]bool{}
	for _, e := range a {
		switch e.Tag {
		case TagUserObj:
			u++
		case TagGroupObj:
			g++
		case TagOther:
			o++
		case TagMask:
			m++
		case TagUser, TagGroup:
			k := [2]uint32{uint32(e.Tag), e.ID}
			if seen[k] {
				return false
			}
			seen[k] = true
		default:
			return false
		}
	}
	return u == 1 && g == 1 && o == 1 && m <= 1 && (m == 1 || !a.HasNamed())
}

// set puts (or replaces) an entry.
func (a XACL) set(e XEntry) XACL {
	if i := a.find(e.Tag, e.ID); i >= 0 {
		a[i].Perm = e.Perm
		return a
	}
	return append(a, e)
}

// recalcMask sets the mask to the union of the group class (named users,
// owning group, named groups), as setfacl does; an ACL naming nobody keeps
// no mask.
func (a XACL) recalcMask() XACL {
	if !a.HasNamed() {
		out := a[:0:0]
		for _, e := range a {
			if e.Tag != TagMask {
				out = append(out, e)
			}
		}
		return out
	}
	var m uint16
	for _, e := range a {
		if e.Tag == TagUser || e.Tag == TagGroupObj || e.Tag == TagGroup {
			m |= e.Perm
		}
	}
	return a.set(XEntry{Tag: TagMask, Perm: m, ID: undefinedID})
}

// fileBits adapts a folder's permission to a file, like setfacl's "X":
// execute stays only for a file that is already executable by someone.
func fileBits(p uint16, isFile, exec bool) uint16 {
	if isFile && !exec {
		return p &^ PermX
	}
	return p
}

// Merge adds the named entries of src (the folder whose rights are being
// applied) to dst (something inside it): a person or group named in src
// gets src's right, everyone else named in dst keeps theirs. The base
// entries of dst are untouched and the mask is recomputed. isFile/exec:
// dst is a file, executable by someone (keeps execute).
func Merge(dst, src XACL, isFile, exec bool) XACL {
	out := append(XACL(nil), dst...)
	changed := false
	for _, e := range src {
		if e.Tag != TagUser && e.Tag != TagGroup {
			continue
		}
		out = out.set(XEntry{Tag: e.Tag, ID: e.ID, Perm: fileBits(e.Perm, isFile, exec)})
		changed = true
	}
	if !changed {
		return out
	}
	return out.recalcMask()
}

// Overwrite makes dst exactly src, except the owner's own entry, which dst
// keeps (every file has its own owner). The mask comes from src (adapted
// to a file like the other entries).
func Overwrite(dst, src XACL, isFile, exec bool) XACL {
	owner, ok := dst.Get(TagUserObj, 0)
	out := make(XACL, 0, len(src))
	for _, e := range src {
		if e.Tag == TagUserObj {
			if ok {
				e.Perm = owner
			}
			out = append(out, e)
			continue
		}
		e.Perm = fileBits(e.Perm, isFile, exec)
		out = append(out, e)
	}
	if out.HasNamed() && out.find(TagMask, 0) < 0 {
		out = out.recalcMask()
	}
	return out
}

// MergeDefault merges the default ACL of the source folder into the
// default ACL of a folder inside it. With no default ACL yet, one is made
// from the folder's own base entries (as setfacl does).
func MergeDefault(dstDefault, dstAccess, srcDefault XACL) XACL {
	if !srcDefault.HasNamed() {
		return dstDefault
	}
	base := dstDefault
	if len(base) == 0 {
		for _, e := range dstAccess {
			switch e.Tag {
			case TagUserObj, TagOther:
				base = append(base, e)
			case TagGroupObj:
				// With a mask, the owning group's real right is the
				// group entry itself, not the mode's group bits.
				base = append(base, e)
			}
		}
	}
	return Merge(base, srcDefault, false, false)
}

// Decide is the right an account gets from an ACL by the POSIX rules, when
// the ACL decides it on its own: as the owner, or through an entry naming
// the account or one of its groups (limited by the mask). decided is false
// when the account only falls into the owning group or "other": those
// entries are not the permission screens' rights, so the share right
// stays what counts.
func Decide(a XACL, ownerUID, uid uint32, gids []uint32, ownerGID uint32) (perm uint16, decided bool) {
	mask := uint16(7)
	if p, ok := a.Get(TagMask, 0); ok {
		mask = p
	}
	if uid == ownerUID {
		p, _ := a.Get(TagUserObj, 0)
		return p, true
	}
	for _, e := range a {
		if e.Tag == TagUser && e.ID == uid {
			return e.Perm & mask, true
		}
	}
	in := func(g uint32) bool {
		for _, x := range gids {
			if x == g {
				return true
			}
		}
		return false
	}
	var groups uint16
	named := false
	for _, e := range a {
		if e.Tag == TagGroup && in(e.ID) {
			groups |= e.Perm
			named = true
		}
	}
	if !named {
		return 0, false
	}
	if in(ownerGID) {
		if p, ok := a.Get(TagGroupObj, 0); ok {
			groups |= p
		}
	}
	return groups & mask, true
}
