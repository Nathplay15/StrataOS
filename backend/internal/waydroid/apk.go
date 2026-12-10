package waydroid

// APK files added from a NAS folder stay up to date: StrataOS remembers
// each one (its folder, package and version) and, every day, queues again
// a newer version of the same package put in that folder (Android itself
// refuses an update signed by someone else, and never downgrades).

import (
	"archive/zip"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

// APKInfo is what an APK says of itself (its AndroidManifest.xml).
type APKInfo struct {
	Package     string `json:"package"`
	VersionCode int64  `json:"versionCode"`
}

// ParseAPK reads the package name and version code of an APK.
func ParseAPK(path string) (APKInfo, error) {
	z, err := zip.OpenReader(path)
	if err != nil {
		return APKInfo{}, errors.New("not an APK file")
	}
	defer z.Close()
	for _, f := range z.File {
		if f.Name != "AndroidManifest.xml" || f.UncompressedSize64 > 8<<20 {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return APKInfo{}, err
		}
		b, err := io.ReadAll(io.LimitReader(rc, 8<<20))
		rc.Close()
		if err != nil {
			return APKInfo{}, err
		}
		return parseManifest(b)
	}
	return APKInfo{}, errors.New("the APK has no manifest")
}

var errManifest = errors.New("unreadable Android manifest")

// parseManifest reads the attributes package and versionCode of the first
// element (<manifest>) of a binary XML manifest.
func parseManifest(b []byte) (APKInfo, error) {
	u16 := func(o int) int { return int(binary.LittleEndian.Uint16(b[o:])) }
	u32 := func(o int) int { return int(binary.LittleEndian.Uint32(b[o:])) }
	if len(b) < 8 || u16(0) != 0x0003 {
		return APKInfo{}, errManifest
	}
	var pool []string
	for o := u16(2); o+8 <= len(b); {
		typ, hs, size := u16(o), u16(o+2), u32(o+4)
		if size < 8 || o+size > len(b) || hs > size {
			return APKInfo{}, errManifest
		}
		switch typ {
		case 0x0001: // string pool
			p, err := stringPool(b[o : o+size])
			if err != nil {
				return APKInfo{}, err
			}
			pool = p
		case 0x0102: // start element
			if hs < 16 || size < 36 {
				return APKInfo{}, errManifest
			}
			str := func(i int) string {
				if i >= 0 && i < len(pool) {
					return pool[i]
				}
				return ""
			}
			e := o + hs
			if str(u32(e+4)) != "manifest" {
				return APKInfo{}, errManifest
			}
			start, asz, n := u16(e+8), u16(e+10), u16(e+12)
			var info APKInfo
			for i := 0; i < n; i++ {
				a := e + start + i*asz
				if asz < 20 || a+20 > o+size {
					return APKInfo{}, errManifest
				}
				name, raw, dt, data := str(u32(a+4)), u32(a+8), b[a+15], uint32(u32(a+16))
				switch name {
				case "package":
					info.Package = str(raw)
					if dt == 0x03 {
						info.Package = str(int(data))
					}
				case "versionCode":
					if dt == 0x10 || dt == 0x11 {
						info.VersionCode = int64(data)
					} else if v, err := strconv.ParseInt(str(raw), 10, 64); err == nil {
						info.VersionCode = v
					}
				}
			}
			if !pkgRe.MatchString(info.Package) {
				return APKInfo{}, errManifest
			}
			return info, nil
		}
		o += size
	}
	return APKInfo{}, errManifest
}

func stringPool(c []byte) ([]string, error) {
	if len(c) < 28 {
		return nil, errManifest
	}
	count := int(binary.LittleEndian.Uint32(c[8:]))
	flags := binary.LittleEndian.Uint32(c[16:])
	start := int(binary.LittleEndian.Uint32(c[20:]))
	hs := int(binary.LittleEndian.Uint16(c[2:]))
	if count > 100000 || hs+4*count > len(c) || start > len(c) {
		return nil, errManifest
	}
	utf8 := flags&(1<<8) != 0
	out := make([]string, count)
	for i := range count {
		o := start + int(binary.LittleEndian.Uint32(c[hs+4*i:]))
		if o >= len(c) {
			return nil, errManifest
		}
		if utf8 {
			// UTF-16 length then UTF-8 length (1 or 2 bytes each).
			skip := func() int {
				if o >= len(c) {
					return 0
				}
				n := int(c[o])
				if n&0x80 != 0 && o+1 < len(c) {
					n = (n&0x7F)<<8 | int(c[o+1])
					o += 2
				} else {
					o++
				}
				return n
			}
			skip()
			n := skip()
			if o+n > len(c) {
				return nil, errManifest
			}
			out[i] = string(c[o : o+n])
			continue
		}
		if o+2 > len(c) {
			return nil, errManifest
		}
		n := int(binary.LittleEndian.Uint16(c[o:]))
		o += 2
		if n&0x8000 != 0 && o+2 <= len(c) {
			n = (n&0x7FFF)<<16 | int(binary.LittleEndian.Uint16(c[o:]))
			o += 2
		}
		if o+2*n > len(c) {
			return nil, errManifest
		}
		u := make([]uint16, n)
		for k := range n {
			u[k] = binary.LittleEndian.Uint16(c[o+2*k:])
		}
		out[i] = string(utf16.Decode(u))
	}
	return out, nil
}

// Source is an APK added from a NAS folder.
type Source struct {
	Path string `json:"path"`
	APKInfo
	Added time.Time `json:"added"`
}

func sourcesFile() string { return filepath.Join(DataDir, "apk-sources.json") }

// Sources lists the APKs added from NAS folders.
func Sources() []Source {
	var out []Source
	if b, err := os.ReadFile(sourcesFile()); err == nil {
		_ = json.Unmarshal(b, &out)
	}
	return out
}

func saveSources(ss []Source) error {
	b, err := json.Marshal(ss)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(DataDir, 0o755); err != nil {
		return err
	}
	tmp := sourcesFile() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, sourcesFile())
}

// Track remembers an APK queued from a NAS folder (one entry per package).
func Track(path string, info APKInfo) error {
	ss := Sources()
	for i := range ss {
		if ss[i].Package == info.Package {
			ss[i].Path, ss[i].APKInfo, ss[i].Added = path, info, time.Now().UTC().Truncate(time.Second)
			return saveSources(ss)
		}
	}
	return saveSources(append(ss, Source{Path: path, APKInfo: info, Added: time.Now().UTC().Truncate(time.Second)}))
}

// Queue copies an APK into the queue of apps installed at Android's next
// start.
func Queue(src string) error {
	if err := os.MkdirAll(QueueDir(), 0o700); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	fi, err := in.Stat()
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > 2<<30 {
		return errors.New("not an APK file")
	}
	dst := filepath.Join(QueueDir(), strconv.FormatInt(time.Now().UnixNano(), 36)+".apk")
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(dst)
	}
	return err
}

// QueueUpdates looks in the folder of each APK added from the NAS for a
// newer version of the same package and queues it; it returns how many.
func QueueUpdates() int {
	ss := Sources()
	n := 0
	for i := range ss {
		dir := filepath.Dir(ss[i].Path)
		ents, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		best, bestPath := ss[i].APKInfo, ""
		for _, e := range ents {
			if !e.Type().IsRegular() || !strings.HasSuffix(strings.ToLower(e.Name()), ".apk") {
				continue
			}
			p := filepath.Join(dir, e.Name())
			info, err := ParseAPK(p)
			if err != nil || info.Package != best.Package || info.VersionCode <= best.VersionCode {
				continue
			}
			best, bestPath = info, p
		}
		if bestPath == "" || Queue(bestPath) != nil {
			continue
		}
		ss[i].Path, ss[i].APKInfo = bestPath, best
		n++
	}
	if n > 0 {
		_ = saveSources(ss)
	}
	return n
}
