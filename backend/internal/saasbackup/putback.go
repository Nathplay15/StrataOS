package saasbackup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"strataos/internal/store"
)

// PutBackResult counts what was put back into an account.
type PutBackResult struct {
	Files    int      `json:"files"`
	Messages int      `json:"messages"`
	Skipped  int      `json:"skipped"`
	Errors   int      `json:"errors"`
	Folder   string   `json:"folder"`
	First    []string `json:"first,omitempty"`
}

func (r *PutBackResult) fail(format string, a ...any) {
	r.Errors++
	if len(r.First) < 10 {
		r.First = append(r.First, fmt.Sprintf(format, a...))
	}
}

// RestoredFolder is the folder created in the account for what is put back
// (nothing there is overwritten).
func RestoredFolder(now time.Time) string {
	return "Restored by StrataOS " + now.Format("2006-01-02 15h04")
}

// UserOfDir finds the user whose copy is in folder dir.
func (c *Conn) UserOfDir(dir string) (store.SaaSUser, bool) {
	if c.A.Mode != "org" {
		if UserDir(c.A.Email) == dir {
			return store.SaaSUser{ID: "me", Email: c.A.Email}, true
		}
		return store.SaaSUser{}, false
	}
	for _, u := range c.A.Users {
		if UserDir(u.Email) == dir {
			return u, true
		}
	}
	return store.SaaSUser{}, false
}

// ErrNoWriteBack: the account was connected read-only.
var ErrNoWriteBack = errors.New("this account was connected read-only: to put items back into it, connect it again with \"Allow putting files back into the account\" ticked")

// PutBack uploads items of a user's copy into the account: files into a
// new "Restored by StrataOS …" folder of the drive, messages (.eml) into
// the Gmail inbox. local is the folder holding the user's copy (the copy
// itself or a staged version); rels are paths inside it (files or folders).
func PutBack(ctx context.Context, c *Conn, u store.SaaSUser, local string, rels []string, p Progress) (PutBackResult, error) {
	res := PutBackResult{Folder: RestoredFolder(time.Now())}
	if !c.A.WriteBack {
		return res, ErrNoWriteBack
	}
	subject := ""
	if c.A.Provider == "google" && c.A.Mode == "org" {
		subject = u.Email
	}
	root, err := os.OpenRoot(local)
	if err != nil {
		return res, err
	}
	defer root.Close()
	// Every file below the chosen items.
	var files []string
	for _, rel := range rels {
		rel = path.Clean(strings.TrimPrefix(rel, "/"))
		if rel == "." || strings.HasPrefix(rel, "..") {
			continue
		}
		_ = fs.WalkDir(root.FS(), rel, func(p string, d fs.DirEntry, err error) error {
			if err == nil && d.Type().IsRegular() && !strings.HasPrefix(d.Name(), ".strata-") {
				files = append(files, p)
			}
			return nil
		})
	}
	gDirs := map[string]string{}
	var gDir func(dir string) (string, error)
	gDir = func(dir string) (string, error) {
		if id, ok := gDirs[dir]; ok {
			return id, nil
		}
		parent := ""
		name := res.Folder
		if dir != "." && dir != "" {
			var err error
			if parent, err = gDir(path.Dir(dir)); err != nil {
				return "", err
			}
			name = path.Base(dir)
		}
		id, err := c.gCreateFolder(ctx, subject, name, parent)
		if err != nil {
			return "", err
		}
		gDirs[dir] = id
		return id, nil
	}
	for i, f := range files {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		if p.Set != nil {
			p.Set(100 * float64(i) / float64(len(files)))
		}
		kind, rest, _ := strings.Cut(f, "/")
		err := func() error {
			fh, err := root.Open(f)
			if err != nil {
				return err
			}
			defer fh.Close()
			fi, err := fh.Stat()
			if err != nil {
				return err
			}
			switch {
			case kind == "Files" && c.A.Provider == "google":
				if !hasData(c.A.Data, Files) {
					return errSkip
				}
				dir, err := gDir(path.Dir(rest))
				if err != nil {
					return err
				}
				if err := c.gUpload(ctx, subject, path.Base(rest), dir, fh, fi.Size()); err != nil {
					return err
				}
				res.Files++
			case kind == "Files":
				if !hasData(c.A.Data, Files) {
					return errSkip
				}
				if err := c.msUpload(ctx, u, path.Join(res.Folder, rest), fh, fi.Size()); err != nil {
					return err
				}
				res.Files++
			case kind == "Mail" && strings.HasSuffix(f, ".eml") && c.A.Provider == "google":
				if fi.Size() > MaxImport {
					return fmt.Errorf("too large for Gmail")
				}
				raw, err := io.ReadAll(io.LimitReader(fh, MaxImport))
				if err != nil {
					return err
				}
				if err := c.gImport(ctx, subject, raw); err != nil {
					return err
				}
				res.Messages++
			default:
				return errSkip
			}
			return nil
		}()
		switch {
		case errors.Is(err, errSkip):
			res.Skipped++
		case errors.Is(err, ErrReconnect):
			return res, err
		case err != nil:
			if IsStatus(err, 403) {
				return res, fmt.Errorf("the account refused the upload: the app lacks the write permission (connect the account again with \"Allow putting files back\")")
			}
			res.fail("%s: %v", filepath.Base(f), err)
			if p.Log != nil {
				p.Log("%s: %v", f, err)
			}
		}
	}
	if p.Set != nil {
		p.Set(100)
	}
	return res, nil
}

var errSkip = errors.New("skipped")

func hasData(list []string, k string) bool {
	for _, x := range list {
		if x == k {
			return true
		}
	}
	return false
}
