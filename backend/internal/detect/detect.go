// Package detect is the local person and vehicle detection of the
// surveillance (0.19.1): a small object detection model (YOLOX-S, 8-bit
// ONNX, 9 MB) run by ONNX Runtime on the processor, in a sandboxed,
// low-priority Python process, once per movement of a camera. It is
// installed from the interface (component "detect",
// packaging/scripts/install-detect.sh, model pinned by SHA-256). Nothing
// leaves the NAS and no face is recognized: it only labels the picture
// ("person", "car", "dog"…).
package detect

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"strataos/internal/sys"
)

//go:embed detect.py
var workerSource []byte

// ModelFile is the model, downloaded by install-detect.sh.
const ModelFile = "object_detection_yolox_2022nov_int8.onnx"

// Dirs: the model and the worker script (root-owned, readable by the
// sandbox user that runs the worker). Variables for tests.
var (
	ModelDir  = "/usr/local/lib/strata/detect/models"
	WorkerDir = "/usr/local/lib/strata/detect/worker"
	python    = "/usr/bin/python3"
	runtime   = "/usr/lib/python3/dist-packages/onnxruntime"
)

// Installed reports whether the runtime and the model are present.
func Installed() bool {
	if _, err := os.Stat(filepath.Join(ModelDir, ModelFile)); err != nil {
		return false
	}
	_, err := os.Stat(runtime)
	return err == nil
}

// ModelBytes is the size of the model on disk.
func ModelBytes() int64 {
	if fi, err := os.Stat(filepath.Join(ModelDir, ModelFile)); err == nil {
		return fi.Size()
	}
	return 0
}

// script writes the worker next to the model when it is missing or older
// than this version's.
func script() (string, error) {
	if err := os.MkdirAll(WorkerDir, 0o755); err != nil {
		return "", err
	}
	p := filepath.Join(WorkerDir, "detect.py")
	if b, err := os.ReadFile(p); err != nil || !bytes.Equal(b, workerSource) {
		if err := sys.WriteFileAtomic(p, workerSource, 0o644); err != nil {
			return "", err
		}
	}
	return p, nil
}

// Command builds the sandboxed command that labels one picture (given on
// its stdin): the built-in model, or else the strata-detect hook of the
// administrator (a program on the PATH, same protocol). nil: neither.
func Command(ctx context.Context) (*exec.Cmd, error) {
	var cmd *exec.Cmd
	switch {
	case Installed():
		p, err := script()
		if err != nil {
			return nil, err
		}
		// -I: isolated (no user site, no current folder in the path), -B: no .pyc.
		cmd = exec.CommandContext(ctx, "nice", "-n", "19", python, "-I", "-B", p, filepath.Join(ModelDir, ModelFile), "2")
		cmd.Dir = WorkerDir
	case sys.Has("strata-detect"):
		cmd = exec.CommandContext(ctx, "nice", "-n", "19", "strata-detect")
		cmd.Dir = "/"
	default:
		return nil, errors.New("no detection model is installed")
	}
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=/nonexistent", "LC_ALL=C.UTF-8", "OMP_NUM_THREADS=2", "OPENBLAS_NUM_THREADS=2"}
	cmd.SysProcAttr = sys.Sandboxed()
	return cmd, nil
}

// Labels runs the detection on a JPEG picture: the labels seen, the most
// likely first (none: only background).
func Labels(ctx context.Context, jpeg []byte) ([]string, error) {
	cmd, err := Command(ctx)
	if err != nil {
		return nil, err
	}
	cmd.Stdin = bytes.NewReader(jpeg)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			lines := strings.Split(msg, "\n")
			return nil, errors.New(lines[len(lines)-1])
		}
		return nil, err
	}
	var labels []string
	for _, l := range strings.Fields(string(out)) {
		labels = append(labels, strings.ToLower(l))
	}
	return labels, nil
}

// Vehicle reports whether a label is a vehicle.
func Vehicle(label string) bool {
	switch label {
	case "vehicle", "car", "truck", "bus", "motorcycle", "bicycle":
		return true
	}
	return false
}
