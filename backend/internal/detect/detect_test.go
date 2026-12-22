package detect

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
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

func TestWorkerKeepsToItsLabels(t *testing.T) {
	// The script prints labels only (one per line), never scores or boxes,
	// and opens no network.
	src := string(workerSource)
	for _, bad := range []string{"import socket", "urllib", "requests", "http"} {
		if strings.Contains(src, bad) {
			t.Errorf("worker mentions %q", bad)
		}
	}
	if !strings.Contains(src, "print(label)") {
		t.Error("worker should print one label per line")
	}
}
