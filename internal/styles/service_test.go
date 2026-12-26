package styles

import (
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"token-monitor-turzx/internal/fault"
)

func testService(t testing.TB, dir string) *Service {
	t.Helper()
	return New(dir, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func writeStyle(t testing.TB, dir, id, name string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := []byte(`{"formatVersion":2,"id":"` + id + `","name":"` + name + `","width":1920,"height":462,"template":"template.svg.tmpl","stylesheet":"style.css"}`)
	for name, body := range map[string]string{"theme.json": string(manifest), "template.svg.tmpl": `<svg xmlns="http://www.w3.org/2000/svg" width="1920" height="462"></svg>`, "style.css": ".bg{fill:#000}"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func BenchmarkStyle(b *testing.B) {
	root := b.TempDir()
	service := testService(b, filepath.Join(root, "styles"))
	folder := filepath.Join(root, "source")
	writeStyle(b, folder, "night", "Night")
	add := func(b *testing.B) {
		draft, err := service.BeginImport(folder, nil)
		if err != nil {
			b.Fatal(err)
		}
		if err := service.FinishImport(draft.Token); err != nil {
			b.Fatal(err)
		}
	}
	b.Run("import-delete", func(b *testing.B) {
		for b.Loop() {
			add(b)
			if err := service.Delete("night"); err != nil {
				b.Fatal(err)
			}
		}
	})
	add(b)
	b.Run("list", func(b *testing.B) {
		for b.Loop() {
			if list, err := service.List(); err != nil || len(list) != 1 || list[0].Unavailable {
				b.Fatalf("list = %+v, err = %v", list, err)
			}
		}
	})
	b.Run("catalog", func(b *testing.B) {
		for b.Loop() {
			if _, err := Catalog(service, "night"); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func public(t *testing.T, err error) *fault.Error {
	t.Helper()
	var target *fault.Error
	if !errors.As(err, &target) {
		t.Fatalf("error %v", err)
	}
	return target
}

func TestImportKeepsTheCopyWhenTheSourceChanges(t *testing.T) {
	root := t.TempDir()
	folder := filepath.Join(root, "source")
	writeStyle(t, folder, "night", "Night")
	if err := os.WriteFile(filepath.Join(root, "outside.txt"), []byte("outside"), 0o644); err != nil {
		t.Fatal(err)
	}
	store := filepath.Join(root, "styles")
	service := testService(t, store)
	draft, err := service.BeginImport(folder, nil)
	if err != nil {
		t.Fatal(err)
	}
	if draft.ID != "night" || draft.Name != "Night" {
		t.Fatalf("draft %+v", draft)
	}
	if _, ok := draft.Files["outside.txt"]; ok {
		t.Fatal("copied a file outside the folder")
	}
	if err := service.FinishImport(draft.Token); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "theme.json"), []byte(`{"formatVersion":2,"id":"night","name":"Changed","width":1920,"height":462,"template":"template.svg.tmpl","stylesheet":"style.css"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	again := testService(t, store)
	list, err := again.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != "night" || list[0].Name != "Night" {
		t.Fatalf("stored %+v", list)
	}
}

func TestImportRejectsInvalidFoldersAndDuplicates(t *testing.T) {
	root := t.TempDir()
	store := filepath.Join(root, "styles")
	service := testService(t, store)
	cases := []struct {
		name string
		body string
	}{
		{"missing", ""},
		{"version", `{"formatVersion":1,"id":"night","name":"Night","width":1920,"height":462,"template":"template.svg.tmpl","stylesheet":"style.css"}`},
		{"name", `{"formatVersion":2,"id":"night","name":" ","width":1920,"height":462,"template":"template.svg.tmpl","stylesheet":"style.css"}`},
		{"size", `{"formatVersion":2,"id":"night","name":"Night","width":100,"height":462,"template":"template.svg.tmpl","stylesheet":"style.css"}`},
		{"template", `{"formatVersion":2,"id":"night","name":"Night","width":1920,"height":462,"template":"nested/template.svg.tmpl","stylesheet":"style.css"}`},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			dir := filepath.Join(root, item.name)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if item.body != "" {
				if err := os.WriteFile(filepath.Join(dir, "theme.json"), []byte(item.body), 0o644); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "template.svg.tmpl"), []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="1920" height="462"></svg>`), 0o644); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "style.css"), []byte(""), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			_, err := service.BeginImport(dir, nil)
			got := public(t, err)
			if got.Code != "INVALID" || got.Message != "This folder is not a valid style." {
				t.Fatalf("error %+v", got)
			}
		})
	}
	folder := filepath.Join(root, "source")
	writeStyle(t, folder, "night", "Night")
	_, err := service.BeginImport(folder, []string{"night"})
	got := public(t, err)
	if got.Code != "DUPLICATE" || got.Message != "This style id is already defined." {
		t.Fatalf("error %+v", got)
	}
	entries, readErr := os.ReadDir(store)
	if readErr != nil && !os.IsNotExist(readErr) {
		t.Fatal(readErr)
	}
	if len(entries) != 0 {
		t.Fatalf("invalid import left %+v", entries)
	}
}

func TestCopyFailureRemovesThePartialCopy(t *testing.T) {
	root := t.TempDir()
	folder := filepath.Join(root, "source")
	writeStyle(t, folder, "night", "Night")
	blocked := filepath.Join(root, "blocked")
	if err := os.WriteFile(blocked, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	service := testService(t, blocked)
	_, err := service.BeginImport(folder, nil)
	got := public(t, err)
	if got.Code != "COPY" || got.Message != "Could not copy the style into the app." {
		t.Fatalf("error %+v", got)
	}
	store := filepath.Join(root, "styles")
	if err := os.MkdirAll(store, 0o755); err != nil {
		t.Fatal(err)
	}
	service = testService(t, store)
	draft, err := service.BeginImport(folder, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.CancelImport(draft.Token); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(store, incomingDir, draft.Token)); !os.IsNotExist(err) {
		t.Fatalf("cancelled copy remains: %v", err)
	}
	writeStyle(t, filepath.Join(root, "bad-id"), ".incoming", "Incoming")
	_, err = service.BeginImport(filepath.Join(root, "bad-id"), nil)
	got = public(t, err)
	if got.Code != "COPY" || got.Message != "Could not copy the style into the app." {
		t.Fatalf("error %+v", got)
	}
	draft, err = service.BeginImport(folder, nil)
	if err != nil {
		t.Fatal(err)
	}
	writeStyle(t, filepath.Join(store, "night"), "night", "Already")
	err = service.FinishImport(draft.Token)
	got = public(t, err)
	if got.Code != "DUPLICATE" || got.Message != "This style id is already defined." {
		t.Fatalf("error %+v", got)
	}
	if _, err := os.Stat(filepath.Join(store, incomingDir, draft.Token)); !os.IsNotExist(err) {
		t.Fatalf("rejected copy remains: %v", err)
	}
	list, err := service.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Name != "Already" {
		t.Fatalf("existing definition changed: %+v", list)
	}
}

func TestDeleteRemovesOnlyTheStoredStyleAndAllowsAddingItAgain(t *testing.T) {
	root := t.TempDir()
	store := filepath.Join(root, "styles")
	writeStyle(t, filepath.Join(store, "night"), "night", "Night")
	writeStyle(t, filepath.Join(store, "dawn"), "dawn", "Dawn")
	source := filepath.Join(root, "source")
	writeStyle(t, source, "night", "Night")
	service := testService(t, store)
	if err := service.Delete("night"); err != nil {
		t.Fatal(err)
	}
	list, err := service.List()
	if err != nil || len(list) != 1 || list[0].ID != "dawn" {
		t.Fatalf("list %v %v", list, err)
	}
	if _, err := os.Stat(filepath.Join(source, "theme.json")); err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(filepath.Join(store, incomingDir)); len(left) != 0 {
		t.Fatalf("left %v", left)
	}
	draft, err := service.BeginImport(source, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.FinishImport(draft.Token); err != nil {
		t.Fatal(err)
	}
}

func TestDeleteFailsWithoutChangingTheDefinitions(t *testing.T) {
	store := filepath.Join(t.TempDir(), "styles")
	writeStyle(t, filepath.Join(store, "night"), "night", "Night")
	service := testService(t, store)
	for _, id := range []string{"gauges", "bars", "missing", "", "..", "../night", incomingDir} {
		got := public(t, service.Delete(id))
		if got.Code != "DELETE" || got.Message != "Could not delete the style." {
			t.Fatalf("%q: %v", id, got)
		}
	}
	if list, err := service.List(); err != nil || len(list) != 1 {
		t.Fatalf("list %v %v", list, err)
	}
}
