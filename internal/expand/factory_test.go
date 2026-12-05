package expand

import (
	"context"
	"reflect"
	"testing"

	"github.com/besmiralia/skiptrace/internal/config"
	"github.com/besmiralia/skiptrace/internal/model"
)

type fakeStrategy struct {
	id      string
	applies bool
	parts   []model.Command
	err     error
	seen    *[]string
}

func (f fakeStrategy) ID() string { return f.id }

func (f fakeStrategy) Applies(argv []string) bool {
	*f.seen = append(*f.seen, f.id+":applies")
	return f.applies
}

func (f fakeStrategy) Expand(ctx context.Context, repoRoot string, cmd model.Command) ([]model.Command, error) {
	*f.seen = append(*f.seen, f.id+":expand")
	if f.err != nil {
		return nil, f.err
	}
	if f.parts != nil {
		return f.parts, nil
	}
	return []model.Command{cmd}, nil
}

func TestFactoryStopsAtTheFirstOwner(t *testing.T) {
	var seen []string
	cmd := model.Command{Name: "py", Argv: []string{"pytest", "tests"}, Cwd: "."}
	owner := fakeStrategy{
		id:      "python",
		applies: true,
		seen:    &seen,
		parts: []model.Command{
			{Name: "py/a", Argv: []string{"pytest", "a"}, Cwd: "."},
			{Name: "py/b", Argv: []string{"pytest", "b"}, Cwd: "."},
		},
	}
	later := fakeStrategy{id: "node", applies: true, seen: &seen}
	got, err := NewFactory(
		fakeStrategy{id: "go", applies: false, seen: &seen},
		owner,
		later,
	).Commands(context.Background(), &config.Config{}, t.TempDir(), []model.Command{cmd})
	if err != nil {
		t.Fatal(err)
	}
	wantSeen := []string{"go:applies", "python:applies", "python:expand"}
	if !reflect.DeepEqual(seen, wantSeen) {
		t.Fatalf("seen: %#v", seen)
	}
	if len(got) != 2 || got[0].Name != "py/a" || got[1].Name != "py/b" {
		t.Fatalf("expanded: %#v", got)
	}
}

func TestOwnerThatLeavesTheCommandUnchangedStopsTheSearch(t *testing.T) {
	var seen []string
	cmd := model.Command{Name: "go", Argv: []string{"go", "test", "."}, Cwd: "."}
	got, err := NewFactory(
		fakeStrategy{id: "go", applies: true, seen: &seen},
		fakeStrategy{id: "python", applies: true, seen: &seen},
	).Commands(context.Background(), &config.Config{}, t.TempDir(), []model.Command{cmd})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(seen, []string{"go:applies", "go:expand"}) {
		t.Fatalf("seen: %#v", seen)
	}
	if len(got) != 1 || got[0].Name != "go" {
		t.Fatalf("command: %#v", got)
	}
}

func TestNoStrategyLeavesTheCommand(t *testing.T) {
	var seen []string
	cmd := model.Command{Name: "make", Argv: []string{"make", "test"}, Cwd: "."}
	got, err := NewFactory(
		fakeStrategy{id: "go", applies: false, seen: &seen},
	).Commands(context.Background(), &config.Config{}, t.TempDir(), []model.Command{cmd})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !reflect.DeepEqual(got[0], cmd) {
		t.Fatalf("command: %#v", got)
	}
}

func TestEmptyExpansionFallsOpen(t *testing.T) {
	var seen []string
	cmd := model.Command{Name: "py", Argv: []string{"pytest"}, Cwd: "."}
	got, err := NewFactory(
		fakeStrategy{id: "python", applies: true, seen: &seen, parts: []model.Command{}},
	).Commands(context.Background(), &config.Config{}, t.TempDir(), []model.Command{cmd})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Name != "py" {
		t.Fatalf("empty expansion dropped the command: %#v", got)
	}
}

func TestAlwaysSkipDoesNotAskStrategies(t *testing.T) {
	var seen []string
	cmd := model.Command{Name: "slow", Argv: []string{"pytest"}, Cwd: "."}
	cfg := &config.Config{AlwaysSkip: []string{"slow"}}
	got, err := NewFactory(
		fakeStrategy{id: "python", applies: true, seen: &seen},
	).Commands(context.Background(), cfg, t.TempDir(), []model.Command{cmd})
	if err != nil {
		t.Fatal(err)
	}
	if len(seen) != 0 || len(got) != 1 || got[0].Name != "slow" {
		t.Fatalf("seen=%#v got=%#v", seen, got)
	}
}

func TestAlwaysRunMarksExpandedNames(t *testing.T) {
	var seen []string
	cmd := model.Command{Name: "go", Argv: []string{"go", "test", "./..."}, Cwd: "."}
	got, err := NewFactory(fakeStrategy{
		id:      "go",
		applies: true,
		seen:    &seen,
		parts: []model.Command{
			{Name: "go", Argv: []string{"go", "test", "."}, Cwd: "."},
			{Name: "go/a", Argv: []string{"go", "test", "./a"}, Cwd: "."},
		},
	}).Commands(context.Background(), &config.Config{AlwaysRun: []string{"go"}}, t.TempDir(), []model.Command{cmd})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ForceRun || !got[1].ForceRun {
		t.Fatalf("force: %#v", got)
	}
}

func TestCanceledContextIsReturned(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var seen []string
	_, err := NewFactory(fakeStrategy{
		id:      "go",
		applies: true,
		seen:    &seen,
		err:     ctx.Err(),
	}).Commands(ctx, &config.Config{}, t.TempDir(), []model.Command{{Name: "go"}})
	if err == nil {
		t.Fatal("canceled context must surface")
	}
}

func TestBuiltinFactoryOwnsGoAndIgnoresPytest(t *testing.T) {
	ids := BuiltinFactory().IDs()
	if !reflect.DeepEqual(ids, []string{"go", "python", "java", "vitest", "jest", "node"}) {
		t.Fatalf("ids: %#v", ids)
	}
	py := model.Command{Name: "py", Argv: []string{"pytest", "tests"}, Cwd: "."}
	got, err := BuiltinFactory().Commands(context.Background(), &config.Config{}, t.TempDir(), []model.Command{py})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !reflect.DeepEqual(got[0], py) {
		t.Fatalf("pytest was rewritten: %#v", got)
	}
	one := model.Command{Name: "go", Argv: []string{"go", "test", "."}, Cwd: "."}
	got, err = BuiltinFactory().Commands(context.Background(), &config.Config{}, t.TempDir(), []model.Command{one})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !reflect.DeepEqual(got[0], one) {
		t.Fatalf("single package was rewritten: %#v", got)
	}
	mvn := model.Command{Name: "java/gson", Argv: []string{"mvn", "test"}, Cwd: "."}
	if sel := BuiltinFactory().TraceSelector("", mvn); sel == nil || sel.ID() != "java" {
		t.Fatalf("maven test selector: %v", sel)
	}
	if BuiltinFactory().FileSelector("", mvn) != nil {
		t.Fatal("maven test is not a file selector")
	}
	if BuiltinFactory().TraceSelector("", one) != nil {
		t.Fatal("go test is not a trace selector")
	}
}
