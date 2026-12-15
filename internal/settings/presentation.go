package settings

import (
	"fmt"
	"slices"
	"strings"

	"token-monitor-turzx/internal/display"
	"token-monitor-turzx/internal/fault"
	"token-monitor-turzx/internal/turzx"
)

// ConfigureDisplay binds the available styles to the normal disk-backed settings service.
func ConfigureDisplay(s *Service, themes map[string]display.Theme) {
	s.builtins, s.themes, s.generation = themes, themes, 1
}

// ConfigureCatalog supplies committed external definitions using the same selection lock.
func ConfigureCatalog(s *Service, catalog func(string) (map[string]display.Theme, error)) {
	s.catalog = catalog
}

func (s *Service) loadThemes(selected string) error {
	if s.catalog == nil {
		return nil
	}
	themes, err := s.catalog(selected)
	if err == nil {
		s.themes = themes
	}
	return err
}

// DeleteStyle serializes the selection check and disk removal with Save.
// The removal callback takes the style lock after this settings lock.
func DeleteStyle(s *Service, id string, remove func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	saved, _, err := s.read()
	if err != nil {
		return err
	}
	if strings.EqualFold(themeID(saved.LimitStyle), id) {
		return fault.New("IN_USE", "Switch to another style before deleting.")
	}
	return remove()
}

// PreviewConfiguration reads the requested style independently of the active output.
func PreviewConfiguration(s *Service, id string) (display.Configuration, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	saved, _, err := s.read()
	if err != nil {
		return display.Configuration{}, err
	}
	if err := s.loadThemes(""); err != nil {
		return display.Configuration{}, err
	}
	theme, exists := s.themes[id]
	if !exists {
		return display.Configuration{}, fault.New("STYLE_UNAVAILABLE", "This style is unavailable.")
	}
	return display.Configuration{Theme: theme, Presentation: *presentationOf(saved)}, nil
}

func presentationOf(saved file) *display.Presentation {
	if saved.Presentation == nil {
		return &display.Presentation{Services: map[string]map[string]display.ServiceContent{}}
	}
	return display.ClonePresentation(saved.Presentation)
}

func mergePresentation(saved, requested *display.Presentation) *display.Presentation {
	next := presentationOf(file{Presentation: saved})
	next.Reverse180, next.BlankOnUpdate, next.SkipFull5h = requested.Reverse180, requested.BlankOnUpdate, requested.SkipFull5h
	for source, services := range requested.Services {
		if next.Services[source] == nil {
			next.Services[source] = map[string]display.ServiceContent{}
		}
		for id, value := range services {
			next.Services[source][id] = value
		}
	}
	return next
}

// DisplayConfiguration snapshots selection and current transport target under the settings lock.
func DisplayConfiguration(s *Service) (display.Configuration, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	saved, _, err := s.read()
	if err != nil {
		return display.Configuration{}, err
	}
	devices, err := s.list()
	if err != nil {
		return display.Configuration{}, err
	}
	id := themeID(saved.LimitStyle)
	if err := s.loadThemes(id); err != nil {
		if fault.Public(err).Code == "STYLE_UNAVAILABLE" {
			return s.unavailableConfiguration(saved, devices, err)
		}
		return display.Configuration{}, err
	}
	saved, err = s.reconcileStyle(saved, devices)
	if err != nil {
		return display.Configuration{}, err
	}
	theme, exists := s.themes[themeID(saved.LimitStyle)]
	if !exists {
		return s.unavailableConfiguration(saved, devices, fault.New("STYLE_UNAVAILABLE", "The selected style is unavailable."))
	}
	return s.configuration(saved, devices, theme), nil
}

func (s *Service) unavailableConfiguration(saved file, devices []turzx.Device, err error) (display.Configuration, error) {
	id := themeID(saved.LimitStyle)
	if s.catalog != nil && s.builtins[id].ID == "" {
		err = &display.StyleFailure{Loading: true, Cause: err}
	}
	return s.configuration(saved, devices, display.Theme{ID: id}), err
}

func (s *Service) configuration(saved file, devices []turzx.Device, theme display.Theme) display.Configuration {
	target := targetID(saved, devices)
	connected := slices.ContainsFunc(devices, func(d turzx.Device) bool { return d.ID == target })
	cycle, seconds := saved.Cycle, cycleSecondsOf(saved)
	if theme.ServiceLayout() {
		cycle, seconds = true, serviceCycleSecondsOf(saved)
	}
	return display.Configuration{Theme: theme, Presentation: *presentationOf(saved), Source: saved.Source, Cycle: cycle, CycleSeconds: seconds, Generation: s.generation, TargetID: target, TargetConnected: connected}
}

func (s *Service) view(saved file, conn connection, devices []turzx.Device) View {
	view := viewOf(saved, conn, devices)
	rolesSec, _ := s.readRolesSecrets(saved)
	view.Roles = s.rolesViewOf(saved, rolesSec)
	// Existing configurations may already point both roles at the same Hub.
	if saved.Roles != nil && saved.Roles.UpstreamURL != "" {
		view.Roles.UseDisplayHub = saved.Roles.UpstreamURL == conn.URL
	}
	view.Widget = widgetOf(saved)
	view.Notifications = notificationsOf(saved)
	if s.themes == nil {
		return view
	}
	view.Presentation = presentationOf(saved)
	view.Generation = s.generation
	view.LimitStyle = themeID(saved.LimitStyle)
	for _, theme := range s.themes {
		view.Themes = append(view.Themes, theme)
	}
	slices.SortFunc(view.Themes, func(a, b display.Theme) int {
		rank := func(t display.Theme) int {
			if t.ID == "gauges" {
				return 0
			}
			if t.ID == "bars" {
				return 1
			}
			return 2
		}
		if rank(a) != rank(b) {
			return rank(a) - rank(b)
		}
		return strings.Compare(a.Name, b.Name)
	})
	target := targetID(saved, devices)
	view.CompatibleThemeIDs = []string{}
	for _, theme := range view.Themes {
		if supportsTheme(target, theme) {
			view.CompatibleThemeIDs = append(view.CompatibleThemeIDs, theme.ID)
		}
	}
	if _, known := turzx.ProfileForID(target); target != "" && !known {
		view.OutputWarning = "Cannot identify the selected output. USB output is paused."
	} else if theme, ok := s.themes[view.LimitStyle]; ok && !supportsTheme(target, theme) {
		view.OutputWarning = "Selected style size is not supported by this output. USB output is paused."
	}
	notice := s.styleNotice
	if s.styleRecovered {
		notice = fmt.Sprintf("%s. Switched to %s.", notice, s.themes[view.LimitStyle].Name)
	}
	view.OutputWarning = strings.TrimSpace(notice + " " + view.OutputWarning)
	return view
}

func targetID(saved file, devices []turzx.Device) string {
	if saved.DisplayID != "" || len(devices) == 0 {
		return saved.DisplayID
	}
	return slices.MinFunc(devices, func(a, b turzx.Device) int { return strings.Compare(a.ID, b.ID) }).ID
}

func themeID(style string) string {
	switch style {
	case "", "Gauges":
		return "gauges"
	case "Bars":
		return "bars"
	default:
		return style
	}
}

func supportsTheme(target string, theme display.Theme) bool {
	if target == "" {
		return true // Automatic without a connected output permits preview configuration.
	}
	profile, known := turzx.ProfileForID(target)
	return known && profile.Supports(theme.Width, theme.Height)
}
