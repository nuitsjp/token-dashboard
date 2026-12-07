package display

import (
	"bytes"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"log/slog"
	"testing"
)

func canvasService() *Service {
	return &Service{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

func canvasFrame(t *testing.T) Frame {
	t.Helper()
	var p, j bytes.Buffer
	if err := png.Encode(&p, image.NewRGBA(image.Rect(0, 0, Width, Height))); err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(&j, image.NewRGBA(image.Rect(0, 0, Height, Width)), &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	return Frame{PNG: p.Bytes(), JPEG: j.Bytes(), DeviceImage: j.Bytes(), OutputFormat: "jpeg"}
}

func TestThemeAssetSecurityAndValidation(t *testing.T) {
	validSVG := `<svg xmlns="http://www.w3.org/2000/svg" width="480" height="320"><rect width="480" height="320" fill="#000"/></svg>`
	validManifest := `{"formatVersion":2,"id":"t","name":"T","width":480,"height":320,"dataLayout":"service-bars","template":"template.svg.tmpl","stylesheet":"style.css"}`
	icons := map[string]string{"/assets/agents/claude.png": "data:image/png;base64,AA=="}
	cases := []struct {
		name  string
		tpl   string
		css   string
		extra map[string][]byte
		ok    bool
	}{
		{"valid minimal", validSVG, ".a { fill: #fff; }", nil, true},
		{"valid css var", validSVG, ":root { --c: #123; } .a { fill: var(--c); }", nil, true},
		{"valid relative asset", `<svg xmlns="http://www.w3.org/2000/svg" width="480" height="320"><image href="assets/a.svg"/></svg>`, "", map[string][]byte{"assets/a.svg": []byte("<svg/>")}, true},
		{"valid common icon", `<svg xmlns="http://www.w3.org/2000/svg" width="480" height="320"><image href="/assets/agents/claude.png"/></svg>`, "", nil, true},
		{"reject external http in tpl", `<svg xmlns="http://www.w3.org/2000/svg" width="480" height="320"><image href="https://example.com/a.png"/></svg>`, "", nil, false},
		{"reject external http in css", validSVG, ".a { background: url(https://example.com/a.png); }", nil, false},
		{"reject parent traversal", `<svg xmlns="http://www.w3.org/2000/svg" width="480" height="320"><image href="../secret.png"/></svg>`, "", nil, false},
		{"reject non-image data url", `<svg xmlns="http://www.w3.org/2000/svg" width="480" height="320"><image href="data:text/html,hi"/></svg>`, "", nil, false},
		{"reject unknown common icon", `<svg xmlns="http://www.w3.org/2000/svg" width="480" height="320"><image href="/assets/agents/nope.png"/></svg>`, "", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string][]byte{
				"theme.json":        []byte(validManifest),
				"template.svg.tmpl": []byte(tc.tpl),
				"style.css":         []byte(tc.css),
			}
			for k, v := range tc.extra {
				files[k] = v
			}
			_, err := CompileThemeFiles(files, icons, nil)
			if tc.ok && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !tc.ok && err == nil {
				t.Fatal("expected rejection, got nil")
			}
		})
	}
}
