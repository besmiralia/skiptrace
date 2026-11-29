package record

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/besmiralia/skiptrace/internal/config"
	"github.com/besmiralia/skiptrace/internal/envkey"
	"github.com/besmiralia/skiptrace/internal/hash"
	"github.com/besmiralia/skiptrace/internal/model"
)

type Builder struct {
	RepoRoot   string
	Ignore     []string
	Outputs    []string
	Observer   string
	Kernel     string
	Complete   bool
	Incomplete []string
	events     []model.Event
	start      time.Time
}

func NewBuilder(repoRoot string, cfg *config.Config) *Builder {
	return &Builder{
		RepoRoot: repoRoot,
		Ignore:   cfg.Ignore,
		Outputs:  cfg.Outputs,
		Complete: true,
	}
}

func (b *Builder) AddEvents(ev ...model.Event) {
	for _, e := range ev {
		if e.Kind == "overflow" || e.Kind == "error" || e.Kind == "io_uring" {
			b.Complete = false
			b.Incomplete = append(b.Incomplete, e.Kind)
		}
		b.events = append(b.events, e)
	}
}

func (b *Builder) MarkIncomplete(reason string) {
	b.Complete = false
	b.Incomplete = append(b.Incomplete, reason)
}

func (b *Builder) ignorePath(p string) bool {
	rel, err := filepath.Rel(b.RepoRoot, p)
	if err != nil {
		return false
	}
	rel = filepath.ToSlash(rel)
	for _, g := range b.Ignore {
		if config.MatchGlob(g, rel) {
			return true
		}
	}
	return false
}

func (b *Builder) inRepo(p string) bool {
	p = filepath.Clean(p)
	return strings.HasPrefix(p, filepath.Clean(b.RepoRoot)+string(os.PathSeparator)) || p == filepath.Clean(b.RepoRoot)
}

func repoRel(repoRoot, abs string) string {
	rel, err := filepath.Rel(repoRoot, abs)
	if err != nil {
		return abs
	}
	return "repo:" + filepath.ToSlash(rel)
}

// Build applies R1 content, R2 listing, R3 shadow (ancestors), and the Go and
// JavaScript always-inputs at the repository root.
func (b *Builder) Build(cmd model.Command, env map[string]string, exitCode int, duration time.Duration, stdout, stderr []byte, goToolchain string) (*model.Record, error) {
	inputMap := map[string]model.Input{}

	addFile := func(abs string) error {
		if !b.inRepo(abs) || b.ignorePath(abs) {
			return nil
		}
		for _, g := range b.Outputs {
			rel, _ := filepath.Rel(b.RepoRoot, abs)
			if config.MatchGlob(g, filepath.ToSlash(rel)) {
				return nil
			}
		}
		val, mode, err := hash.FileContent(abs)
		if err != nil {
			return err
		}
		if val == "absent" {
			inputMap["absent:"+repoRel(b.RepoRoot, abs)] = model.Input{Kind: "absent", Path: repoRel(b.RepoRoot, abs), Value: "absent"}
			return nil
		}
		key := "file:" + repoRel(b.RepoRoot, abs)
		inputMap[key] = model.Input{Kind: "file", Path: repoRel(b.RepoRoot, abs), Value: val, Mode: mode}
		for _, d := range hash.AncestorDirs(abs, b.RepoRoot) {
			if b.ignorePath(d) {
				continue
			}
			listing, err := hash.DirListing(d, func(rel string) bool {
				return b.ignorePath(filepath.Join(b.RepoRoot, rel))
			})
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(b.RepoRoot, d)
			dp := "repo:" + filepath.ToSlash(rel)
			if rel == "." {
				dp = "repo:."
			}
			inputMap["dir:"+dp] = model.Input{Kind: "dir", Path: dp, Value: listing}
		}
		return nil
	}

	addDir := func(abs string) error {
		if !b.inRepo(abs) {
			return nil
		}
		listing, err := hash.DirListing(abs, nil)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(b.RepoRoot, abs)
		dp := "repo:" + filepath.ToSlash(rel)
		inputMap["dir:"+dp] = model.Input{Kind: "dir", Path: dp, Value: listing}
		return nil
	}

	for _, e := range b.events {
		switch e.Kind {
		case "open", "exec", "access":
			if e.Path != "" {
				fi, statErr := os.Stat(e.Path)
				if statErr == nil && fi.IsDir() {
					if err := addDir(e.Path); err != nil {
						b.MarkIncomplete("hash_error")
					}
					continue
				}
				if err := addFile(e.Path); err != nil {
					b.MarkIncomplete("hash_error")
				}
			}
		case "dir":
			if e.Path != "" {
				if err := addDir(e.Path); err != nil {
					b.MarkIncomplete("hash_error")
				}
			}
		}
	}

	for _, p := range envkey.GoAlwaysInputs(b.RepoRoot) {
		if err := addFile(p); err != nil {
			b.MarkIncomplete("hash_error")
		}
	}
	for _, p := range envkey.JSAlwaysInputs(b.RepoRoot) {
		if err := addFile(p); err != nil {
			b.MarkIncomplete("hash_error")
		}
	}
	if goToolchain != "" {
		h := sha256.Sum256([]byte(goToolchain))
		inputMap["fp:go-toolchain"] = model.Input{Kind: "fingerprint", Path: "go-toolchain", Value: "sha256:" + hex.EncodeToString(h[:])}
	}

	inputs := make([]model.Input, 0, len(inputMap))
	for _, in := range inputMap {
		inputs = append(inputs, in)
	}
	model.SortInputs(inputs)

	km := model.KeyMaterial{
		Schema:      model.Schema,
		Name:        cmd.Name,
		Argv:        cmd.Argv,
		Cwd:         cmd.Cwd,
		Env:         env,
		ObserverSem: model.ObserverSem,
		Platform:    runtime.GOOS + "/" + runtime.GOARCH,
	}
	key, err := model.CommandKey(km)
	if err != nil {
		return nil, err
	}

	status := "pass"
	if exitCode != 0 {
		status = "fail"
	}
	logH := sha256.Sum256(append(stdout, stderr...))

	rec := &model.Record{
		Schema:      model.Schema,
		CommandKey:  key,
		CommandName: cmd.Name,
		Key:         km,
		Observer: model.ObserverInfo{
			Kind:      b.Observer,
			Kernel:    b.Kernel,
			Semantics: model.ObserverSem,
			Complete:  b.Complete,
		},
		Result: model.Result{
			Status:     status,
			ExitCode:   exitCode,
			DurationMS: duration.Milliseconds(),
			LogDigest:  "sha256:" + hex.EncodeToString(logH[:]),
		},
		Inputs:    inputs,
		CreatedAt: time.Now().UTC(),
		Tool:      model.ToolVersion,
	}
	id, err := model.RecordID(rec)
	if err != nil {
		return nil, err
	}
	rec.ID = id
	return rec, nil
}

func FirstMismatch(repoRoot string, cfg *config.Config, recorded []model.Input) (*model.Mismatch, error) {
	ignore := func(abs string) bool {
		rel, err := filepath.Rel(repoRoot, abs)
		if err != nil {
			return false
		}
		rel = filepath.ToSlash(rel)
		for _, g := range cfg.Ignore {
			if config.MatchGlob(g, rel) {
				return true
			}
		}
		return false
	}
	for _, in := range recorded {
		cur, err := currentValue(repoRoot, in, ignore)
		if err != nil {
			return &model.Mismatch{Kind: in.Kind, Path: in.Path, Recorded: in.Value, Current: fmt.Sprintf("error: %v", err)}, nil
		}
		if cur != in.Value {
			return &model.Mismatch{Kind: in.Kind, Path: in.Path, Recorded: in.Value, Current: cur}, nil
		}
	}
	return nil, nil
}

func currentValue(repoRoot string, in model.Input, ignore func(abs string) bool) (string, error) {
	switch in.Kind {
	case "fingerprint", "symlinks":
		return in.Value, nil // compared externally for toolchain fp
	case "absent", "file", "dir":
		if !strings.HasPrefix(in.Path, "repo:") {
			return in.Value, nil
		}
		rel := strings.TrimPrefix(in.Path, "repo:")
		if rel == "." {
			rel = ""
		}
		abs := filepath.Join(repoRoot, filepath.FromSlash(rel))
		switch in.Kind {
		case "absent":
			if _, err := os.Stat(abs); os.IsNotExist(err) {
				return "absent", nil
			}
			return "", fmt.Errorf("exists")
		case "file":
			v, _, err := hash.FileContent(abs)
			return v, err
		case "dir":
			return hash.DirListing(abs, func(rel string) bool {
				return ignore(filepath.Join(repoRoot, rel))
			})
		}
	}
	return in.Value, nil
}
