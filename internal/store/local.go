package store

import (
	"compress/gzip"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/besmiralia/skiptrace/internal/model"
)

type Meta struct {
	Schema      int       `json:"schema"`
	CreatedAt   time.Time `json:"created_at"`
	EnvHMACKey  string    `json:"env_hmac_key"`
}

type Local struct {
	root string
	meta Meta
}

func OpenLocal(root string) (*Local, error) {
	if err := os.MkdirAll(filepath.Join(root, "v1", "records"), 0755); err != nil {
		return nil, err
	}
	s := &Local{root: root}
	metaPath := filepath.Join(root, "v1", "meta.json")
	if _, err := os.Stat(metaPath); os.IsNotExist(err) {
		key := make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return nil, err
		}
		s.meta = Meta{
			Schema:     1,
			CreatedAt:  time.Now().UTC(),
			EnvHMACKey: base64.StdEncoding.EncodeToString(key),
		}
		b, _ := json.MarshalIndent(s.meta, "", "  ")
		tmp := metaPath + ".tmp"
		if err := os.WriteFile(tmp, b, 0600); err != nil {
			return nil, err
		}
		if err := os.Rename(tmp, metaPath); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	} else {
		b, err := os.ReadFile(metaPath)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(b, &s.meta); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (s *Local) HMACKey() ([]byte, error) {
	return base64.StdEncoding.DecodeString(s.meta.EnvHMACKey)
}

func (s *Local) Root() string { return s.root }

func recordDir(root, key string) string {
	if len(key) < 2 {
		return filepath.Join(root, "v1", "records", "00", key)
	}
	return filepath.Join(root, "v1", "records", key[:2], key)
}

func (s *Local) WriteRecord(rec *model.Record) error {
	if !rec.Observer.Complete {
		return fmt.Errorf("refusing to store incomplete record")
	}
	if rec.Result.Status != "pass" && rec.Result.Status != "fail" {
		return fmt.Errorf("refusing to store incomplete or invalid record")
	}
	id, err := model.RecordID(rec)
	if err != nil {
		return err
	}
	rec.ID = id
	dir := recordDir(s.root, rec.CommandKey)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	name := fmt.Sprintf("%d-%s.json.gz", rec.CreatedAt.UnixMilli(), rec.ID[:16])
	path := filepath.Join(dir, name)
	tmp := fmt.Sprintf("%s.tmp.%d.%d", path, os.Getpid(), time.Now().UnixNano())
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}
	gz := gzip.NewWriter(f)
	enc := json.NewEncoder(gz)
	if err := enc.Encode(rec); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := gz.Close(); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

func (s *Local) List(key string) ([]*model.Record, error) {
	dir := recordDir(s.root, key)
	ents, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var recs []*model.Record
	corrupt := 0
	for _, e := range ents {
		if !strings.HasSuffix(e.Name(), ".json.gz") {
			continue
		}
		r, err := s.readFile(filepath.Join(dir, e.Name()))
		if err != nil {
			corrupt++
			continue
		}
		recs = append(recs, r)
	}
	sort.Slice(recs, func(i, j int) bool {
		return recs[i].CreatedAt.After(recs[j].CreatedAt)
	})
	if corrupt > 0 {
		return recs, ErrCorruptRecords{Count: corrupt}
	}
	return recs, nil
}

func (s *Local) readFile(path string) (*model.Record, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	var rec model.Record
	if err := json.NewDecoder(gz).Decode(&rec); err != nil {
		return nil, err
	}
	return &rec, nil
}

func (s *Local) ListAll() (map[string][]*model.Record, error) {
	base := filepath.Join(s.root, "v1", "records")
	out := map[string][]*model.Record{}
	_ = filepath.WalkDir(base, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".json.gz") {
			return nil
		}
		r, err := s.readFile(path)
		if err != nil {
			return nil
		}
		out[r.CommandKey] = append(out[r.CommandKey], r)
		return nil
	})
	for k := range out {
		sort.Slice(out[k], func(i, j int) bool {
			return out[k][i].CreatedAt.After(out[k][j].CreatedAt)
		})
	}
	return out, nil
}

type GCOptions struct {
	KeepPerCommand int
	KeepInputSets  int
	MaxAge         time.Duration
}

func (s *Local) GC(opts GCOptions) (int, error) {
	all, err := s.ListAll()
	if err != nil {
		return 0, err
	}
	removed := 0
	for key, recs := range all {
		keep := selectKeep(recs, opts)
		dir := recordDir(s.root, key)
		ents, _ := os.ReadDir(dir)
		for _, e := range ents {
			if !strings.HasSuffix(e.Name(), ".json.gz") {
				continue
			}
			p := filepath.Join(dir, e.Name())
			r, err := s.readFile(p)
			if err != nil {
				continue
			}
			if !keep[r.ID] {
				if opts.MaxAge > 0 && time.Since(r.CreatedAt) < opts.MaxAge {
					continue
				}
				if err := os.Remove(p); err == nil {
					removed++
				}
			}
		}
	}
	return removed, nil
}

func selectKeep(recs []*model.Record, opts GCOptions) map[string]bool {
	keep := map[string]bool{}
	for i := 0; i < len(recs) && i < opts.KeepPerCommand; i++ {
		keep[recs[i].ID] = true
	}
	type set struct {
		digest string
		rec    *model.Record
	}
	seen := map[string]bool{}
	var sets []set
	for _, r := range recs {
		d, err := model.InputSetDigest(r.Inputs)
		if err != nil {
			continue
		}
		if seen[d] {
			continue
		}
		seen[d] = true
		sets = append(sets, set{d, r})
	}
	for i := 0; i < len(sets) && i < opts.KeepInputSets; i++ {
		keep[sets[i].rec.ID] = true
	}
	return keep
}

func ParseRecordFile(path string) (*model.Record, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var r io.Reader = f
	if strings.HasSuffix(path, ".gz") {
		gz, err := gzip.NewReader(f)
		if err != nil {
			return nil, err
		}
		defer gz.Close()
		r = gz
	}
	var rec model.Record
	if err := json.NewDecoder(r).Decode(&rec); err != nil {
		return nil, err
	}
	return &rec, nil
}

func FormatRecordPath(root, key string, created time.Time, id string) string {
	return filepath.Join(recordDir(root, key), fmt.Sprintf("%s-%s.json.gz", strconv.FormatInt(created.UnixMilli(), 10), id[:16]))
}