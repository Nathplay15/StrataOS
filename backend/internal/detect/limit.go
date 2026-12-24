package detect

import (
	"context"
	"os"
	goruntime "runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// CPU limits (0.21): a small NAS stays usable while the cameras are
// watched. One detection runs at a time; when the processor is already
// busy (load average per core above the limit) or a detection waits too
// long for its turn, the picture is not analyzed and the event stays a
// plain movement.

// ErrBusy: the NAS was too busy to analyze the picture.
var ErrBusy = busyError{}

type busyError struct{}

func (busyError) Error() string { return "the NAS is too busy to analyze the picture" }

var (
	slot     = make(chan struct{}, 1)
	gapMu    sync.Mutex
	lastDone time.Time
	// loadPerCPU reads the 1-minute load average divided by the cores (a variable for tests).
	loadPerCPU = func() float64 {
		b, err := os.ReadFile("/proc/loadavg")
		if err != nil {
			return 0
		}
		f := strings.Fields(string(b))
		if len(f) == 0 {
			return 0
		}
		v, _ := strconv.ParseFloat(f[0], 64)
		return v / float64(max(1, goruntime.NumCPU()))
	}
)

// Limits of the light and normal modes.
const (
	LightMaxLoad  = 1.0 // light: skip when every core is already busy
	NormalMaxLoad = 2.5 // normal: only when the NAS is overloaded
	LightGap      = 10 * time.Second
	waitTurn      = 20 * time.Second
)

// Limited runs fn when the NAS can afford a detection: one at a time, not
// above the load limit, and in the light mode at most one every LightGap.
// ErrBusy when it could not.
func Limited(ctx context.Context, light bool, fn func(threads int) error) error {
	maxLoad := NormalMaxLoad
	if light {
		maxLoad = LightMaxLoad
	}
	if loadPerCPU() > maxLoad {
		return ErrBusy
	}
	wait, cancel := context.WithTimeout(ctx, waitTurn)
	defer cancel()
	select {
	case slot <- struct{}{}:
	case <-wait.Done():
		return ErrBusy
	}
	defer func() { <-slot }()
	if light {
		gapMu.Lock()
		since := time.Since(lastDone)
		gapMu.Unlock()
		if since < LightGap {
			select {
			case <-time.After(LightGap - since):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	err := fn(Threads(light))
	gapMu.Lock()
	lastDone = time.Now()
	gapMu.Unlock()
	return err
}
