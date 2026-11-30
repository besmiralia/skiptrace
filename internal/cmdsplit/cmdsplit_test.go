package cmdsplit

import (
	"testing"

	"github.com/besmiralia/skiptrace/internal/model"
)

func TestChildName(t *testing.T) {
	if got := ChildName("py", "tests/test_a.py"); got != "py/tests/test_a.py" {
		t.Fatalf("child: %s", got)
	}
	if got := ChildName("py/tests/test_a.py", "tests/test_a.py"); got != "py/tests/test_a.py" {
		t.Fatalf("already qualified: %s", got)
	}
	if got := ChildName("java", "."); got != "java" {
		t.Fatalf("root unit: %s", got)
	}
	if got := ChildName("", "core"); got != "core" {
		t.Fatalf("empty parent: %s", got)
	}
}

func TestEscapes(t *testing.T) {
	if !Escapes("..") || !Escapes("../x") || !Escapes(".."+"/x") {
		t.Fatal("parent directory must escape")
	}
	if Escapes("core") || Escapes("services/orders") || Escapes(".") {
		t.Fatal("in-tree path must not escape")
	}
}

func TestSort(t *testing.T) {
	cmds := []model.Command{
		{Name: "py/b", Argv: []string{"pytest", "b"}},
		{Name: "py/a", Argv: []string{"pytest", "a"}},
	}
	Sort(cmds)
	if cmds[0].Name != "py/a" || cmds[1].Name != "py/b" {
		t.Fatalf("order: %#v", cmds)
	}
}
