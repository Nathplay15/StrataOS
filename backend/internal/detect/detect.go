// Package detect is the local person and vehicle detection of the
// surveillance (0.19.1): a small object detection model (YOLOX-S, 8-bit
// ONNX, 9 MB) run by ONNX Runtime on the processor, in a sandboxed,
// low-priority Python process, once per movement of a camera. It is
// installed from the interface (component "detect",
// packaging/scripts/install-detect.sh, model pinned by SHA-256). Nothing
// leaves the NAS: it labels the picture ("person", "car", "dog"…) and gives
// where each object is (0.21, for the alert zones).
//
// Face recognition (0.21) is a separate, opt-in component ("faces",
// packaging/scripts/install-faces.sh: YuNet and SFace, pinned by SHA-256):
// only when asked, the worker also gives the faces of the people it found,
// as embeddings compared on the NAS with the people the user named
// (internal/camfaces).
package detect

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"time"

	"strataos/internal/sys"
)

//go:embed detect.py
var workerSource []byte

// ModelFile is the model, downloaded by install-detect.sh.
const ModelFile = "object_detection_yolox_2022nov_int8.onnx"

// FaceModels are the face models, downloaded by install-faces.sh.
var FaceModels = []string{"face_detection_yunet_2023mar.onnx", "face_recognition_sface_2021dec.onnx"}

// FaceDim is the size of a face embedding.
const FaceDim = 128

// Dirs: the models and the worker script (root-owned, readable by the
// sandbox user that runs the worker). Variables for tests.
var (
	ModelDir  = "/usr/local/lib/strata/detect/models"
	FaceDir   = "/usr/local/lib/strata/detect/faces"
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

// FacesInstalled reports whether the face models are there too (they need
// the built-in detection: the faces are looked for in the people it finds).
func FacesInstalled() bool {
	if !Installed() {
		return false
	}
	for _, f := range FaceModels {
		if _, err := os.Stat(filepath.Join(FaceDir, f)); err != nil {
			return false
		}
	}
	return true
}

// ModelBytes is the size of the model on disk.
func ModelBytes() int64 {
	if fi, err := os.Stat(filepath.Join(ModelDir, ModelFile)); err == nil {
		return fi.Size()
	}
	return 0
}

// FaceModelBytes is the size of the face models on disk.
func FaceModelBytes() int64 {
	var n int64
	for _, f := range FaceModels {
		if fi, err := os.Stat(filepath.Join(FaceDir, f)); err == nil {
			n += fi.Size()
		}
	}
	return n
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

// Options of one detection.
type Options struct {
	// Faces also asks for the faces of the people found (built-in model
	// with the face models only).
	Faces bool
	// Threads given to the model (0: Threads(false)).
	Threads int
}

// Threads is the number of processor threads a detection may use: one on a
// small NAS (up to 2 cores) or in the light mode, two otherwise.
func Threads(light bool) int {
	if light || goruntime.NumCPU() <= 2 {
		return 1
	}
	return 2
}

// Command builds the sandboxed command that labels one picture (given on
// its stdin): the built-in model, or else the strata-detect hook of the
// administrator (a program on the PATH, same protocol). nil: neither.
func Command(ctx context.Context, opt Options) (*exec.Cmd, error) {
	threads := opt.Threads
	if threads <= 0 {
		threads = Threads(false)
	}
	var cmd *exec.Cmd
	switch {
	case Installed():
		p, err := script()
		if err != nil {
			return nil, err
		}
		args := []string{"-n", "19", python, "-I", "-B", p, filepath.Join(ModelDir, ModelFile), strconv.Itoa(threads)}
		if opt.Faces && FacesInstalled() {
			args = append(args, FaceDir)
		}
		// -I: isolated (no user site, no current folder in the path), -B: no .pyc.
		cmd = exec.CommandContext(ctx, "nice", args...)
		cmd.Dir = WorkerDir
	case sys.Has("strata-detect"):
		cmd = exec.CommandContext(ctx, "nice", "-n", "19", "strata-detect")
		cmd.Dir = "/"
	default:
		return nil, errors.New("no detection model is installed")
	}
	n := strconv.Itoa(threads)
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=/nonexistent", "LC_ALL=C.UTF-8", "OMP_NUM_THREADS=" + n, "OPENBLAS_NUM_THREADS=" + n}
	cmd.SysProcAttr = sys.Sandboxed()
	cmd.WaitDelay = 2 * time.Second
	return cmd, nil
}

// Box is a rectangle of the picture, in fractions of its size.
type Box struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// Object is one thing seen in the picture. Box is nil when the detector
// gave no position (a strata-detect hook printing labels only).
type Object struct {
	Label string  `json:"label"`
	Score float64 `json:"score,omitempty"`
	Box   *Box    `json:"box,omitempty"`
}

// Face is one face found on a person: where, and its embedding (int8,
// L2-normalized x 127).
type Face struct {
	Box   Box     `json:"box"`
	Score float64 `json:"score"`
	Emb   []int8  `json:"-"`
}

// Result is what the detection saw, the most likely object first.
type Result struct {
	Objects []Object `json:"objects"`
	Faces   []Face   `json:"faces"`
}

// Labels are the labels seen, each once, the most likely first.
func (r Result) Labels() []string {
	var out []string
	seen := map[string]bool{}
	for _, o := range r.Objects {
		if !seen[o.Label] {
			seen[o.Label] = true
			out = append(out, o.Label)
		}
	}
	return out
}

// Parse reads the output of the worker (or of a hook): one object per line,
// "label [score x y w h]", and "face score x y w h <base64>" lines.
func Parse(out string) Result {
	var r Result
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		label := strings.ToLower(f[0])
		nums := make([]float64, 0, 5)
		for _, s := range f[1:min(len(f), 6)] {
			v, err := strconv.ParseFloat(s, 64)
			if err != nil || v < 0 || v > 1 {
				break
			}
			nums = append(nums, v)
		}
		if label == "face" {
			if len(f) != 7 || len(nums) != 5 {
				continue
			}
			raw, err := base64.StdEncoding.DecodeString(f[6])
			if err != nil || len(raw) != FaceDim {
				continue
			}
			emb := make([]int8, FaceDim)
			for i, b := range raw {
				emb[i] = int8(b)
			}
			r.Faces = append(r.Faces, Face{Box: Box{nums[1], nums[2], nums[3], nums[4]}, Score: nums[0], Emb: emb})
			continue
		}
		if len(label) > 32 || strings.ContainsFunc(label, func(c rune) bool { return c < 'a' || c > 'z' }) {
			continue // not a label (a word of a message, a number)
		}
		o := Object{Label: label}
		if len(nums) == 5 {
			o.Score = nums[0]
			o.Box = &Box{nums[1], nums[2], nums[3], nums[4]}
		}
		r.Objects = append(r.Objects, o)
	}
	return r
}

// Run runs the detection on a JPEG picture.
func Run(ctx context.Context, jpeg []byte, opt Options) (Result, error) {
	cmd, err := Command(ctx, opt)
	if err != nil {
		return Result{}, err
	}
	cmd.Stdin = bytes.NewReader(jpeg)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			lines := strings.Split(msg, "\n")
			return Result{}, errors.New(lines[len(lines)-1])
		}
		return Result{}, err
	}
	return Parse(string(out)), nil
}

// Labels runs the detection on a JPEG picture: the labels seen, the most
// likely first (none: only background).
func Labels(ctx context.Context, jpeg []byte) ([]string, error) {
	r, err := Run(ctx, jpeg, Options{})
	if err != nil {
		return nil, err
	}
	return r.Labels(), nil
}

// Vehicle reports whether a label is a vehicle.
func Vehicle(label string) bool {
	switch label {
	case "vehicle", "car", "truck", "bus", "motorcycle", "bicycle":
		return true
	}
	return false
}

// Animal reports whether a label is an animal.
func Animal(label string) bool {
	switch label {
	case "animal", "dog", "cat", "horse":
		return true
	}
	return false
}

// Kind is the family of a label: person, vehicle, animal or "" (other).
func Kind(label string) string {
	switch {
	case label == "person":
		return "person"
	case Vehicle(label):
		return "vehicle"
	case Animal(label):
		return "animal"
	}
	return ""
}
