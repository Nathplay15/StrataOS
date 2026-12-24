package nvr

import (
	"context"
	"errors"
	"testing"

	"strataos/internal/detect"
)

// labels is a fake detection seeing those labels (no boxes).
func labels(l []string, err error) func(context.Context, []byte, detect.Options) (detect.Result, error) {
	return func(context.Context, []byte, detect.Options) (detect.Result, error) {
		var r detect.Result
		for _, x := range l {
			r.Objects = append(r.Objects, detect.Object{Label: x})
		}
		return r, err
	}
}

func TestClassifyMotion(t *testing.T) {
	old := Detect
	t.Cleanup(func() { Detect = old })
	ctx := context.Background()

	Detect = labels([]string{"person", "car"}, nil)
	if l, fp := ClassifyMotion(ctx, []byte("jpg")); l != "person" || fp {
		t.Errorf("person: %q %v", l, fp)
	}
	Detect = labels([]string{"shadow"}, nil)
	if l, fp := ClassifyMotion(ctx, []byte("jpg")); l != "shadow" || !fp {
		t.Errorf("shadow should be a false positive: %q %v", l, fp)
	}
	Detect = labels([]string{"tree", "person"}, nil)
	if _, fp := ClassifyMotion(ctx, []byte("jpg")); fp {
		t.Errorf("person among labels: should not be filtered")
	}
	Detect = labels([]string{"car", "person"}, nil)
	if l, fp := ClassifyMotion(ctx, []byte("jpg")); l != "person" || fp {
		t.Errorf("a person matters more than a car: %q %v", l, fp)
	}
	// Classifier failure: no label, no filtering (previous behavior).
	Detect = labels(nil, errors.New("boom"))
	if l, fp := ClassifyMotion(ctx, []byte("jpg")); l != "" || fp {
		t.Errorf("error: %q %v", l, fp)
	}
	Detect = labels(nil, nil)
	if l, fp := ClassifyMotion(ctx, []byte("jpg")); l != "" || fp {
		t.Errorf("empty: %q %v", l, fp)
	}
}
