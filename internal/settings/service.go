// Package settings owns the usage source, Hub connection, and TURZX display selection.
package settings

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"token-monitor-turzx/internal/display"
	"token-monitor-turzx/internal/fault"
	"token-monitor-turzx/internal/hubinvite"
	"token-monitor-turzx/internal/hubwire"
	"token-monitor-turzx/internal/turzx"
)

// Display is a TURZX device that can be selected as the output.
type Display struct {
	DeviceID  string `json:"deviceID"`
	Name      string `json:"name"`
	Connected bool   `json:"connected"`
}

// View never contains the token itself, only whether one is saved.
type View struct {
	Source   string `json:"source"`
	URL      string `json:"url"`
	TokenSet bool   `json:"tokenSet"`
	// DisplayID is empty when the first connected display is used automatically.
	DisplayID string    `json:"displayID"`
	Displays  []Display `json:"displays"`
	// LimitStyle is the selected style ID.
	LimitStyle string `json:"limitStyle"`
	// Cycle and CycleSeconds apply to the large display layouts.
	Cycle               bool `json:"cycle"`
	CycleSeconds        int  `json:"cycleSeconds"`
	ServiceCycleSeconds int  `json:"serviceCycleSeconds"`
	// AwayMinutes is how long without input counts as away from the PC.
	AwayMinutes        int                   `json:"awayMinutes"`
	ScreenProtection   bool                  `json:"screenProtection"`
	Presentation       *display.Presentation `json:"presentation"`
	Themes             []display.Theme       `json:"themes"`
	CompatibleThemeIDs []string              `json:"compatibleThemeIDs"`
	Generation         uint64                `json:"generation"`
	OutputWarning      string                `json:"outputWarning"`
	Roles              RolesView             `json:"roles"`
	Widget             WidgetConfig          `json:"widget"`
	Notifications      NotificationConfig    `json:"notifications"`
}

// Bounds and default of the time without input that counts as away, in minutes.
const (
	MinAwayMinutes     = 1
	MaxAwayMinutes     = 240
	DefaultAwayMinutes = 10
)

// Bounds and default of the time each page stays, in seconds.
const (
	MinCycleSeconds     = 5
	MaxCycleSeconds     = 3600
	DefaultCycleSeconds = 10
)

type SaveRequest struct {
	Source string `json:"source"`
	URL    string `json:"url"`
	// An empty token keeps the saved one.
	Token     string `json:"token"`
	DisplayID string `json:"displayID"`
	// An empty LimitStyle keeps the current one.
	LimitStyle string `json:"limitStyle"`
	// A nil Cycle and a zero CycleSeconds keep the current values.
	Cycle        *bool `json:"cycle"`
	CycleSeconds int   `json:"cycleSeconds"`
	// A zero ServiceCycleSeconds keeps the current 3.5-inch interval.
	ServiceCycleSeconds int   `json:"serviceCycleSeconds"`
	ScreenProtection    *bool `json:"screenProtection,omitempty"`
	// A zero AwayMinutes keeps the current value.
	AwayMinutes   int                   `json:"awayMinutes"`
	Presentation  *display.Presentation `json:"presentation"`
	Roles         *RolesSave            `json:"roles,omitempty"`
	Widget        *WidgetConfig         `json:"widget,omitempty"`
	Notifications *NotificationConfig   `json:"notifications,omitempty"`
}

// file is the on-disk format described in docs/design/data.md.
type file struct {
	Source      string `json:"source"`
	Connection  string `json:"connection,omitempty"`
	DisplayID   string `json:"displayID"`
	DisplayName string `json:"displayName"`
	// LimitStyle accepts existing Gauges/Bars values and style IDs.
	LimitStyle string `json:"limitStyle,omitempty"`
	// HiddenLimits are the keys of the windows that are not drawn; absent means all are drawn.
	HiddenLimits       []string `json:"hiddenLimits,omitempty"`
	WidgetHiddenLimits []string `json:"widgetHiddenLimits,omitempty"`
	// Cycle absent means false; CycleSeconds absent means DefaultCycleSeconds.
	Cycle        bool `json:"cycle,omitempty"`
	CycleSeconds int  `json:"cycleSeconds,omitempty"`
	// ServiceCycleSeconds is shared by the service display layouts, independent of CycleSeconds.
	ServiceCycleSeconds int   `json:"serviceCycleSeconds,omitempty"`
	ScreenProtection    *bool `json:"screenProtection,omitempty"`
	// AwayMinutes absent means DefaultAwayMinutes.
	AwayMinutes   int                   `json:"awayMinutes,omitempty"`
	Presentation  *display.Presentation `json:"presentation,omitempty"`
	Roles         *storedRoles          `json:"roles,omitempty"`
	RolesSecrets  string                `json:"rolesSecrets,omitempty"`
	Widget        *WidgetConfig         `json:"widget,omitempty"`
	Notifications *NotificationConfig   `json:"notifications,omitempty"`
}

type connection struct {
	URL   string `json:"url"`
	Token string `json:"token"`
}

type Service struct {
	Firewall       func(port uint16, profiles int, apply bool) (string, bool)
	WriteClipboard func(string) bool
	mu             sync.Mutex
	path           string
	commit         func(Commit) error
	nodeID, hubID  string
	entropy        []byte
	list           func() ([]turzx.Device, error)
	logger         *slog.Logger
	// OnSaved hands the new settings to the processes that depend on them. It must not block.
	OnSaved func()
	// OnDisplaySaved tells the display that the style or the cycling changed. It must not block.
	OnDisplaySaved func()
	// OnRolesSaved tells the runtime that Collector/Built-in Hub/Upstream settings changed.
	OnRolesSaved func()
	// OnWidgetSaved tells the desktop shell to open, close, or update the mini widget window.
	OnWidgetSaved func()
	// OnNotificationsSaved tells the alert engine that notification rules changed.
	OnNotificationsSaved func()
	// OnStyleNotice refreshes the UI when recovery fails without a settings change. It must not block.
	OnStyleNotice func()

	// awayMinutes is the saved value once it is known, so the presence watcher need not read the file
	// every second.
	awayKnown      bool
	awayMinutes    int
	themes         map[string]display.Theme
	builtins       map[string]display.Theme
	styleNotice    string
	styleRecovered bool
	generation     uint64
	catalog        func(string) (map[string]display.Theme, error)

	// Cached parsed settings keyed by file size/mtime to avoid repeated disk reads and DPAPI calls.
	cacheValid    bool
	cacheExists   bool
	cacheSize     int64
	cacheModTime  time.Time
	cachedFile    file
	cachedConn    connection
	cachedConnSet bool
}

func New(path, appID string, list func() ([]turzx.Device, error), logger *slog.Logger) *Service {
	return &Service{path: path, nodeID: hubwire.NewRoleID(), hubID: hubwire.NewRoleID(), entropy: []byte(appID), list: list, logger: logger}
}

func (s *Service) Get() (view View, err error) {
	defer func() { err = fault.Boundary(s.logger, "settings.get", err) }()
	s.mu.Lock()
	defer s.mu.Unlock()
	saved, conn, err := s.read()
	if err != nil {
		return View{}, err
	}
	// Keep the saved ID and usable choices visible even if recovery could not be saved.
	if err := s.loadThemes(""); err != nil {
		return View{}, err
	}
	devices, err := s.list()
	if err != nil {
		return View{}, err
	}
	saved, err = s.reconcileStyle(saved, devices)
	if err != nil {
		return View{}, err
	}
	return s.view(saved, conn, devices), nil
}

// styleOf is the saved style: Bars when saved so, otherwise Gauges.
func styleOf(saved file) string {
	if saved.LimitStyle == "Bars" {
		return "Bars"
	}
	return "Gauges"
}

// cycleSecondsOf is the saved time each page stays; a missing or out-of-range value means the default.
func cycleSecondsOf(saved file) int {
	if saved.CycleSeconds < MinCycleSeconds || saved.CycleSeconds > MaxCycleSeconds {
		return DefaultCycleSeconds
	}
	return saved.CycleSeconds
}

func serviceCycleSecondsOf(saved file) int {
	if saved.ServiceCycleSeconds < MinCycleSeconds || saved.ServiceCycleSeconds > MaxCycleSeconds {
		return DefaultCycleSeconds
	}
	return saved.ServiceCycleSeconds
}

func screenProtectionOf(saved file) bool {
	return saved.ScreenProtection == nil || *saved.ScreenProtection
}

func idleMinutesOf(saved file) int {
	if !screenProtectionOf(saved) {
		return 0
	}
	return awayMinutesOf(saved)
}

// awayMinutesOf is the saved time without input that counts as away; a missing or out-of-range value
// means the default.
func awayMinutesOf(saved file) int {
	if saved.AwayMinutes < MinAwayMinutes || saved.AwayMinutes > MaxAwayMinutes {
		return DefaultAwayMinutes
	}
	return saved.AwayMinutes
}

func (s *Service) Save(req SaveRequest) (view View, err error) {
	defer func() { err = fault.Boundary(s.logger, "settings.save", err) }()
	s.mu.Lock()
	defer s.mu.Unlock()
	saved, conn, err := s.read()
	if err != nil {
		return View{}, err
	}
	if err := s.loadThemes(""); err != nil {
		return View{}, err
	}
	before := conn
	devices, err := s.list()
	if err != nil {
		return View{}, err
	}
	fields := map[string]string{}
	if req.LimitStyle != "" && req.LimitStyle != "Gauges" && req.LimitStyle != "Bars" && s.themes[req.LimitStyle].ID == "" {
		fields["limitStyle"] = "Choose Gauges or Bars."
	}
	if req.Presentation != nil {
		if err := display.ValidatePresentation(req.Presentation); err != nil {
			fields["presentation"] = err.Error()
		}
	}
	if req.CycleSeconds != 0 && (req.CycleSeconds < MinCycleSeconds || req.CycleSeconds > MaxCycleSeconds) {
		fields["cycleSeconds"] = fmt.Sprintf("Enter %d to %d seconds.", MinCycleSeconds, MaxCycleSeconds)
	}
	if req.ServiceCycleSeconds != 0 && (req.ServiceCycleSeconds < MinCycleSeconds || req.ServiceCycleSeconds > MaxCycleSeconds) {
		fields["serviceCycleSeconds"] = fmt.Sprintf("Enter %d to %d seconds.", MinCycleSeconds, MaxCycleSeconds)
	}
	if req.AwayMinutes != 0 && (req.AwayMinutes < MinAwayMinutes || req.AwayMinutes > MaxAwayMinutes) {
		fields["awayMinutes"] = fmt.Sprintf("Enter %d to %d minutes.", MinAwayMinutes, MaxAwayMinutes)
	}
	next := file{Source: req.Source, Connection: saved.Connection, DisplayID: req.DisplayID, LimitStyle: saved.LimitStyle, HiddenLimits: saved.HiddenLimits, WidgetHiddenLimits: saved.WidgetHiddenLimits,
		Cycle: saved.Cycle, CycleSeconds: saved.CycleSeconds, ServiceCycleSeconds: saved.ServiceCycleSeconds, AwayMinutes: saved.AwayMinutes, ScreenProtection: saved.ScreenProtection, Presentation: display.ClonePresentation(saved.Presentation),
		Roles: saved.Roles, RolesSecrets: saved.RolesSecrets, Widget: saved.Widget, Notifications: saved.Notifications}
	prevRolesSec, err := s.readRolesSecrets(saved)
	if err != nil {
		return View{}, fault.New("SETTINGS_UNREADABLE", "The saved role settings cannot be read.")
	}
	conn, nextRolesSec, err := s.prepareConnection(req, saved, &next, conn, prevRolesSec, fields)
	if err != nil {
		return View{}, err
	}
	if req.Widget != nil {
		w := *req.Widget
		// The native window owns its position. A WebView may still have the
		// coordinates from before the last drag when it saves a tab change.
		current := widgetOf(saved)
		w.X, w.Y = current.X, current.Y
		w.Width, w.Height = current.Width, current.Height
		if w.View == "" {
			w.View = defaultWidget().View
		}
		if !validWidgetView(w.View) {
			fields["widget.view"] = "Choose usage, limits, or devices."
		} else {
			next.Widget = &w
		}
	}
	if req.Notifications != nil {
		n := *req.Notifications
		if n.LimitWarnPercent < 1 || n.LimitWarnPercent > 99 {
			fields["notifications.limitWarnPercent"] = "Enter 1 to 99."
		}
		if n.LimitCriticalPercent < 1 || n.LimitCriticalPercent > 99 {
			fields["notifications.limitCriticalPercent"] = "Enter 1 to 99."
		}
		if n.DailyCostLimitUSD < 0 {
			fields["notifications.dailyCostLimitUsd"] = "Enter 0 or greater."
		}
		if n.NodeOfflineMinutes < 0 || n.NodeOfflineMinutes > 1440 {
			fields["notifications.nodeOfflineMinutes"] = "Enter 0 to 1440 minutes."
		}
		next.Notifications = &n
	}
	if req.ScreenProtection != nil {
		next.ScreenProtection = req.ScreenProtection
	}
	if req.AwayMinutes != 0 {
		next.AwayMinutes = req.AwayMinutes
	}
	if req.Cycle != nil {
		next.Cycle = *req.Cycle
	}
	if req.CycleSeconds != 0 {
		next.CycleSeconds = req.CycleSeconds
	}
	if req.ServiceCycleSeconds != 0 {
		next.ServiceCycleSeconds = req.ServiceCycleSeconds
	}
	if req.LimitStyle != "" {
		if s.themes == nil {
			next.LimitStyle = req.LimitStyle
		} else if themeID(req.LimitStyle) != themeID(saved.LimitStyle) {
			next.LimitStyle = themeID(req.LimitStyle)
		}
	}
	if req.DisplayID != "" {
		if i := slices.IndexFunc(devices, func(d turzx.Device) bool { return d.ID == req.DisplayID }); i >= 0 {
			next.DisplayName = devices[i].Name
		} else if req.DisplayID == saved.DisplayID {
			next.DisplayName = saved.DisplayName
		} else {
			fields["displayID"] = "The selected display is not available."
		}
	}
	if s.themes != nil && req.LimitStyle != "" {
		id := themeID(req.LimitStyle)
		_, exists := s.themes[id]
		if !exists {
			fields["limitStyle"] = "Choose a display style."
		}
	}
	if len(fields) > 0 {
		return View{}, fault.Validation(fields)
	}
	if err := s.loadThemes(themeID(next.LimitStyle)); err != nil {
		return View{}, err
	}
	next, err = s.compatibleStyle(next, devices)
	if err != nil {
		return View{}, err
	}
	if req.Presentation != nil {
		next.Presentation = mergePresentation(saved.Presentation, req.Presentation)
	}
	if err := s.write(next); err != nil {
		return View{}, err
	}
	if next.LimitStyle != saved.LimitStyle {
		s.styleNotice = ""
		s.styleRecovered = false
	}
	presentationChanged := !reflect.DeepEqual(next.Presentation, saved.Presentation)
	rolesChanged := !reflect.DeepEqual(next.Roles, saved.Roles) || nextRolesSec != prevRolesSec
	widgetChanged := !reflect.DeepEqual(widgetOf(next), widgetOf(saved))
	notificationsChanged := !reflect.DeepEqual(notificationsOf(next), notificationsOf(saved))
	s.generation++
	s.awayKnown, s.awayMinutes = true, idleMinutesOf(next)
	s.logger.Info("settings_saved")
	// The source is read again only when the source or the connection changed. A new display or style
	// must not interrupt reading, which would blank the image until the next usage arrives.
	if s.OnSaved != nil && (next.Source != saved.Source || (next.Source == "Hub" && conn != before)) {
		s.OnSaved()
	}
	if rolesChanged && s.OnRolesSaved != nil {
		s.OnRolesSaved()
	}
	if widgetChanged && s.OnWidgetSaved != nil {
		s.OnWidgetSaved()
	}
	if notificationsChanged && s.OnNotificationsSaved != nil {
		s.OnNotificationsSaved()
	}
	if (styleOf(next) != styleOf(saved) || next.Cycle != saved.Cycle || cycleSecondsOf(next) != cycleSecondsOf(saved) || serviceCycleSecondsOf(next) != serviceCycleSecondsOf(saved) || s.themes != nil && (themeID(next.LimitStyle) != themeID(saved.LimitStyle) || presentationChanged || next.DisplayID != saved.DisplayID)) && s.OnDisplaySaved != nil {
		s.OnDisplaySaved()
	}
	return s.view(next, conn, devices), nil
}

func (s *Service) read() (file, connection, error) {
	info, statErr := os.Stat(s.path)
	if errors.Is(statErr, fs.ErrNotExist) {
		s.cacheValid, s.cacheExists = true, false
		s.cachedFile = file{Source: "Local"}
		s.cachedConn = connection{}
		s.cachedConnSet = true
		return s.cachedFile, s.cachedConn, nil
	}
	if statErr != nil {
		return file{}, connection{}, statErr
	}
	if s.cacheValid && s.cacheExists && s.cacheSize == info.Size() && s.cacheModTime.Equal(info.ModTime()) && s.cachedConnSet {
		return cloneFile(s.cachedFile), s.cachedConn, nil
	}
	var saved file
	var conn connection
	data, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		s.cacheValid = false
		s.cachedFile = file{Source: "Local"}
		return s.cachedFile, conn, nil
	}
	if err != nil {
		return saved, conn, err
	}
	saved, conn, err = s.decode(data)
	if err != nil {
		return saved, conn, err
	}
	s.storeCache(info, saved, conn, true)
	return cloneFile(saved), conn, nil
}

func (s *Service) decode(data []byte) (file, connection, error) {
	var saved file
	var conn connection
	unreadable := fault.New("SETTINGS_UNREADABLE", "The saved settings cannot be read. They may belong to another PC.")
	if err := json.Unmarshal(data, &saved); err != nil {
		return saved, conn, unreadable
	}
	if saved.Presentation != nil {
		if err := display.ValidatePresentation(saved.Presentation); err != nil {
			return saved, conn, unreadable
		}
	}
	if saved.Source == "" {
		saved.Source = "Local"
	} else if saved.Source != "Local" && saved.Source != "Hub" {
		return saved, conn, unreadable
	}
	if saved.Connection == "" {
		if saved.Source == "Hub" {
			return saved, conn, unreadable
		}
		return saved, conn, nil
	}
	sealed, err := base64.StdEncoding.DecodeString(saved.Connection)
	if err != nil {
		return saved, conn, unreadable
	}
	plain, err := unprotect(sealed, s.entropy)
	if err != nil {
		return saved, conn, unreadable
	}
	if err := json.Unmarshal(plain, &conn); err != nil {
		return saved, conn, unreadable
	}
	return saved, conn, nil
}

func (s *Service) storeCache(info fs.FileInfo, saved file, conn connection, connSet bool) {
	s.cacheValid = true
	s.cacheExists = true
	s.cacheSize = info.Size()
	s.cacheModTime = info.ModTime()
	s.cachedFile = cloneFile(saved)
	s.cachedConn = conn
	s.cachedConnSet = connSet
}

func cloneFile(in file) file {
	out := in
	out.WidgetHiddenLimits = slices.Clone(in.WidgetHiddenLimits)
	if in.HiddenLimits != nil {
		out.HiddenLimits = slices.Clone(in.HiddenLimits)
	}
	out.Presentation = display.ClonePresentation(in.Presentation)
	if in.Roles != nil {
		r := *in.Roles
		if r.DisplayEnabled != nil {
			v := *r.DisplayEnabled
			r.DisplayEnabled = &v
		}
		if r.CollectorEnabled != nil {
			v := *r.CollectorEnabled
			r.CollectorEnabled = &v
		}
		if r.CollectLimits != nil {
			v := *r.CollectLimits
			r.CollectLimits = &v
		}
		out.Roles = &r
	}
	if in.Widget != nil {
		w := *in.Widget
		if w.X != nil {
			v := *w.X
			w.X = &v
		}
		if w.Y != nil {
			v := *w.Y
			w.Y = &v
		}
		out.Widget = &w
	}
	if in.Notifications != nil {
		n := *in.Notifications
		out.Notifications = &n
	}
	return out
}

// write replaces the file only after the new content is fully on disk.
func (s *Service) write(saved file) error {
	data, err := json.MarshalIndent(saved, "", "  ")
	if err != nil {
		return err
	}
	if s.commit != nil {
		base, err := fingerprint(s.cachedFile)
		if err != nil {
			return err
		}
		s.cacheValid = false
		return s.commit(Commit{Base: base, Data: data})
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), "settings-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// Windows refuses to replace a file that another process has open at that moment, such as a virus
	// scanner or a reader of the file. The hold is short, so the replacement is tried a few times.
	var renameErr error
	for attempt := 0; attempt < 10; attempt++ {
		if renameErr = os.Rename(tmp.Name(), s.path); renameErr == nil {
			s.cacheValid = false
			return nil
		}
		time.Sleep(30 * time.Millisecond)
	}
	return renameErr
}

func viewOf(saved file, conn connection, devices []turzx.Device) View {
	displays := make([]Display, 0, len(devices)+1)
	for _, d := range devices {
		displays = append(displays, Display{DeviceID: d.ID, Name: d.Name, Connected: true})
	}
	// A selected display stays selectable while it is unplugged.
	if saved.DisplayID != "" && !slices.ContainsFunc(devices, func(d turzx.Device) bool { return d.ID == saved.DisplayID }) {
		displays = append(displays, Display{DeviceID: saved.DisplayID, Name: saved.DisplayName})
	}
	return View{Source: saved.Source, URL: conn.URL, TokenSet: conn.Token != "", DisplayID: saved.DisplayID, Displays: displays, LimitStyle: styleOf(saved), Cycle: saved.Cycle, CycleSeconds: cycleSecondsOf(saved), ServiceCycleSeconds: serviceCycleSecondsOf(saved), AwayMinutes: awayMinutesOf(saved), ScreenProtection: screenProtectionOf(saved)}
}

// CopyConnectionString keeps saved tokens out of WebView responses. Only share
// credentials belonging to the exact saved destination shown in the inspector.
func (s *Service) CopyConnectionString(local bool, address string, display bool) (err error) {
	defer func() { err = fault.Boundary(s.logger, "settings.copyConnectionString", err) }()
	s.mu.Lock()
	saved, conn, err := s.read()
	if err != nil {
		s.mu.Unlock()
		return err
	}
	sec, err := s.readRolesSecrets(saved)
	roles := s.rolesViewOf(saved, sec)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	var send, read string
	if local && roles.HubEnabled && slices.ContainsFunc(hubinvite.Addresses(roles.HubListen), func(a HubAddress) bool { return a.Address == address }) {
		send, read = sec.HubIngestToken, sec.HubReadToken
	} else if !local && roles.UpstreamEnabled && address == sec.UpstreamURL {
		send = sec.UpstreamToken
		if address == conn.URL {
			read = conn.Token
		}
	}
	value, err := hubinvite.ConnectionString(address, send, read, display)
	if err != nil {
		return err
	}
	if s.WriteClipboard == nil || !s.WriteClipboard(value) {
		return fault.New("CLIPBOARD_UNAVAILABLE", "Could not copy the connection string.")
	}
	return nil
}

// LimitStyle returns the saved style, Gauges when none is saved or the file cannot be read. It is a
// function, not a method, so Wails does not bind it.
func LimitStyle(s *Service) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	saved, _, err := s.read()
	if err != nil {
		return "Gauges"
	}
	return styleOf(saved)
}

// CycleSetting returns whether the pages cycle and how long each stays, off and the default when the
// file cannot be read. It is a function, not a method, so Wails does not bind it.
func CycleSetting(s *Service) (bool, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	saved, _, err := s.read()
	if err != nil {
		return false, DefaultCycleSeconds
	}
	return saved.Cycle, cycleSecondsOf(saved)
}

// AwayMinutesSetting returns the idle threshold in minutes, or zero when disabled.
func AwayMinutesSetting(s *Service) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.awayKnown {
		saved, _, err := s.read()
		if err != nil {
			return DefaultAwayMinutes
		}
		s.awayKnown, s.awayMinutes = true, idleMinutesOf(saved)
	}
	return s.awayMinutes
}

// HiddenLimits returns the saved keys of the windows that are not drawn. It is a function, not a
// method, so Wails does not bind it.
func HiddenLimits(s *Service) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	saved, _, err := s.read()
	return saved.HiddenLimits, err
}

// SetLimitsShown shows or hides the windows with the given keys. The other saved values, including the
// other windows, keep their state. It is a function, not a method, so Wails does not bind it.
func SetLimitsShown(s *Service, keys []string, shown bool) error {
	return s.setLimitsShown(keys, shown, false)
}

func WidgetHiddenLimits(s *Service) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	saved, _, err := s.read()
	return saved.WidgetHiddenLimits, err
}

func (s *Service) SetWidgetLimitsShown(keys []string, shown bool) error {
	return s.setLimitsShown(keys, shown, true)
}

func (s *Service) setLimitsShown(keys []string, shown, widget bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	saved, _, err := s.read()
	if err != nil {
		return err
	}
	target := &saved.HiddenLimits
	if widget {
		target = &saved.WidgetHiddenLimits
	}
	hidden := map[string]bool{}
	for _, k := range *target {
		hidden[k] = true
	}
	for _, k := range keys {
		if shown {
			delete(hidden, k)
		} else {
			hidden[k] = true
		}
	}
	*target = slices.Sorted(maps.Keys(hidden))
	if err := s.write(saved); err != nil {
		return err
	}
	s.generation++
	return nil
}

// DisplayTarget returns the saved display, or the first connected one when Automatic ("" if none).
// It is a function, not a method, so Wails does not bind it.
func DisplayTarget(s *Service) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	saved, _, err := s.read()
	if err != nil {
		return "", err
	}
	if saved.DisplayID != "" {
		return saved.DisplayID, nil
	}
	devices, err := s.list()
	if err != nil || len(devices) == 0 {
		return "", err
	}
	return targetID(saved, devices), nil
}

// Connection returns the saved Hub URL and token for the receiver. It is a function, not a
// method, so Wails does not bind it and the token never reaches the window.
func Connection(s *Service) (string, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, conn, err := s.read()
	return conn.URL, conn.Token, err
}

// Source returns the saved usage source without exposing it as a Wails method.
func Source(s *Service) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	saved, _, err := s.read()
	return saved.Source, err
}

// prepareConnection is shared by the local form and remote edits. The caller
// holds s.mu and commits the whole settings file only after validation.
func (s *Service) prepareConnection(req SaveRequest, saved file, next *file, conn connection, prevRolesSec rolesSecrets, fields map[string]string) (connection, rolesSecrets, error) {
	if req.Source != "Local" && req.Source != "Hub" {
		fields["source"] = "Choose Local or Hub."
	}
	if req.Roles != nil {
		roles := *req.Roles
		req.Roles = &roles
		// Existing read-only sessions can edit the connection without starting uploads.
		keepReadOnly := saved.Source == "Hub" && req.Source == "Hub" &&
			(saved.Roles == nil || !saved.Roles.UpstreamEnabled && !saved.Roles.HubEnabled &&
				saved.Roles.CollectorEnabled != nil && !*saved.Roles.CollectorEnabled) &&
			!roles.CollectorEnabled && !roles.HubEnabled && !roles.UpstreamEnabled && roles.DisplayEnabled
		if !roles.CollectorEnabled && !roles.HubEnabled {
			roles.UpstreamEnabled = false
			roles.DisplayEnabled = keepReadOnly
		}
		switch {
		case !roles.DisplayEnabled || !roles.UpstreamEnabled && !keepReadOnly:
			req.Source = "Local"
		case !roles.HubEnabled && roles.UpstreamEnabled:
			req.Source = "Hub"
		}
	}
	var origin, token string
	if req.Source == "Hub" {
		var ok bool
		origin, ok = hubinvite.ParseOrigin(req.URL)
		if !ok {
			fields["url"] = "Enter an http:// or https:// URL with a host and an optional port."
		}
		token = strings.TrimSpace(req.Token)
		if token == "" && origin == conn.URL {
			token = conn.Token
		}
		if token == "" {
			fields["token"] = "Enter the access token."
		} else if strings.ContainsFunc(token, unicode.IsControl) {
			fields["token"] = "The access token must not contain control characters."
		}
	}

	next.Source = req.Source
	nextRolesSec := prevRolesSec
	if req.Roles != nil {
		// Local forwarding can retain sharing only when its explicit destination
		// matches the saved display Hub. Ignore the inactive display URL in req.
		displayURL := origin
		if req.Source == "Local" && req.Roles.UseDisplayHub {
			if target, ok := hubinvite.ParseOrigin(req.Roles.UpstreamURL); ok && target == conn.URL {
				displayURL = target
			}
		}
		validatedRoles, updatedSec := validateRolesSave(req.Roles, s.rolesViewOf(saved, prevRolesSec), displayURL, prevRolesSec, fields)
		next.Roles = &validatedRoles
		nextRolesSec = updatedSec
		if req.Source == "Hub" && !validatedRoles.UpstreamEnabled && origin != "" && origin != updatedSec.UpstreamURL {
			nextRolesSec.UpstreamURL = origin
			nextRolesSec.UpstreamToken = ""
		}
		if validatedRoles.UpstreamEnabled {
			if req.Source == "Hub" && origin != updatedSec.UpstreamURL {
				fields["roles.upstreamUrl"] = "Upload and display must use the same Hub."
			}
			if req.Source == "Local" && updatedSec.UpstreamURL != conn.URL {
				// A read credential belongs only to the destination it was saved for.
				conn, next.Connection = connection{}, ""
			}
			if req.Source == "Local" && strings.TrimSpace(req.Token) != "" {
				origin, token = updatedSec.UpstreamURL, strings.TrimSpace(req.Token)
				if strings.ContainsFunc(token, unicode.IsControl) {
					fields["token"] = "The access token must not contain control characters."
				}
			}
		}
	}

	if len(fields) > 0 {
		return conn, prevRolesSec, nil
	}
	if token != "" {
		conn = connection{URL: origin, Token: token}
		plain, err := json.Marshal(conn)
		if err != nil {
			return conn, prevRolesSec, err
		}
		sealed, err := protect(plain, s.entropy)
		if err != nil {
			return conn, prevRolesSec, err
		}
		next.Connection = base64.StdEncoding.EncodeToString(sealed)
	}
	if req.Roles != nil {
		sealedRoles, err := s.sealRolesSecrets(nextRolesSec)
		if err != nil {
			return conn, prevRolesSec, err
		}
		next.RolesSecrets = sealedRoles
	}

	return conn, nextRolesSec, nil
}
