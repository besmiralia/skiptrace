package packaging_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDebPostinstFailsWhenSetcapMissing(t *testing.T) {
	script := filepath.Join("deb", "postinst")
	b, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	if strings.Contains(text, "|| :") || strings.Contains(text, "|| true") || strings.Contains(text, "command -v setcap") {
		t.Fatalf("postinst swallows a missing setcap:\n%s", text)
	}
	if !strings.Contains(text, "setcap cap_sys_admin+ep") {
		t.Fatal("postinst does not apply cap_sys_admin+ep")
	}
	cmd := exec.Command("/bin/sh", script)
	cmd.Env = []string{"PATH=/nonexistent-skiptrace-path"}
	if err := cmd.Run(); err == nil {
		t.Fatal("postinst succeeded without setcap")
	}
}

func TestDebPreinstCreatesGroup(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("deb", "preinst"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	if !strings.Contains(text, "groupadd --system skiptrace") {
		t.Fatalf("preinst does not create the skiptrace group:\n%s", text)
	}
	if strings.Contains(text, "|| :") || strings.Contains(text, "|| true") {
		t.Fatalf("preinst swallows a failed groupadd:\n%s", text)
	}
}

func TestRPMPostFailsClosedOnSetcap(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("rpm", "skiptrace.spec"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	if !strings.Contains(text, "setcap cap_sys_admin+ep") {
		t.Fatal("rpm post scriptlet does not apply cap_sys_admin+ep")
	}
	if strings.Contains(text, "|| :") || strings.Contains(text, "|| true") {
		t.Fatalf("rpm script swallows setcap:\n%s", text)
	}
}
