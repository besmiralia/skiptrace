package config

import "testing"

func TestMatchGlobRequiresPathSeparator(t *testing.T) {
	if MatchGlob(".git/**", ".github/workflows/ci.yml") {
		t.Fatal(".git/** matched .github")
	}
	if MatchGlob(".git/**", ".gitignore") {
		t.Fatal(".git/** matched .gitignore")
	}
	if MatchGlob("pkg/**", "pkg-other/a.go") {
		t.Fatal("pkg/** matched pkg-other")
	}
	if !MatchGlob(".git/**", ".git/config") {
		t.Fatal(".git/** should match .git/config")
	}
	if !MatchGlob(".git/**", ".git") {
		t.Fatal(".git/** should match the .git directory itself")
	}
	if !MatchGlob("pkg/**", "pkg/a.go") {
		t.Fatal("pkg/** should match pkg/a.go")
	}
}
