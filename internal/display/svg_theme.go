package display

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io/fs"
	"math"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"text/template"
)

// ThemeFormatVersion is the manifest formatVersion for resvg SVG themes.
const ThemeFormatVersion = 2

// ThemeManifest describes a theme.json file for an SVG theme.
type ThemeManifest struct {
	FormatVersion int    `json:"formatVersion"`
	ID            string `json:"id"`
	Name          string `json:"name"`
	Width         int    `json:"width"`
	Height        int    `json:"height"`
	DataLayout    string `json:"dataLayout"`
	Template      string `json:"template"`
	Stylesheet    string `json:"stylesheet"`
}

// CompiledTheme is a validated, self-contained SVG theme ready to render with resvg.
type CompiledTheme struct {
	Meta       Theme
	Template   *template.Template
	Stylesheet string
}

var allowedImageMIME = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
	".svg":  "image/svg+xml",
	".bmp":  "image/bmp",
	".ico":  "image/x-icon",
}

var (
	reAttrHref    = regexp.MustCompile(`(?i)(\b(?:xlink:)?href\s*=\s*)(["'])([^"']*)(["'])`)
	reCSSURL      = regexp.MustCompile(`(?i)url\(\s*(["']?)([^)"']+)(["']?)\s*\)`)
	reCSSVarDecl  = regexp.MustCompile(`--([a-zA-Z0-9_-]+)\s*:\s*([^;}\r\n]+);?`)
	reCSSVarUse   = regexp.MustCompile(`var\(\s*--([a-zA-Z0-9_-]+)\s*(?:,\s*([^)]+))?\)`)
	reRootBlock   = regexp.MustCompile(`(?s):root\s*\{([^}]*)\}`)
	reExternalURL = regexp.MustCompile(`(?i)(?:https?|ftp|file):`)
)

// ValidateManifest checks theme.json fields and dimension/dataLayout constraints.
func ValidateManifest(m ThemeManifest) (Theme, error) {
	if m.FormatVersion != ThemeFormatVersion {
		return Theme{}, fmt.Errorf("unsupported formatVersion %d", m.FormatVersion)
	}
	id := strings.TrimSpace(m.ID)
	name := strings.TrimSpace(m.Name)
	if id == "" || name == "" {
		return Theme{}, errors.New("theme id and name are required")
	}
	layout := strings.TrimSpace(m.DataLayout)
	switch {
	case m.Width == Width && m.Height == Height:
		if layout == "" {
			layout = "gauges"
		}
		if layout != "gauges" && layout != "bars" {
			return Theme{}, fmt.Errorf("unsupported dataLayout %q for %dx%d", layout, m.Width, m.Height)
		}
	case (m.Width == 480 && m.Height == 320) || (m.Width == 320 && m.Height == 480):
		if layout != "service-gauges" && layout != "service-bars" {
			return Theme{}, fmt.Errorf("unsupported dataLayout %q for %dx%d", layout, m.Width, m.Height)
		}
	default:
		return Theme{}, fmt.Errorf("unsupported theme size %dx%d", m.Width, m.Height)
	}
	if !isDirectFile(m.Template, ".svg", ".svg.tmpl") {
		return Theme{}, fmt.Errorf("invalid template file %q", m.Template)
	}
	if !isDirectFile(m.Stylesheet, ".css") {
		return Theme{}, fmt.Errorf("invalid stylesheet file %q", m.Stylesheet)
	}
	return Theme{
		ID:         id,
		Name:       name,
		Width:      m.Width,
		Height:     m.Height,
		DataLayout: layout,
	}, nil
}

func isDirectFile(name string, exts ...string) bool {
	if strings.TrimSpace(name) == "" || name != strings.TrimSpace(name) {
		return false
	}
	if strings.ContainsAny(name, `/\`) || name == "." || name == ".." {
		return false
	}
	lower := strings.ToLower(name)
	for _, ext := range exts {
		if strings.HasSuffix(lower, ext) && len(lower) > len(ext) {
			return true
		}
	}
	return false
}

// CompileThemeFiles validates and compiles a theme from an in-memory map of relative POSIX paths to bytes.
func CompileThemeFiles(files map[string][]byte, agentIcons map[string]string, funcs template.FuncMap) (*CompiledTheme, error) {
	rawManifest, ok := files["theme.json"]
	if !ok {
		return nil, errors.New("missing theme.json")
	}
	var m ThemeManifest
	if err := json.Unmarshal(rawManifest, &m); err != nil {
		return nil, fmt.Errorf("parse theme.json: %w", err)
	}
	meta, err := ValidateManifest(m)
	if err != nil {
		return nil, err
	}
	rawTpl, ok := files[m.Template]
	if !ok {
		return nil, fmt.Errorf("missing template %q", m.Template)
	}
	rawCSS, ok := files[m.Stylesheet]
	if !ok {
		return nil, fmt.Errorf("missing stylesheet %q", m.Stylesheet)
	}

	resolvedCSS, err := resolveCSSAssets(string(rawCSS), files, agentIcons)
	if err != nil {
		return nil, err
	}
	resolvedCSS = expandCSSVars(resolvedCSS)

	resolvedTpl, err := resolveTemplateAssets(string(rawTpl), files, agentIcons)
	if err != nil {
		return nil, err
	}

	parsed, err := template.New(meta.ID).Funcs(funcs).Option("missingkey=error").Parse(resolvedTpl)
	if err != nil {
		return nil, fmt.Errorf("parse template %s: %w", meta.ID, err)
	}
	return &CompiledTheme{
		Meta:       meta,
		Template:   parsed,
		Stylesheet: resolvedCSS,
	}, nil
}

// LoadBuiltinThemes loads and compiles all embedded themes from fsys.
func LoadBuiltinThemes(fsys fs.FS, agentIcons map[string]string, funcs template.FuncMap) (map[string]*CompiledTheme, error) {
	dirs := map[string]map[string][]byte{}
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if p == "benchmark" || p == "preview" || p == "node_modules" ||
				strings.HasPrefix(p, "themes/benchmark") || strings.HasPrefix(p, "themes/preview") || strings.HasPrefix(p, "themes/node_modules") {
				return fs.SkipDir
			}
			return nil
		}
		if path.Base(p) == "theme.json" {
			dir := path.Dir(p)
			if _, exists := dirs[dir]; !exists {
				dirs[dir] = map[string][]byte{}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for dir := range dirs {
		err := fs.WalkDir(fsys, dir, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil || d.IsDir() {
				return walkErr
			}
			rel := strings.TrimPrefix(p, dir+"/")
			if dir == "." {
				rel = p
			}
			data, readErr := fs.ReadFile(fsys, p)
			if readErr != nil {
				return readErr
			}
			dirs[dir][rel] = data
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	compiled := make(map[string]*CompiledTheme, len(dirs))
	for dir, files := range dirs {
		ct, err := CompileThemeFiles(files, agentIcons, funcs)
		if err != nil {
			return nil, fmt.Errorf("theme %s: %w", dir, err)
		}
		if _, dup := compiled[ct.Meta.ID]; dup {
			return nil, fmt.Errorf("duplicate builtin theme id %q", ct.Meta.ID)
		}
		compiled[ct.Meta.ID] = ct
	}
	return compiled, nil
}

func resolveAssetRef(ref string, files map[string][]byte, agentIcons map[string]string, allowCommonIcon bool) (string, error) {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.Contains(trimmed, "{{") {
		return ref, nil
	}
	if strings.HasPrefix(strings.ToLower(trimmed), "data:") {
		if !strings.HasPrefix(strings.ToLower(trimmed), "data:image/") {
			return "", fmt.Errorf("non-image data URL is forbidden: %q", trimmed)
		}
		return trimmed, nil
	}
	if reExternalURL.MatchString(trimmed) || strings.HasPrefix(trimmed, "//") {
		return "", fmt.Errorf("external URL is forbidden: %q", trimmed)
	}
	if strings.HasPrefix(trimmed, "/assets/agents/") {
		if !allowCommonIcon {
			return "", fmt.Errorf("common agent icon reference not allowed here: %q", trimmed)
		}
		icon, ok := agentIcons[trimmed]
		if !ok {
			return "", fmt.Errorf("unknown common agent icon: %q", trimmed)
		}
		return icon, nil
	}
	if strings.HasPrefix(trimmed, "/") {
		return "", fmt.Errorf("absolute path is forbidden: %q", trimmed)
	}
	clean := path.Clean(strings.ReplaceAll(trimmed, `\`, "/"))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("asset escapes theme folder: %q", trimmed)
	}
	// Strip optional #fragment
	filePart := clean
	fragment := ""
	if idx := strings.IndexByte(clean, '#'); idx >= 0 {
		filePart = clean[:idx]
		fragment = clean[idx:]
	}
	data, ok := files[filePart]
	if !ok {
		return "", fmt.Errorf("missing theme asset: %q", filePart)
	}
	mime, ok := allowedImageMIME[strings.ToLower(filepath.Ext(filePart))]
	if !ok {
		return "", fmt.Errorf("unsupported theme image extension: %q", filePart)
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data) + fragment, nil
}

func resolveTemplateAssets(tpl string, files map[string][]byte, agentIcons map[string]string) (string, error) {
	var firstErr error
	out := reAttrHref.ReplaceAllStringFunc(tpl, func(match string) string {
		if firstErr != nil {
			return match
		}
		parts := reAttrHref.FindStringSubmatch(match)
		resolved, err := resolveAssetRef(parts[3], files, agentIcons, true)
		if err != nil {
			firstErr = err
			return match
		}
		return parts[1] + parts[2] + resolved + parts[4]
	})
	if firstErr != nil {
		return "", firstErr
	}
	out = reCSSURL.ReplaceAllStringFunc(out, func(match string) string {
		if firstErr != nil {
			return match
		}
		parts := reCSSURL.FindStringSubmatch(match)
		resolved, err := resolveAssetRef(parts[2], files, agentIcons, true)
		if err != nil {
			firstErr = err
			return match
		}
		return "url(" + parts[1] + resolved + parts[3] + ")"
	})
	return out, firstErr
}

func resolveCSSAssets(css string, files map[string][]byte, agentIcons map[string]string) (string, error) {
	var firstErr error
	out := reCSSURL.ReplaceAllStringFunc(css, func(match string) string {
		if firstErr != nil {
			return match
		}
		parts := reCSSURL.FindStringSubmatch(match)
		resolved, err := resolveAssetRef(parts[2], files, agentIcons, true)
		if err != nil {
			firstErr = err
			return match
		}
		return "url(" + parts[1] + resolved + parts[3] + ")"
	})
	return out, firstErr
}

// expandCSSVars expands :root custom properties so authors can use CSS variables with resvg.
func expandCSSVars(css string) string {
	vars := map[string]string{}
	cleaned := reRootBlock.ReplaceAllStringFunc(css, func(block string) string {
		m := reRootBlock.FindStringSubmatch(block)
		if len(m) == 2 {
			for _, decl := range reCSSVarDecl.FindAllStringSubmatch(m[1], -1) {
				vars[decl[1]] = strings.TrimSpace(decl[2])
			}
		}
		return ""
	})
	if len(vars) == 0 {
		return css
	}
	return reCSSVarUse.ReplaceAllStringFunc(cleaned, func(use string) string {
		m := reCSSVarUse.FindStringSubmatch(use)
		if v, ok := vars[m[1]]; ok {
			return v
		}
		if len(m) >= 3 && strings.TrimSpace(m[2]) != "" {
			return strings.TrimSpace(m[2])
		}
		return use
	})
}

// InjectStylesheet inserts <style>...</style> right after the opening <svg ...> tag.
func InjectStylesheet(svg []byte, css string) []byte {
	trimmed := strings.TrimSpace(css)
	if trimmed == "" {
		return svg
	}
	idx := bytes.Index(svg, []byte("<svg"))
	if idx < 0 {
		return svg
	}
	end := bytes.IndexByte(svg[idx:], '>')
	if end < 0 {
		return svg
	}
	pos := idx + end + 1
	var buf bytes.Buffer
	buf.Grow(len(svg) + len(trimmed) + 32)
	buf.Write(svg[:pos])
	buf.WriteString("<style><![CDATA[")
	buf.WriteString(strings.ReplaceAll(trimmed, "]]>", "]]]]><![CDATA[>"))
	buf.WriteString("]]></style>")
	buf.Write(svg[pos:])
	return buf.Bytes()
}

// ArcPath builds the 270-degree circular gauge SVG path centered at (cx, cy) starting at 135 deg.
func ArcPath(cx, cy, radius, percent float64) string {
	clamped := math.Max(0, math.Min(100, percent))
	start := 135.0 * math.Pi / 180.0
	sweep := 270.0 * clamped / 100.0
	end := start + sweep*math.Pi/180.0
	x1 := cx + radius*math.Cos(start)
	y1 := cy + radius*math.Sin(start)
	if sweep == 0 {
		return fmt.Sprintf("M %.4f %.4f L %.4f %.4f", x1, y1, x1, y1)
	}
	x2 := cx + radius*math.Cos(end)
	y2 := cy + radius*math.Sin(end)
	largeArc := 0
	if sweep > 180.0 {
		largeArc = 1
	}
	return fmt.Sprintf("M %.4f %.4f A %.4f %.4f 0 %d 1 %.4f %.4f", x1, y1, radius, radius, largeArc, x2, y2)
}

func xmlEscape(s string) string {
	return html.EscapeString(s)
}
