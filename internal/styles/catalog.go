package styles

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"

	"token-monitor-turzx/internal/display"
	"token-monitor-turzx/internal/fault"
)

type stamp struct {
	size     int64
	modified time.Time
}

type definition struct {
	manifest    manifest
	files       map[string]stamp
	unavailable bool
}

// Configure wires the immutable built-ins, selection lock, and post-commit notification.
// It is not a bound method and must be called before serving requests.
func Configure(s *Service, builtins map[string]display.Theme, guard func(string, func() error) error, changed func()) {
	s.builtins, s.guardDelete, s.changed = maps.Clone(builtins), guard, changed
}

// ConfigureValidator registers validation for imported and restored themes.
func ConfigureValidator(s *Service, validate func(map[string][]byte) error) {
	s.validate = validate
}

// ReadFiles returns the raw files of one stored external style for the Go resvg renderer.
func ReadFiles(s *Service, id string) (map[string][]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadDefinitions(); err != nil {
		return nil, err
	}
	definition, ok := s.definitions[id]
	if !ok {
		return nil, unavailable()
	}
	dir := filepath.Join(s.dir, id)
	if err := definition.check(dir); err != nil {
		return nil, unavailable()
	}
	return readRawTree(dir)
}

func unavailable() error {
	return fault.New("STYLE_UNAVAILABLE", "The selected style is unavailable. USB output is paused.")
}

// Catalog snapshots usable metadata. Cached internal copies are checked by file
// metadata without rereading their contents during configuration polling.
func Catalog(s *Service, selected string) (map[string]display.Theme, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadDefinitions(); err != nil {
		return nil, err
	}
	themes := maps.Clone(s.builtins)
	if themes == nil {
		themes = map[string]display.Theme{}
	}
	for id, item := range s.definitions {
		if item.check(filepath.Join(s.dir, id)) != nil {
			continue
		}
		m := item.manifest
		themes[id] = display.Theme{ID: id, Name: m.Name, Width: m.Width, Height: m.Height, DataLayout: m.DataLayout}
	}
	if _, exists := themes[selected]; selected != "" && !exists {
		return nil, unavailable()
	}
	return themes, nil
}

func (s *Service) loadDefinitions() error {
	if s.definitions != nil {
		return nil
	}
	entries, err := os.ReadDir(s.dir)
	if os.IsNotExist(err) {
		s.definitions = map[string]definition{}
		return nil
	}
	if err != nil {
		return s.copyFailed(err)
	}
	next := map[string]definition{}
	for _, entry := range entries {
		id := entry.Name()
		if !entry.IsDir() || !oneDirectoryName(id) || s.builtinID(id) {
			continue
		}
		dir := filepath.Join(s.dir, id)
		item, err := s.restoreDefinition(dir, id)
		if err != nil {
			if s.logger != nil {
				s.logger.Warn("stored_style_unavailable", "id", id, "cause", err)
			}
		}
		next[id] = item
	}
	s.definitions = next
	return nil
}

func (s *Service) builtinID(id string) bool {
	for builtin := range s.builtins {
		if strings.EqualFold(builtin, id) {
			return true
		}
	}
	return false
}

func (s *Service) restoreDefinition(dir, id string) (definition, error) {
	m, err := readManifest(dir)
	name := strings.TrimSpace(m.Name)
	if name == "" {
		name = id
	}
	unreadable := definition{manifest: manifest{ID: id, Name: name}, unavailable: true}
	if err != nil {
		return unreadable, err
	}
	if m.ID != id {
		return unreadable, invalid()
	}
	item, err := inspectDefinition(dir, m)
	if err != nil {
		return unreadable, err
	}
	if s.validate != nil {
		files, err := readRawTree(dir)
		if err != nil {
			return unreadable, err
		}
		if err := s.validate(files); err != nil {
			return unreadable, err
		}
		if err := item.check(dir); err != nil {
			return unreadable, err
		}
	}
	return item, nil
}

func inspectDefinition(dir string, m manifest) (definition, error) {
	item := definition{manifest: m, files: map[string]stamp{}}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return os.ErrInvalid
		}
		relative, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		item.files[relative] = stamp{size: info.Size(), modified: info.ModTime()}
		return nil
	})
	return item, err
}

func (d definition) check(dir string) error {
	if d.unavailable {
		return os.ErrInvalid
	}
	for relative, before := range d.files {
		info, err := os.Stat(filepath.Join(dir, relative))
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || before.size != info.Size() || !before.modified.Equal(info.ModTime()) {
			return os.ErrInvalid
		}
	}
	return nil
}
