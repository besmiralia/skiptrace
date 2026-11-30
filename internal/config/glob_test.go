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
	if !MatchGlob("**/.vite/**", "apps/web/node_modules/.vite") {
		t.Fatal("**/.vite/** should match the cache directory")
	}
	if !MatchGlob("**/.vite/**", "apps/web/node_modules/.vite/vitest/results.json") {
		t.Fatal("**/.vite/** should match a file inside the cache")
	}
	if MatchGlob("**/.vite/**", "apps/web/node_modules/.vite-temp/a.mjs") {
		t.Fatal("**/.vite/** matched .vite-temp")
	}
	if !MatchGlob("**/.vite-temp/**", "apps/web/node_modules/.vite-temp/a.mjs") {
		t.Fatal("**/.vite-temp/** should match a temp file")
	}
	if !MatchGlob("*TOKEN*", "GITHUB_TOKEN") {
		t.Fatal("*TOKEN* should match GITHUB_TOKEN")
	}
}
