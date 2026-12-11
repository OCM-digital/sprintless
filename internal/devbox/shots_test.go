package devbox

import (
	"os"
	"path/filepath"
	"testing"
)

func TestShotIsTheProjectsFileAndNoOther(t *testing.T) {
	dir := t.TempDir()
	p := &Previews{Shots: dir}
	if _, _, ok := p.Shot("webshop"); ok {
		t.Error("a project nothing was pictured of has a picture")
	}
	os.WriteFile(filepath.Join(dir, "webshop.png"), pngStart, 0o644)
	if path, taken, ok := p.Shot("webshop"); !ok || path != filepath.Join(dir, "webshop.png") || taken.IsZero() {
		t.Errorf("the picture: %q %v %v", path, taken, ok)
	}
	for _, name := range []string{"../webshop", "a/b", "", ".."} {
		if _, _, ok := p.Shot(name); ok {
			t.Errorf("%q names a picture", name)
		}
	}
	if _, _, ok := (&Previews{}).Shot("webshop"); ok {
		t.Error("a server that keeps no pictures has one")
	}
}
