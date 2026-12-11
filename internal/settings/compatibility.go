package settings

import (
	"token-monitor-turzx/internal/display"
	"token-monitor-turzx/internal/fault"
	"token-monitor-turzx/internal/turzx"
)

// compatibleStyle chooses the agreed default only when a known output rejects the current size.
func (s *Service) compatibleStyle(saved file, devices []turzx.Device) (file, error) {
	target := targetID(saved, devices)
	profile, known := turzx.ProfileForID(target)
	current, exists := s.themes[themeID(saved.LimitStyle)]
	if !known || !exists || profile.Supports(current.Width, current.Height) {
		return saved, nil
	}
	id := defaultStyle(target)
	theme, exists := s.themes[id]
	if !exists || !profile.Supports(theme.Width, theme.Height) {
		return saved, fault.New("STYLE_UNAVAILABLE", "The default style for this output is unavailable.")
	}
	saved.LimitStyle = id
	return saved, nil
}

func defaultStyle(target string) string {
	if profile, known := turzx.ProfileForID(target); known && profile.Model == "turzx-35-reva" {
		return "gauges-35-landscape"
	}
	return "gauges"
}

// RecoverStyle validates the replacement before saving it. The settings lock keeps
// a conflicting save or removal from taking effect while recovery is in progress.
func RecoverStyle(s *Service, failed display.Configuration, failure *display.StyleFailure, validate func(display.Configuration) error) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := failed.Theme.ID
	if id == "" || s.catalog == nil || s.builtins[id].ID != "" || failed.Generation != s.generation {
		return false, nil
	}
	saved, _, err := s.read()
	if err != nil || themeID(saved.LimitStyle) != id {
		return false, err
	}
	devices, err := s.list()
	if err != nil || targetID(saved, devices) != failed.TargetID {
		return false, err
	}
	theme := s.builtins[defaultStyle(failed.TargetID)]
	reason := "The selected style could not be rendered"
	if failure.Loading {
		reason = "The selected style could not be loaded"
	}
	if theme.ID == "" {
		err = fault.New("STYLE_UNAVAILABLE", "The default style is unavailable.")
	} else {
		err = validate(s.configuration(saved, devices, theme))
	}
	if err == nil {
		saved.LimitStyle = theme.ID
		err = s.write(saved)
	}
	if err != nil {
		notice := reason + ". Could not switch to the default style."
		if s.styleNotice != notice {
			s.styleNotice = notice
			s.styleRecovered = false
			if s.OnStyleNotice != nil {
				s.OnStyleNotice()
			}
		}
		return false, err
	}
	s.styleNotice = reason
	s.styleRecovered = true
	s.generation++
	if s.OnDisplaySaved != nil {
		s.OnDisplaySaved()
	}
	return true, nil
}

// reconcileStyle commits a correction before changing the generation or notifying rendering.
// The caller holds the settings lock.
func (s *Service) reconcileStyle(saved file, devices []turzx.Device) (file, error) {
	next, err := s.compatibleStyle(saved, devices)
	if err != nil || next.LimitStyle == saved.LimitStyle {
		return saved, err
	}
	if err := s.write(next); err != nil {
		return saved, err
	}
	s.generation++
	if s.OnDisplaySaved != nil {
		s.OnDisplaySaved()
	}
	return next, nil
}
