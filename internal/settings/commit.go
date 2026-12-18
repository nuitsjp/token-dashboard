package settings

import (
	"crypto/sha256"
	"encoding/json"
	"reflect"

	"token-monitor-turzx/internal/fault"
)

// Commit carries the validated file with DPAPI-encrypted credentials. It is a
// local process boundary, not part of the WebView or Hub configuration API.
type Commit struct {
	Base [sha256.Size]byte
	Data []byte
}

func fingerprint(saved file) ([sha256.Size]byte, error) {
	data, err := json.Marshal(saved)
	return sha256.Sum256(data), err
}

// RouteWrites switches the writer between complete settings transactions.
func RouteWrites(s *Service, commit func(Commit) error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.commit = commit
	s.cacheValid, s.awayKnown = false, false
}

// PreserveIdentity persists IDs that may so far exist only in this desktop
// process. Preserve the effective roles of a read-only Hub connection, too.
func PreserveIdentity(s *Service) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	saved, _, err := s.read()
	if err != nil {
		return err
	}
	if saved.Roles != nil && saved.Roles.NodeID != "" && saved.Roles.HubID != "" {
		return nil
	}
	view := s.rolesViewOf(saved, rolesSecrets{})
	if saved.Roles == nil {
		saved.Roles = &storedRoles{CollectorEnabled: &view.CollectorEnabled}
	}
	saved.Roles.NodeID = view.NodeID
	saved.Roles.HubID = view.HubID
	return s.write(saved)
}

// ApplyCommit serializes desktop edits with Hub-originated edits on the same
// lock. A stale desktop must reload rather than overwrite a concurrent edit.
func ApplyCommit(s *Service, change Commit) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, before, err := s.read()
	if err != nil {
		return err
	}
	base, err := fingerprint(current)
	if err != nil {
		return err
	}
	if base != change.Base {
		return fault.New("SETTINGS_CHANGED", "Settings changed on this PC. Reload and try again.")
	}
	next, after, err := s.decode(change.Data)
	if err != nil {
		return err
	}
	oldSecrets, err := s.readRolesSecrets(current)
	if err != nil {
		return err
	}
	newSecrets, err := s.readRolesSecrets(next)
	if err != nil {
		return err
	}
	if err := s.write(next); err != nil {
		return err
	}
	s.generation++
	s.awayKnown = false
	if current.Source != next.Source || (next.Source == "Hub" && before != after) ||
		!reflect.DeepEqual(current.Roles, next.Roles) || oldSecrets != newSecrets {
		if s.OnSaved != nil {
			s.OnSaved()
		}
	}
	return nil
}
