// Package rescue makes the rescue USB stick of the NAS: the StrataOS
// installer of the running version (the ISO published with the release),
// whose "Restore a StrataOS system backup" entry puts the system disk back
// from a system backup found on the data disks, offline.
//
// The ISO is fetched once from the release, checked against SHA256SUMS
// signed by the StrataOS archive key (the key the packages already trust),
// kept in the cache, then written to a USB disk and read back to prove the
// stick holds exactly the image.
package rescue

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"strataos/internal/release"
	"strataos/internal/sys"
	"strataos/internal/tvapps"
)

// FlushBuffers drops the cached blocks of a disk, so that the check reads
// the stick itself, not the memory of what was written.
var FlushBuffers = func(device string) { _, _ = sys.Run("blockdev", "--flushbufs", device) }

// ReleaseBase is where the release files are published.
var ReleaseBase = "https://github.com/Nathplay15/StrataOS/releases/download"

// CacheDir keeps the checked image (root only).
var CacheDir = "/var/cache/strata/rescue"

// Keyring is the StrataOS archive key installed by the package.
var Keyring = tvapps.Keyring

// ISOName is the installer image of a version and architecture.
func ISOName(version, arch string) string {
	return fmt.Sprintf("strataos-%s-%s.iso", release.FileVersion(version), arch)
}

// ISOURL is where a browser downloads the installer image.
func ISOURL(version, arch string) string {
	return ReleaseBase + "/" + release.Tag(version) + "/" + ISOName(version, arch)
}

// Supported tells whether a rescue stick exists for this machine: the
// installer images are made for amd64 and arm64 (UEFI); a Raspberry Pi
// boots its own SD card image, without the restore entry.
func Supported(arch string, raspberryPi bool) bool {
	return (arch == "amd64" || arch == "arm64") && !raspberryPi
}

// SumOf finds the checksum of name in a SHA256SUMS file.
func SumOf(sums []byte, name string) (string, error) {
	sc := bufio.NewScanner(bytes.NewReader(sums))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name && len(f[0]) == 64 {
			if _, err := hex.DecodeString(f[0]); err == nil {
				return strings.ToLower(f[0]), nil
			}
		}
	}
	return "", fmt.Errorf("%s is not listed in the checksums of the release", name)
}

// Cached is the checked image already in the cache, if any: its path and
// size. The checksum written next to it was verified when it was fetched.
func Cached(version, arch string) (string, int64, bool) {
	p := filepath.Join(CacheDir, ISOName(version, arch))
	fi, err := os.Stat(p)
	if err != nil || !fi.Mode().IsRegular() {
		return "", 0, false
	}
	if _, err := os.Stat(p + ".sha256"); err != nil {
		return "", 0, false
	}
	return p, fi.Size(), true
}

func get(ctx context.Context, c *http.Client, url string, max int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", url, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, max))
}

// hashFile is the SHA-256 of the first n bytes of a file (n < 0: all).
func hashFile(ctx context.Context, p string, n int64, progress func(done int64)) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	var r io.Reader = f
	if n >= 0 {
		r = io.LimitReader(f, n)
	}
	h := sha256.New()
	if _, err := copyCtx(ctx, h, r, progress); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// copyCtx copies with progress, stopping when ctx ends.
func copyCtx(ctx context.Context, w io.Writer, r io.Reader, progress func(done int64)) (int64, error) {
	buf := make([]byte, 4<<20)
	var done int64
	for {
		if err := ctx.Err(); err != nil {
			return done, err
		}
		n, err := r.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return done, werr
			}
			done += int64(n)
			if progress != nil {
				progress(done)
			}
		}
		if err == io.EOF {
			return done, nil
		}
		if err != nil {
			return done, err
		}
	}
}

// Fetch returns the checked installer image of version, from the cache or
// downloaded from the release (SHA256SUMS signed by the archive key).
func Fetch(ctx context.Context, version, arch string, logf func(string, ...any), progress func(done, total int64)) (string, error) {
	name := ISOName(version, arch)
	p := filepath.Join(CacheDir, name)
	if cp, _, ok := Cached(version, arch); ok {
		want, _ := os.ReadFile(cp + ".sha256")
		logf("Checking the image already downloaded (%s)", name)
		got, err := hashFile(ctx, cp, -1, nil)
		if err == nil && got == strings.TrimSpace(string(want)) {
			return cp, nil
		}
		logf("The image in the cache is damaged: downloaded again")
		_ = os.Remove(cp)
		_ = os.Remove(cp + ".sha256")
	}
	if err := os.MkdirAll(CacheDir, 0o700); err != nil {
		return "", err
	}
	c := &http.Client{Timeout: 2 * time.Hour}
	base := ReleaseBase + "/" + release.Tag(version) + "/"
	logf("Checksums of the release: %sSHA256SUMS", base)
	sums, err := get(ctx, c, base+"SHA256SUMS", 1<<20)
	if err != nil {
		return "", fmt.Errorf("the release %s cannot be reached: %v", release.Tag(version), err)
	}
	sig, err := get(ctx, c, base+"SHA256SUMS.asc", 1<<20)
	if err != nil {
		return "", fmt.Errorf("the signature of the checksums cannot be read: %v", err)
	}
	kb, err := os.ReadFile(Keyring)
	if err != nil {
		return "", fmt.Errorf("the StrataOS archive key is missing (%s)", Keyring)
	}
	keys, err := tvapps.ReadKeyring(kb)
	if err != nil {
		return "", err
	}
	if _, err := tvapps.Verify(sig, sums, keys); err != nil {
		return "", errors.New("the checksums of the release are not signed by the StrataOS key: the image is not used")
	}
	want, err := SumOf(sums, name)
	if err != nil {
		return "", err
	}
	logf("Downloading %s", base+name)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+name, nil)
	if err != nil {
		return "", err
	}
	resp, err := c.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s: %s", name, resp.Status)
	}
	part := p + ".part"
	f, err := os.OpenFile(part, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	total := resp.ContentLength
	_, err = copyCtx(ctx, io.MultiWriter(f, h), io.LimitReader(resp.Body, 8<<30), func(d int64) {
		if progress != nil {
			progress(d, total)
		}
	})
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && hex.EncodeToString(h.Sum(nil)) != want {
		err = errors.New("the downloaded image does not match the signed checksum")
	}
	if err != nil {
		_ = os.Remove(part)
		return "", err
	}
	if err := os.WriteFile(p+".sha256", []byte(want+"\n"), 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(part, p); err != nil {
		return "", err
	}
	logf("Image checked: SHA-256 %s", want)
	return p, nil
}

// Write copies the image to a whole disk, then reads it back and compares.
func Write(ctx context.Context, iso, device string, logf func(string, ...any), progress func(done, total int64)) error {
	in, err := os.Open(iso)
	if err != nil {
		return err
	}
	defer in.Close()
	fi, err := in.Stat()
	if err != nil {
		return err
	}
	size := fi.Size()
	want, err := hashFile(ctx, iso, -1, nil)
	if err != nil {
		return err
	}
	out, err := os.OpenFile(device, os.O_WRONLY|os.O_EXCL, 0)
	if err != nil {
		return fmt.Errorf("the USB disk cannot be opened (still in use?): %v", err)
	}
	logf("Writing %s to %s", filepath.Base(iso), device)
	_, err = copyCtx(ctx, out, in, func(d int64) {
		if progress != nil {
			progress(d, 2*size)
		}
	})
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	FlushBuffers(device)
	logf("Reading the stick back to check it")
	got, err := hashFile(ctx, device, size, func(d int64) {
		if progress != nil {
			progress(size+d, 2*size)
		}
	})
	if err != nil {
		return err
	}
	if got != want {
		return errors.New("the stick does not read back like the image: it may be faulty, try another one")
	}
	logf("Rescue stick ready and checked")
	return nil
}
