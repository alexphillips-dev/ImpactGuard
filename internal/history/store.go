package history

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/graph"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
	"github.com/alexphillips-dev/ImpactGuard/internal/safeio"
)

const (
	snapshotPrefix = "snapshot-"
	snapshotSuffix = ".json"
	storeMarker    = ".impactguard-history"
	storeFormat    = "ImpactGuard history 1\n"
	pendingRecord  = ".impactguard-snapshot.pending"
	defaultCount   = 24
	defaultBytes   = 32 << 20
)

var (
	ErrInvalidID = errors.New("invalid history snapshot ID")
	ErrCorrupt   = errors.New("history snapshot is unreadable or failed integrity checks")
	ErrUnsafe    = errors.New("history storage path is unsafe")
	ErrBusy      = errors.New("history storage is busy")
	ErrUnmarked  = errors.New("initialize a dedicated history directory with history init before saving")
)

// Store contains a bounded local history. The native runtime passes its private
// boot-local history subdirectory. A future persistent directory must be a
// dedicated, trusted absolute path; no request-supplied path belongs here.
type Store struct {
	dir      string
	maxCount int
	maxBytes int64
	marked   bool
}

func NewStore(dir string) *Store {
	return &Store{dir: filepath.Clean(dir), maxCount: defaultCount, maxBytes: defaultBytes}
}

// NewPrivateStore requires explicit enrollment before writing to an operator-selected path.
func NewPrivateStore(dir string) *Store {
	store := NewStore(dir)
	store.marked = true
	return store
}

type Entry struct {
	ID          string `json:"id"`
	CollectedAt string `json:"collected_at"`
	Origin      string `json:"origin"`
	NodeCount   int    `json:"node_count"`
	EdgeCount   int    `json:"edge_count"`
	Incomplete  bool   `json:"incomplete"`
}

type Listing struct {
	Snapshots   []Entry `json:"snapshots"`
	Unavailable int     `json:"unavailable"`
}

type record struct {
	entry    Entry
	name     string
	info     os.FileInfo
	captured time.Time
}

// Describe returns catalog metadata for a validated snapshot.
func Describe(id string, g model.Graph) Entry {
	return Entry{
		ID: id, CollectedAt: g.CollectedAt, Origin: g.Origin,
		NodeCount: len(g.Nodes), EdgeCount: len(g.Edges), Incomplete: incomplete(g.Coverage),
	}
}

func snapshotName(id string) string { return snapshotPrefix + id + snapshotSuffix }

// ValidID accepts the lowercase hexadecimal digest used by saved snapshots.
func ValidID(id string) bool {
	if len(id) != 64 {
		return false
	}
	for _, ch := range id {
		if (ch < '0' || ch > '9') && (ch < 'a' || ch > 'f') {
			return false
		}
	}
	return true
}

func recordID(name string) (string, bool) {
	id, ok := strings.CutPrefix(name, snapshotPrefix)
	if !ok {
		return "", false
	}
	id, ok = strings.CutSuffix(id, snapshotSuffix)
	return id, ok && ValidID(id)
}

func (s *Store) open(create, exclusive bool) (*os.File, error) {
	if !filepath.IsAbs(s.dir) {
		return nil, ErrUnsafe
	}
	dir := filepath.Clean(s.dir)
	parent := filepath.Dir(dir)
	if parent == dir {
		return nil, ErrUnsafe
	}
	for ancestor := parent; ; ancestor = filepath.Dir(ancestor) {
		info, err := os.Lstat(ancestor)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() || !trustedAncestor(info) {
			return nil, ErrUnsafe
		}
		if ancestor == filepath.Dir(ancestor) {
			break
		}
	}
	if create {
		if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, err
		}
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || !privateMode(info, 0700) || !currentOwner(info) {
		return nil, ErrUnsafe
	}
	file, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	got, err := file.Stat()
	if err != nil || !os.SameFile(info, got) {
		file.Close()
		return nil, ErrUnsafe
	}
	if err := lockDirectory(file, exclusive); err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

func privateMode(info os.FileInfo, perm os.FileMode) bool {
	return runtime.GOOS == "windows" || info.Mode()&(os.ModePerm|os.ModeSetuid|os.ModeSetgid|os.ModeSticky) == perm
}

func recordFile(info os.FileInfo) bool {
	return info.Mode().IsRegular() && privateMode(info, 0600) && currentOwner(info) && singleLink(info)
}

func (s *Store) openRecord(id string, info os.FileInfo) (*os.File, error) {
	if !recordFile(info) || info.Size() <= 0 || info.Size() > graph.MaxBytes {
		return nil, ErrCorrupt
	}
	f, err := openHistorySnapshot(filepath.Join(s.dir, snapshotName(id)))
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) || !recordFile(opened) || opened.Size() != info.Size() {
		f.Close()
		return nil, ErrCorrupt
	}
	return f, nil
}

// DecodeRecord verifies the content against its snapshot ID before using it.
// It also accepts the native bridge's bounded input stream.
func DecodeRecord(id string, input io.Reader) (model.Graph, error) {
	if !ValidID(id) {
		return model.Graph{}, ErrInvalidID
	}
	raw, err := io.ReadAll(io.LimitReader(input, graph.MaxBytes+1))
	if err != nil || len(raw) > graph.MaxBytes || ID(raw) != id {
		return model.Graph{}, ErrCorrupt
	}
	g, err := graph.Decode(bytes.NewReader(raw))
	if err != nil {
		return model.Graph{}, ErrCorrupt
	}
	canonical, err := json.Marshal(g)
	if err != nil || !bytes.Equal(raw, canonical) {
		return model.Graph{}, ErrCorrupt
	}
	return g, nil
}

func (s *Store) readRecord(id string, info os.FileInfo) (model.Graph, error) {
	f, err := s.openRecord(id, info)
	if err != nil {
		return model.Graph{}, err
	}
	defer f.Close()
	return DecodeRecord(id, f)
}

func (s *Store) Load(id string) (model.Graph, error) {
	if !ValidID(id) {
		return model.Graph{}, ErrInvalidID
	}
	dir, err := s.open(false, false)
	if err != nil {
		return model.Graph{}, err
	}
	defer unlockDirectory(dir)
	info, err := os.Lstat(filepath.Join(s.dir, snapshotName(id)))
	if err != nil {
		return model.Graph{}, err
	}
	return s.readRecord(id, info)
}

func (s *Store) records(dir *os.File) (records []record, unowned int, err error) {
	for {
		entries, err := dir.ReadDir(32)
		for _, file := range entries {
			id, ok := recordID(file.Name())
			if !ok {
				continue
			}
			info, infoErr := file.Info()
			if infoErr != nil || !recordFile(info) {
				unowned++
				continue
			}
			r := record{name: file.Name(), info: info}
			if g, loadErr := s.readRecord(id, info); loadErr == nil {
				r.entry = Describe(id, g)
				r.captured, _ = time.Parse(time.RFC3339, g.CollectedAt)
			}
			records = append(records, r)
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, 0, err
		}
	}
	sort.Slice(records, func(i, j int) bool {
		a, b := records[i], records[j]
		if (a.entry.ID == "") != (b.entry.ID == "") {
			return a.entry.ID != ""
		}
		if !a.captured.Equal(b.captured) {
			return a.captured.After(b.captured)
		}
		return a.name < b.name
	})
	return records, unowned, nil
}

// Init enrolls a private history directory. It accepts a previously used directory
// only when every existing item is an integrity-verified history snapshot.
func (s *Store) Init() error {
	dir, err := s.open(true, true)
	if err != nil {
		return err
	}
	defer unlockDirectory(dir)
	if err := s.checkMarker(); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for {
		entries, err := dir.ReadDir(32)
		for _, entry := range entries {
			id, valid := recordID(entry.Name())
			info, infoErr := entry.Info()
			if !valid || infoErr != nil {
				return ErrUnsafe
			}
			if _, err := s.readRecord(id, info); err != nil {
				return ErrUnsafe
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
	}
	if err := publish(s.dir, filepath.Join(s.dir, storeMarker), []byte(storeFormat), false); err != nil {
		return err
	}
	return syncDirectory(dir)
}

func (s *Store) checkMarker() error {
	path := filepath.Join(s.dir, storeMarker)
	file, err := openHistorySnapshot(path)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !recordFile(info) || info.Size() != int64(len(storeFormat)) {
		return ErrUnsafe
	}
	content, err := io.ReadAll(io.LimitReader(file, int64(len(storeFormat)+1)))
	if err != nil || string(content) != storeFormat {
		return ErrUnsafe
	}
	return nil
}

func (s *Store) List() (Listing, error) {
	result := Listing{Snapshots: []Entry{}}
	dir, err := s.open(false, false)
	if errors.Is(err, os.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return Listing{}, err
	}
	defer unlockDirectory(dir)
	records, unowned, err := s.records(dir)
	if err != nil {
		return Listing{}, err
	}
	result.Unavailable = unowned
	for _, r := range records {
		if r.entry.ID == "" {
			result.Unavailable++
			continue
		}
		result.Snapshots = append(result.Snapshots, r.entry)
	}
	return result, nil
}

// Save accepts only normalized inventory data from trusted collectors. Full
// topology can be sensitive even when credentials and raw source output are absent.
func (s *Store) Save(g model.Graph) (Entry, error) {
	g, raw, err := Canonical(g)
	if err != nil {
		return Entry{}, err
	}
	if int64(len(raw)) > s.maxBytes || s.maxCount < 1 {
		return Entry{}, ErrTooLarge
	}
	id := ID(raw)
	entry := Describe(id, g)
	dir, err := s.open(!s.marked, true)
	if s.marked && errors.Is(err, os.ErrNotExist) {
		return Entry{}, ErrUnmarked
	}
	if err != nil {
		return Entry{}, err
	}
	defer unlockDirectory(dir)
	if s.marked {
		if err := s.checkMarker(); errors.Is(err, os.ErrNotExist) {
			return Entry{}, ErrUnmarked
		} else if err != nil {
			return Entry{}, err
		}
	}
	name := snapshotName(id)
	path := filepath.Join(s.dir, name)
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return Entry{}, err
	case !recordFile(info):
		return Entry{}, ErrUnsafe
	default:
		if _, loadErr := s.readRecord(id, info); loadErr == nil {
			return entry, s.prune(dir, name)
		}
		// The fixed boot-local cache may repair one of its records. In an
		// operator-selected store a digest-shaped name alone grants no ownership.
		if s.marked {
			return Entry{}, ErrCorrupt
		}
	}
	if err := publish(s.dir, path, raw, !s.marked); err != nil {
		return Entry{}, err
	}
	return entry, s.prune(dir, name)
}

func publish(dir, path string, raw []byte, replace bool) error {
	pending := filepath.Join(dir, pendingRecord)
	if info, err := os.Lstat(pending); err == nil {
		if !recordFile(info) {
			return ErrUnsafe
		}
		if err := os.Remove(pending); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	temp, err := os.OpenFile(pending, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	defer temp.Close()
	if _, err := temp.Write(raw); err != nil {
		return err
	}
	if err := temp.Sync(); err != nil {
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if replace {
		return os.Rename(temp.Name(), path)
	}
	return safeio.RenameNew(temp.Name(), path)
}

func (s *Store) prune(dir *os.File, active string) error {
	records, _, err := s.records(dir)
	if err != nil {
		return err
	}
	count, remaining := s.maxCount, s.maxBytes
	found := false
	for _, r := range records {
		if r.name == active {
			if r.entry.ID == "" {
				return ErrCorrupt
			}
			found = true
			count--
			remaining -= r.info.Size()
			break
		}
	}
	if !found {
		return ErrCorrupt
	}
	for _, r := range records {
		if r.name == active || s.marked && r.entry.ID == "" {
			continue
		}
		if count > 0 && r.info.Size() <= remaining {
			count--
			remaining -= r.info.Size()
			continue
		}
		path := filepath.Join(s.dir, r.name)
		info, err := os.Lstat(path)
		if err != nil || !recordFile(info) || !os.SameFile(r.info, info) {
			return ErrUnsafe
		}
		if err := os.Remove(path); err != nil {
			return err
		}
	}
	return syncDirectory(dir)
}
