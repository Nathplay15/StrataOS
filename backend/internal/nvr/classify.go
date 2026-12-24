package nvr

import (
	"context"
	"slices"

	"strataos/internal/detect"
	"strataos/internal/sys"
)

// Local object classifier for the built-in motion engine: when the person
// and vehicle detection is installed (component "detect", internal/detect)
// or an administrator put a strata-detect program on the PATH, each motion
// event's snapshot is labeled (person, car, dog…). Events whose labels are
// not a person, a vehicle or an animal (trees, shadows…) are marked
// falsePositive and do not trigger a notification. The program reads the
// JPEG on stdin and prints one label per line on stdout; it runs sandboxed.
//
// The functions are variables so tests can stub the model.
var (
	// ClassifierInstalled reports whether a model is present.
	ClassifierInstalled = func() bool { return detect.Installed() || sys.Has("strata-detect") }
	// Detect runs the classifier on a JPEG picture: the objects (and the
	// faces when asked) it saw.
	Detect = detect.Run
)

// interestingLabels are worth a notification; anything else (shadow, tree,
// light change…) is a false positive.
var interestingLabels = map[string]bool{
	"person": true, "vehicle": true, "car": true, "truck": true, "bus": true,
	"motorcycle": true, "bicycle": true, "dog": true, "cat": true, "horse": true,
}

// ClassifyMotion labels one motion snapshot: (best label, falsePositive).
// A classifier failure keeps the previous behavior (event, no label, no
// filtering): label "" and falsePositive false.
func ClassifyMotion(ctx context.Context, jpeg []byte) (string, bool) {
	r, err := Detect(ctx, jpeg, detect.Options{})
	if err != nil || len(r.Objects) == 0 {
		return "", false
	}
	return Verdict(r.Labels())
}

// Verdict reads the labels of a picture: (best label, falsePositive).
func Verdict(labels []string) (string, bool) {
	if len(labels) == 0 {
		return "", true
	}
	// A person matters most, even when the model is surer of the car.
	if slices.Contains(labels, "person") {
		return "person", false
	}
	fp := true
	for _, l := range labels {
		if interestingLabels[l] {
			fp = false
			break
		}
	}
	return labels[0], fp
}
