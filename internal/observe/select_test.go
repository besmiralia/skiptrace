package observe

import (
	"context"
	"testing"
)

func TestSelectFakeMatchesBuildTag(t *testing.T) {
	obs, err := Select("fake", "", "", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if fakeObserverBuild {
		if obs.Name() != "fake" {
			t.Fatalf("Select(fake) with skiptrace_fake = %q", obs.Name())
		}
		return
	}
	if obs.Name() != "none" {
		t.Fatalf("production Select(fake) = %q, want incomplete", obs.Name())
	}
	_, _, _, _, complete, reasons, err := obs.Run(context.Background(), []string{"/bin/true"}, t.TempDir(), nil, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if complete {
		t.Fatal("production Select(fake) was complete")
	}
	if len(reasons) == 0 {
		t.Fatal("expected an incomplete reason")
	}
}
