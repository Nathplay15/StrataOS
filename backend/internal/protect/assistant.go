package protect

// The 3-2-1 assistant: from where the NAS stands, the copy to add next, and
// the backup task that makes it with good defaults (versioned, encrypted
// before leaving the NAS, every night, a sensible retention).

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"strings"

	"strataos/internal/store"
)

// Where the assistant can put a copy.
const (
	TargetUSB   = "usb"   // a USB disk plugged into the NAS
	TargetVault = "vault" // the vault of another StrataOS NAS (a friend, the office)
	TargetCloud = "cloud" // S3-compatible storage (Backblaze B2, Wasabi, S3…)
)

// Suggestion is what the assistant proposes.
type Suggestion struct {
	// Need: what the next copy must bring: "offsite" (a copy away from the
	// NAS), "copy" (one more copy, any medium), "" (the rule is met).
	Need string `json:"need"`
	// Targets: where it can go, the recommended one first.
	Targets []string `json:"targets"`
	// Left: how many more copies are needed to reach 3-2-1 (at least 1
	// while it is not met).
	Left int `json:"left"`
}

// Suggest picks the copy to add next. An off-site copy first: it is the one
// that survives theft, fire and ransomware, and it also brings the second
// medium. Then one more copy, on a USB disk when one is plugged in (fast,
// cheap), else off-site again.
func Suggest(r Rule321, usbPlugged bool) Suggestion {
	s := Suggestion{Targets: []string{}}
	if r.OK {
		return s
	}
	left := 3 - r.Copies
	if r.Offsite < 1 && left < 1 {
		left = 1
	}
	if r.Media < 2 && left < 1 {
		left = 1
	}
	s.Left = left
	if r.Offsite < 1 {
		s.Need = "offsite"
		s.Targets = []string{TargetVault, TargetCloud}
		return s
	}
	s.Need = "copy"
	if usbPlugged {
		s.Targets = []string{TargetUSB, TargetVault, TargetCloud}
	} else {
		s.Targets = []string{TargetVault, TargetCloud, TargetUSB}
	}
	return s
}

// AssistantTask is the backup task the assistant creates for a target:
// restic (versioned, deduplicated, always encrypted), every night, 7 daily,
// 4 weekly and 12 monthly versions. dest is the folder (USB), the bucket
// path (cloud) or empty (vault); password the repository password.
func AssistantTask(target, name string, sources []string, dest, password string) (store.BackupTask, error) {
	t := store.BackupTask{
		Name: name, Kind: "restic", Sources: append([]string{}, sources...), Enabled: true, Password: password,
		KeepDaily: 7, KeepWeekly: 4, KeepMonthly: 12,
	}
	if len(t.Sources) == 0 {
		return t, fmt.Errorf("there is no shared folder to back up yet")
	}
	switch target {
	case TargetUSB:
		// Before the off-site copies of the night: the USB copy is quick.
		t.DestType, t.DestPath, t.Cron = "local", dest, "0 1 * * *"
	case TargetVault:
		t.DestType, t.Cron, t.Offsite = "strataos", "0 2 * * *", true
	case TargetCloud:
		if strings.TrimSpace(dest) == "" {
			return t, fmt.Errorf("the bucket name is required")
		}
		t.DestType, t.DestPath, t.Cron, t.Offsite = "s3", strings.Trim(strings.TrimSpace(dest), "/"), "0 3 * * *", true
	default:
		return t, fmt.Errorf("unknown destination %q", target)
	}
	return t, nil
}

// passAlphabet has no look-alike characters (0/O, 1/l/I): the password is
// meant to be written down on paper.
const passAlphabet = "23456789abcdefghjkmnpqrstuvwxyz"

// NewPassword makes a repository password that is easy to write down: six
// groups of five characters (about 148 bits).
func NewPassword() string {
	var b strings.Builder
	max := big.NewInt(int64(len(passAlphabet)))
	for i := 0; i < 30; i++ {
		if i > 0 && i%5 == 0 {
			b.WriteByte('-')
		}
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			panic(err) // the system has no randomness: nothing safe can be made
		}
		b.WriteByte(passAlphabet[n.Int64()])
	}
	return b.String()
}
