package waydroid

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"unicode/utf16"
)

// axml builds a binary Android manifest: <manifest package=… versionCode=…>
// with a UTF-16 string pool, as aapt2 writes it.
func axml(pkg string, version uint32) []byte {
	strs := []string{"versionCode", "package", "manifest", pkg, "android"}
	var data bytes.Buffer
	var offs []uint32
	for _, s := range strs {
		offs = append(offs, uint32(data.Len()))
		u := utf16.Encode([]rune(s))
		binary.Write(&data, binary.LittleEndian, uint16(len(u)))
		binary.Write(&data, binary.LittleEndian, u)
		data.Write([]byte{0, 0})
	}
	for data.Len()%4 != 0 {
		data.WriteByte(0)
	}
	hs := 28
	start := hs + 4*len(strs)
	var pool bytes.Buffer
	binary.Write(&pool, binary.LittleEndian, []uint16{0x0001, uint16(hs)})
	binary.Write(&pool, binary.LittleEndian, []uint32{uint32(start + data.Len()), uint32(len(strs)), 0, 0, uint32(start), 0})
	binary.Write(&pool, binary.LittleEndian, offs)
	pool.Write(data.Bytes())
	// Start element: header 16, then ns, name, attrStart 20, attrSize 20,
	// count 2, id/class/style.
	var el bytes.Buffer
	attrs := 2
	binary.Write(&el, binary.LittleEndian, []uint16{0x0102, 16})
	binary.Write(&el, binary.LittleEndian, uint32(16+20+20*attrs))
	binary.Write(&el, binary.LittleEndian, []uint32{1, 0xFFFFFFFF})
	binary.Write(&el, binary.LittleEndian, []uint32{0xFFFFFFFF, 2})
	binary.Write(&el, binary.LittleEndian, []uint16{20, 20, uint16(attrs), 0, 0, 0})
	// versionCode: int (0x10); package: string (0x03).
	binary.Write(&el, binary.LittleEndian, []uint32{4, 0, 0xFFFFFFFF})
	binary.Write(&el, binary.LittleEndian, []uint16{8})
	el.Write([]byte{0, 0x10})
	binary.Write(&el, binary.LittleEndian, version)
	binary.Write(&el, binary.LittleEndian, []uint32{0xFFFFFFFF, 1, 3})
	binary.Write(&el, binary.LittleEndian, []uint16{8})
	el.Write([]byte{0, 0x03})
	binary.Write(&el, binary.LittleEndian, uint32(3))
	var out bytes.Buffer
	binary.Write(&out, binary.LittleEndian, []uint16{0x0003, 8})
	binary.Write(&out, binary.LittleEndian, uint32(8+pool.Len()+el.Len()))
	out.Write(pool.Bytes())
	out.Write(el.Bytes())
	return out.Bytes()
}

func writeAPK(t *testing.T, path, pkg string, version uint32) {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	w, _ := z.Create("AndroidManifest.xml")
	w.Write(axml(pkg, version))
	w, _ = z.Create("classes.dex")
	w.Write([]byte("dex\n035"))
	z.Close()
	if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestParseAPK(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "app.apk")
	writeAPK(t, p, "org.example.player", 1042)
	info, err := ParseAPK(p)
	if err != nil || info.Package != "org.example.player" || info.VersionCode != 1042 {
		t.Fatalf("%+v %v", info, err)
	}
	os.WriteFile(filepath.Join(dir, "bad.apk"), []byte("PK\x03\x04 nope"), 0o644)
	if _, err := ParseAPK(filepath.Join(dir, "bad.apk")); err == nil {
		t.Error("broken APK read")
	}
	if _, err := parseManifest([]byte{3, 0, 8, 0, 0xFF, 0xFF, 0xFF, 0x7F}); err == nil {
		t.Error("broken manifest read")
	}
}

func TestQueueUpdates(t *testing.T) {
	old := DataDir
	DataDir = t.TempDir()
	defer func() { DataDir = old }()
	nas := t.TempDir()
	v1 := filepath.Join(nas, "player-1.0.apk")
	writeAPK(t, v1, "org.example.player", 10)
	writeAPK(t, filepath.Join(nas, "other.apk"), "org.example.other", 99)
	if err := Queue(v1); err != nil {
		t.Fatal(err)
	}
	info, _ := ParseAPK(v1)
	if err := Track(v1, info); err != nil {
		t.Fatal(err)
	}
	queued := func() int { e, _ := os.ReadDir(QueueDir()); return len(e) }
	if queued() != 1 {
		t.Fatal("not queued")
	}
	// Nothing newer: nothing queued (another package is never taken).
	if n := QueueUpdates(); n != 0 || queued() != 1 {
		t.Fatalf("no update: %d", n)
	}
	// An older one is ignored, a newer one queued once.
	writeAPK(t, filepath.Join(nas, "player-0.9.apk"), "org.example.player", 9)
	writeAPK(t, filepath.Join(nas, "player-1.1.apk"), "org.example.player", 11)
	if n := QueueUpdates(); n != 1 || queued() != 2 {
		t.Fatalf("update: %d queued %d", n, queued())
	}
	if ss := Sources(); len(ss) != 1 || ss[0].VersionCode != 11 || filepath.Base(ss[0].Path) != "player-1.1.apk" {
		t.Errorf("sources %+v", ss)
	}
	if n := QueueUpdates(); n != 0 {
		t.Error("queued twice")
	}
	// The same APK added again: still one entry.
	_ = Track(v1, info)
	if len(Sources()) != 1 {
		t.Error("one entry per package")
	}
	if len(FDroidAutoUpdateArgs()) != 6 || FDroidAutoUpdateArgs()[2] != "--" {
		t.Error("F-Droid command")
	}
}
