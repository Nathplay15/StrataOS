package detect

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// fake points the package at a temporary model and a fake Python that
// prints what the real worker would, and reads the picture from stdin.
func fake(t *testing.T, out string) string {
	t.Helper()
	dir := t.TempDir()
	oldM, oldW, oldP, oldR := ModelDir, WorkerDir, python, runtime
	t.Cleanup(func() { ModelDir, WorkerDir, python, runtime = oldM, oldW, oldP, oldR })
	ModelDir, WorkerDir, runtime = filepath.Join(dir, "models"), filepath.Join(dir, "worker"), filepath.Join(dir, "ort")
	python = filepath.Join(dir, "python3")
	if err := os.WriteFile(python, []byte("#!/bin/sh\ncat > "+filepath.Join(dir, "stdin")+"\necho \"$@\" > "+filepath.Join(dir, "args")+"\nprintf '"+out+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestInstalledNeedsModelAndRuntime(t *testing.T) {
	dir := fake(t, "")
	if Installed() {
		t.Fatal("nothing there: not installed")
	}
	_ = os.MkdirAll(ModelDir, 0o755)
	_ = os.WriteFile(filepath.Join(ModelDir, ModelFile), []byte("onnx"), 0o644)
	if Installed() {
		t.Fatal("model without ONNX Runtime: not installed")
	}
	_ = os.MkdirAll(filepath.Join(dir, "ort"), 0o755)
	if !Installed() || ModelBytes() != 4 {
		t.Fatalf("installed=%v bytes=%d", Installed(), ModelBytes())
	}
}

func TestLabelsRunsTheWorker(t *testing.T) {
	if _, err := os.Stat("/usr/bin/nice"); err != nil {
		t.Skip("no nice")
	}
	dir := fake(t, `Person\ncar\n`)
	_ = os.MkdirAll(ModelDir, 0o755)
	_ = os.WriteFile(filepath.Join(ModelDir, ModelFile), []byte("onnx"), 0o644)
	_ = os.MkdirAll(filepath.Join(dir, "ort"), 0o755)
	got, err := Labels(context.Background(), []byte("JPEG"))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []string{"person", "car"}) {
		t.Fatalf("labels %v", got)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "stdin")); string(b) != "JPEG" {
		t.Fatalf("picture not given on stdin: %q", b)
	}
	args, _ := os.ReadFile(filepath.Join(dir, "args"))
	if !strings.Contains(string(args), "-I -B "+filepath.Join(WorkerDir, "detect.py")+" "+filepath.Join(ModelDir, ModelFile)) {
		t.Fatalf("isolated Python on the worker and the model: %s", args)
	}
	// The worker script is written next to the model, the version of this build.
	if b, _ := os.ReadFile(filepath.Join(WorkerDir, "detect.py")); string(b) != string(workerSource) {
		t.Fatal("worker script not written")
	}
}

func TestNoModelNoHook(t *testing.T) {
	fake(t, "")
	t.Setenv("PATH", t.TempDir())
	if _, err := Labels(context.Background(), []byte("x")); err == nil {
		t.Fatal("no model and no hook: an error")
	}
}

func TestVehicle(t *testing.T) {
	for _, l := range []string{"car", "truck", "bus", "motorcycle", "bicycle"} {
		if !Vehicle(l) {
			t.Errorf("%s is a vehicle", l)
		}
	}
	if Vehicle("person") || Vehicle("dog") {
		t.Error("people and animals are not vehicles")
	}
}

func TestWorkerStaysOnTheNAS(t *testing.T) {
	// The script opens no network and writes no file.
	src := string(workerSource)
	for _, bad := range []string{"import socket", "urllib", "requests", "http", " open(", "(open(", "subprocess", "os.remove", "shutil"} {
		if strings.Contains(src, bad) {
			t.Errorf("worker mentions %q", bad)
		}
	}
}

func TestParse(t *testing.T) {
	emb := make([]byte, FaceDim)
	emb[0], emb[1] = 127, 0x81 // 127, -127
	b64 := base64.StdEncoding.EncodeToString(emb)
	r := Parse("person 0.873 0.4 0.2 0.1 0.6\nCar\nface 0.91 0.45 0.22 0.05 0.07 " + b64 + "\nface 0.9 0.1 0.1 0.1 0.1 short\n\nerror: 12\n")
	if !slices.Equal(r.Labels(), []string{"person", "car"}) {
		t.Fatalf("labels %v", r.Labels())
	}
	if b := r.Objects[0].Box; b == nil || b.X != 0.4 || b.H != 0.6 || r.Objects[0].Score != 0.873 {
		t.Fatalf("box %+v", r.Objects[0])
	}
	if r.Objects[1].Box != nil {
		t.Fatal("a label without numbers has no box")
	}
	if len(r.Faces) != 1 || r.Faces[0].Emb[0] != 127 || r.Faces[0].Emb[1] != -127 || r.Faces[0].Box.W != 0.05 {
		t.Fatalf("faces %+v", r.Faces)
	}
	// Out of range numbers: no box.
	if r := Parse("dog 2 0.1 0.1 0.1 0.1"); r.Objects[0].Box != nil {
		t.Fatal("score above 1: no box")
	}
}

func TestKind(t *testing.T) {
	for l, k := range map[string]string{"person": "person", "car": "vehicle", "bicycle": "vehicle", "dog": "animal", "cat": "animal", "bird": "", "chair": ""} {
		if Kind(l) != k {
			t.Errorf("%s: %q, want %q", l, Kind(l), k)
		}
	}
}

func TestFacesNeedTheirModels(t *testing.T) {
	if _, err := os.Stat("/usr/bin/nice"); err != nil {
		t.Skip("no nice")
	}
	dir := fake(t, "person 0.9 0.1 0.1 0.5 0.8\n")
	oldF := FaceDir
	t.Cleanup(func() { FaceDir = oldF })
	FaceDir = filepath.Join(dir, "faces")
	_ = os.MkdirAll(ModelDir, 0o755)
	_ = os.WriteFile(filepath.Join(ModelDir, ModelFile), []byte("onnx"), 0o644)
	_ = os.MkdirAll(filepath.Join(dir, "ort"), 0o755)
	if FacesInstalled() {
		t.Fatal("no face models: not installed")
	}
	if _, err := Run(context.Background(), []byte("J"), Options{Faces: true, Threads: 1}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "args")); strings.Contains(string(b), FaceDir) || !strings.Contains(string(b), ModelFile+" 1") {
		t.Fatalf("faces asked without their models, or threads not given: %s", b)
	}
	_ = os.MkdirAll(FaceDir, 0o755)
	for _, f := range FaceModels {
		_ = os.WriteFile(filepath.Join(FaceDir, f), []byte("onnx"), 0o644)
	}
	if !FacesInstalled() || FaceModelBytes() != 8 {
		t.Fatal("face models there: installed")
	}
	if _, err := Run(context.Background(), []byte("J"), Options{Faces: true, Threads: 2}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "args")); !strings.Contains(string(b), ModelFile+" 2 "+FaceDir) {
		t.Fatalf("faces folder not given: %s", b)
	}
	if _, err := Run(context.Background(), []byte("J"), Options{Threads: 2}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "args")); strings.Contains(string(b), FaceDir) {
		t.Fatalf("faces not asked: no faces folder: %s", b)
	}
}

func TestLimited(t *testing.T) {
	old := loadPerCPU
	t.Cleanup(func() { loadPerCPU = old })
	loadPerCPU = func() float64 { return 1.5 }
	ran := 0
	run := func(int) error { ran++; return nil }
	if err := Limited(context.Background(), true, run); !errors.Is(err, ErrBusy) || ran != 0 {
		t.Fatalf("light mode, busy NAS: skipped (%v, %d)", err, ran)
	}
	if err := Limited(context.Background(), false, run); err != nil || ran != 1 {
		t.Fatalf("normal mode, same load: runs (%v, %d)", err, ran)
	}
	loadPerCPU = func() float64 { return 3 }
	if err := Limited(context.Background(), false, run); !errors.Is(err, ErrBusy) {
		t.Fatal("overloaded NAS: skipped")
	}
	loadPerCPU = func() float64 { return 0 }
	// One at a time: a second caller waits for the first.
	slot <- struct{}{}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := Limited(ctx, false, run); err == nil {
		t.Fatal("slot taken: the detection waits, then gives up")
	}
	<-slot
	gapMu.Lock()
	lastDone = time.Time{}
	gapMu.Unlock()
	var threads int
	_ = Limited(context.Background(), true, func(n int) error { threads = n; return nil })
	if threads != 1 {
		t.Fatalf("light mode: one thread, got %d", threads)
	}
}
