package hash

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func FileContent(path string) (string, string, error) {
	fi, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "absent", "", nil
		}
		return "", "", err
	}
	if !fi.Mode().IsRegular() {
		return "", "", fmt.Errorf("not a regular file: %s", path)
	}
	mode := "f644"
	if fi.Mode()&0111 != 0 {
		mode = "f755"
	}
	f, err := os.Open(path)
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", "", err
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), mode, nil
}

type DirEntry struct {
	Type   byte
	Name   string
	Target string
}

// DirListing hashes the immediate children of dir. skip, when non-nil, drops a
// child whose absolute path should not affect the listing. Callers use it for
// ignore and output paths so a cache directory created during a command does
// not change the parent listing.
func DirListing(dir string, skip func(abs string) bool) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return "absent", nil
		}
		return "", err
	}
	var list []DirEntry
	for _, e := range entries {
		name := e.Name()
		child := filepath.Join(dir, name)
		if skip != nil && skip(child) {
			continue
		}
		de := DirEntry{Name: name}
		switch {
		case e.IsDir():
			de.Type = 'd'
		case e.Type()&os.ModeSymlink != 0:
			de.Type = 'l'
			t, _ := os.Readlink(filepath.Join(dir, name))
			de.Target = t
		default:
			if info, err := e.Info(); err == nil && info.Mode().IsRegular() {
				de.Type = 'f'
			} else {
				de.Type = 'o'
			}
		}
		list = append(list, de)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	h := sha256.New()
	for _, e := range list {
		h.Write([]byte{byte(e.Type)})
		h.Write([]byte{0})
		h.Write([]byte(e.Name))
		h.Write([]byte{0})
		h.Write([]byte(e.Target))
		h.Write([]byte{0})
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

func AncestorDirs(filePath, repoRoot string) []string {
	filePath = filepath.Clean(filePath)
	repoRoot = filepath.Clean(repoRoot)
	dir := filepath.Dir(filePath)
	var dirs []string
	for {
		dirs = append(dirs, dir)
		if dir == repoRoot {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir || !strings.HasPrefix(dir, repoRoot) {
			break
		}
		dir = parent
	}
	// include repo root listing if file is under repo
	if filepath.Clean(filepath.Dir(filePath)) != repoRoot {
		dirs = append(dirs, repoRoot)
	}
	seen := map[string]bool{}
	var uniq []string
	for _, d := range dirs {
		d = filepath.Clean(d)
		if !seen[d] {
			seen[d] = true
			uniq = append(uniq, d)
		}
	}
	return uniq
}

func DigestBytes(b []byte) string {
	h := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(h[:])
}
