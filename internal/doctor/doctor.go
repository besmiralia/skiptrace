package doctor

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/besmiralia/skiptrace/internal/observe"
)

type DoctorReport struct {
	Platform          string   `json:"platform"`
	Kernel            string   `json:"kernel,omitempty"`
	HelperPath        string   `json:"helper_path"`
	HelperOK          bool     `json:"helper_ok"`
	StraceOK          bool     `json:"strace_ok"`
	FakeOK            bool     `json:"fake_ok"`
	WorkingObservers  []string `json:"working_observers"`
	Recommended       string   `json:"recommended"`
	CgroupParallel    bool     `json:"cgroup_parallel"`
}

func Probe(repoRoot string) *DoctorReport {
	if repoRoot == "" {
		wd, _ := os.Getwd()
		repoRoot = wd
	}
	r := &DoctorReport{
		Platform: runtime.GOOS + "/" + runtime.GOARCH,
		HelperPath: "/usr/libexec/skiptrace/skiptrace-observer",
		FakeOK:   true,
		CgroupParallel: observe.CgroupAttributionAvailable(),
	}
	if k := kernelRelease(); k != "" {
		r.Kernel = k
	}
	if p := os.Getenv("SKIPTRACE_OBSERVER"); p != "" {
		r.HelperPath = p
	}
	if h, err := observe.NewFanotifyHelper(r.HelperPath); err == nil && h.Probe(repoRoot) == nil {
		r.HelperOK = true
		r.WorkingObservers = append(r.WorkingObservers, "fanotify-helper")
		r.Recommended = "fanotify-helper"
	}
	s := observe.NewStrace("strace")
	if s.Probe(repoRoot) == nil {
		r.StraceOK = true
		r.WorkingObservers = append(r.WorkingObservers, "strace")
		if r.Recommended == "" {
			r.Recommended = "strace"
		}
	}
	r.WorkingObservers = append(r.WorkingObservers, "fake")
	if r.Recommended == "" {
		r.Recommended = "fake"
	}
	return r
}

func (r *DoctorReport) PrintText(w io.Writer) {
	fmt.Fprintf(w, "skiptrace doctor\n")
	fmt.Fprintf(w, "  platform: %s\n", r.Platform)
	if r.Kernel != "" {
		fmt.Fprintf(w, "  kernel: %s\n", r.Kernel)
	}
	fmt.Fprintf(w, "  fanotify-helper: %v (%s)\n", r.HelperOK, r.HelperPath)
	fmt.Fprintf(w, "  strace: %v\n", r.StraceOK)
	fmt.Fprintf(w, "  cgroup parallel attribution: %v\n", r.CgroupParallel)
	fmt.Fprintf(w, "  auto would pick: %s\n", r.Recommended)
}

func (r *DoctorReport) PrintJSON(w io.Writer) {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(r)
}

func kernelRelease() string {
	if runtime.GOOS != "linux" {
		return ""
	}
	b, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return ""
	}
	return string(b[:len(b)-1])
}

func helperCapCheck(path string) bool {
	xattr, err := exec.Command("getcap", path).CombinedOutput()
	if err != nil {
		return false
	}
	return len(xattr) > 0 && filepath.IsAbs(path)
}