package docker

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"strataos/internal/sys"
)

// fakeCompose stands in for compose: it answers errs in turn (then nil) and
// records the commands. No docker runs.
func fakeCompose(t *testing.T, errs ...error) *[]string {
	t.Helper()
	var calls []string
	oldRun, oldWaits := runCompose, pullWaits
	runCompose = func(ctx context.Context, name string, out io.Writer, args ...string) (string, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		if len(errs) == 0 {
			return "", nil
		}
		e := errs[0]
		errs = errs[1:]
		return "", e
	}
	pullWaits = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
	t.Cleanup(func() { runCompose, pullWaits = oldRun, oldWaits })
	return &calls
}

func pullErr(stderr string) error { return &sys.CmdError{Cmd: "docker", Code: 1, Stderr: stderr} }

var (
	rateLimited = pullErr(" syncthing Pulling \n syncthing Error toomanyrequests: You have reached your unauthenticated pull rate limit.")
	timedOut    = pullErr(`Error response from daemon: Get "https://registry-1.docker.io/v2/": net/http: request canceled while waiting for connection (Client.Timeout exceeded while awaiting headers)`)
	reset       = pullErr("syncthing Pulling\nfailed to copy: httpReadSeeker: failed open: read tcp 10.0.2.15:41234->104.16.1.1:443: read: connection reset by peer (layer sha256:abc)")
	portInUse   = pullErr("Error response from daemon: driver failed programming external connectivity: Bind for 0.0.0.0:8384 failed: port is already allocated")
	noImage     = pullErr("syncthing Pulling\nError response from daemon: manifest for syncthing/syncthing:nope not found: manifest unknown")
)

func TestTransientPullError(t *testing.T) {
	for _, c := range []struct {
		err  error
		want bool
	}{
		{rateLimited, true}, {timedOut, true}, {reset, true},
		{pullErr("syncthing Pulling\nError: TLS handshake timeout"), true},
		{pullErr("Error response from daemon: Head \"https://registry-1.docker.io/v2/x/manifests/1\": 503 Service Unavailable"), true},
		{portInUse, false}, {noImage, false}, {nil, false},
		{errors.New("docker: timed out after 30m0s"), false}, // not a download
	} {
		if got := TransientPullError(c.err); got != c.want {
			t.Errorf("%v: %v, want %v", c.err, got, c.want)
		}
	}
}

func TestStackUpRetriesFailedDownloads(t *testing.T) {
	// Two passing failures, then the images come: up succeeds, the job says why it waited.
	calls := fakeCompose(t, rateLimited, reset)
	var out bytes.Buffer
	if err := StackAction(context.Background(), "syncthing", "up", &out); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 3 || (*calls)[2] != "syncthing up -d --remove-orphans" {
		t.Fatal(*calls)
	}
	if !strings.Contains(out.String(), "rate limit); trying again") || !strings.Contains(out.String(), "connection lost); trying again") {
		t.Fatal(out.String())
	}

	// Still failing after every try: a clear error, the last cause kept.
	calls = fakeCompose(t, timedOut, timedOut, timedOut, timedOut, timedOut)
	err := StackAction(context.Background(), "syncthing", "up", nil)
	if err == nil || len(*calls) != 4 || !strings.Contains(err.Error(), "the image download failed 4 times") || !strings.Contains(err.Error(), "Client.Timeout") {
		t.Fatal(len(*calls), err)
	}

	// A mistake in the stack is not tried again.
	for _, e := range []error{portInUse, noImage} {
		calls = fakeCompose(t, e)
		if err := StackAction(context.Background(), "syncthing", "up", nil); !errors.Is(err, e) || len(*calls) != 1 {
			t.Fatal(len(*calls), err)
		}
	}

	// update: the pull is tried again, then up runs once.
	calls = fakeCompose(t, timedOut)
	if err := StackAction(context.Background(), "syncthing", "update", nil); err != nil || strings.Join(*calls, ",") != "syncthing pull,syncthing pull,syncthing up -d --remove-orphans" {
		t.Fatal(*calls, err)
	}

	// Commands that download nothing run once.
	calls = fakeCompose(t, timedOut)
	if err := StackAction(context.Background(), "syncthing", "restart", nil); err == nil || len(*calls) != 1 {
		t.Fatal(*calls, err)
	}

	// A cancelled job stops waiting.
	calls = fakeCompose(t, rateLimited, rateLimited)
	pullWaits = []time.Duration{time.Hour}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(20 * time.Millisecond); cancel() }()
	if err := StackAction(ctx, "syncthing", "pull", nil); err == nil || len(*calls) != 1 {
		t.Fatal(*calls, err)
	}
}
