package vms

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"strataos/internal/sys"
)

// Progress reports the advance of a long operation (0-100) and log lines.
type Progress struct {
	Set func(float64)
	Log func(string, ...any)
}

func (p Progress) set(v float64) {
	if p.Set != nil {
		p.Set(v)
	}
}

func (p Progress) log(f string, a ...any) {
	if p.Log != nil {
		p.Log(f, a...)
	}
}

// scaled maps the 0-100 progress of one step into [from, to] of the whole.
func (p Progress) scaled(from, to float64) Progress {
	return Progress{Log: p.Log, Set: func(v float64) { p.set(from + (to-from)*v/100) }}
}

var qemuImgPct = regexp.MustCompile(`\((\d+(?:\.\d+)?)/100%\)`)

// pctWriter reads "(12.34/100%)" progress lines of qemu-img -p (split on \r).
type pctWriter struct {
	buf bytes.Buffer
	p   Progress
}

func (w *pctWriter) Write(b []byte) (int, error) {
	for _, c := range b {
		if c != '\r' && c != '\n' {
			w.buf.WriteByte(c)
			continue
		}
		l := w.buf.String()
		w.buf.Reset()
		if m := qemuImgPct.FindStringSubmatch(l); m != nil {
			v, _ := strconv.ParseFloat(m[1], 64)
			w.p.set(v)
		} else if strings.TrimSpace(l) != "" {
			w.p.log("%s", strings.TrimSpace(l))
		}
	}
	return len(b), nil
}

// imgFormats are the source formats qemu-img is asked to read (never guessed
// for raw files: a raw image could pretend to be a qcow2 with a backing file).
var imgFormats = map[string]bool{"qcow2": true, "raw": true, "vmdk": true, "vpc": true, "vhdx": true, "vdi": true, "qed": true}

// convertImage copies src (format srcFmt, "" = detected) into a new qcow2 dst,
// flattening any backing chain. shared reads an image open in a running VM.
func convertImage(ctx context.Context, src, srcFmt, dst string, shared bool, p Progress) error {
	args := []string{"convert", "-p", "-O", "qcow2"}
	if srcFmt != "" {
		if !imgFormats[srcFmt] {
			return fmt.Errorf("unsupported disk format %s", srcFmt)
		}
		args = append(args, "-f", srcFmt)
	}
	if shared {
		args = append(args, "-U")
	}
	args = append(args, "--", src, dst)
	p.log("qemu-img %s", strings.Join(args, " "))
	_, err := sys.RunOpts(ctx, sys.Opts{Timeout: 24 * time.Hour, Output: &pctWriter{p: p}}, "qemu-img", args...)
	if err != nil {
		_ = os.Remove(dst)
		return err
	}
	p.set(100)
	return nil
}

type imgInfo struct {
	Format      string `json:"format"`
	VirtualSize int64  `json:"virtual-size"`
	BackingFile string `json:"backing-filename"`
	FullBacking string `json:"full-backing-filename"`
}

func imageInfo(path string) (imgInfo, error) {
	var i imgInfo
	out, err := sys.Run("qemu-img", "info", "--force-share", "--output=json", "--", path)
	if err != nil {
		return i, err
	}
	err = json.Unmarshal([]byte(out), &i)
	return i, err
}

// standalone refuses a downloaded image that names other files: a qcow2
// backing file or external data file would be opened by qemu-img and QEMU
// on the host (a /dev/sda backing file hands the host disk to the VM).
// The format is given, never guessed.
func standalone(path, format string) error {
	out, err := sys.Run("qemu-img", "info", "-f", format, "--output=json", "--", path)
	if err != nil {
		return err
	}
	return standaloneInfo(filepath.Base(path), out)
}

func standaloneInfo(name, out string) error {
	var i struct {
		Backing  string `json:"backing-filename"`
		Specific struct {
			Data struct {
				DataFile string `json:"data-file"`
			} `json:"data"`
		} `json:"format-specific"`
	}
	if err := json.Unmarshal([]byte(out), &i); err != nil {
		return fmt.Errorf("%s: unreadable image information", name)
	}
	if i.Backing != "" {
		return fmt.Errorf("%s depends on another file (%s): refused", name, i.Backing)
	}
	if i.Specific.Data.DataFile != "" {
		return fmt.Errorf("%s keeps its data in another file (%s): refused", name, i.Specific.Data.DataFile)
	}
	return nil
}

// linkImage creates a thin qcow2 overlay of [src] (format [format], "" = the
// one qemu-img reads): a linked clone reads the source disk and only stores
// its own changes. The source must be kept (its deletion is refused while a
// clone reads it).
func linkImage(src, format, dst string) error {
	if format == "" {
		info, err := imageInfo(src)
		if err != nil {
			return err
		}
		format = info.Format
	}
	if !imgFormats[format] {
		return fmt.Errorf("unsupported disk format %s", format)
	}
	_, err := sys.Run("qemu-img", "create", "-f", "qcow2", "-b", src, "-F", format, "--", dst)
	return err
}

// resizeImage grows a disk image to gb GiB (never shrinks).
func resizeImage(path string, gb int) error {
	info, err := imageInfo(path)
	if err != nil {
		return err
	}
	want := int64(gb) << 30
	if gb <= 0 || want <= info.VirtualSize {
		return nil
	}
	_, err = sys.Run("qemu-img", "resize", "-f", "qcow2", "--", path, strconv.FormatInt(want, 10))
	return err
}

// randomMAC returns a locally administered address in QEMU's 52:54:00 range.
func randomMAC() string {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	return fmt.Sprintf("52:54:00:%02x:%02x:%02x", b[0], b[1], b[2])
}

// copyFile copies a regular file (NVRAM, small files).
func copyFile(src, dst string, perm os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// defineXML defines a domain from an XML document.
func defineXML(doc string) error { return virshXML("define", doc) }

// createXML starts a domain from an XML document. On an already defined
// domain it runs with that one-time configuration and leaves the persistent
// XML untouched (the install step of a new VM, see defineAndStart).
func createXML(doc string) error { return virshXML("create", doc) }

func virshXML(verb, doc string) error {
	f, err := os.CreateTemp("", "strata-vm-*.xml")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.WriteString(doc); err != nil {
		f.Close()
		return err
	}
	f.Close()
	_, err = virsh(verb, f.Name())
	return err
}

// downloads holds one lock per file being downloaded: two jobs fetching the
// same ISO or image would otherwise write the same .part file at once. The
// second waits, then finds the file the first one completed.
var downloads = struct {
	sync.Mutex
	m map[string]chan struct{}
}{m: map[string]chan struct{}{}}

// lockDownload takes the lock of a target file (waiting for another job that
// holds it, or until ctx ends) and returns its release.
func lockDownload(ctx context.Context, path string) (func(), error) {
	for {
		downloads.Lock()
		ch, busy := downloads.m[path]
		if !busy {
			ch = make(chan struct{})
			downloads.m[path] = ch
			downloads.Unlock()
			return func() {
				downloads.Lock()
				delete(downloads.m, path)
				downloads.Unlock()
				close(ch)
			}, nil
		}
		downloads.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}
