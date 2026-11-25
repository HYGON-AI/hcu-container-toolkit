package devices

import (
	"os"
	"path/filepath"
	"testing"
)

func TestVirtualConfigReplacementChangesIdentity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vdev.conf")
	contents := []byte("PciBusId: 0000:01:00.0\n")
	if err := os.WriteFile(path, contents, 0600); err != nil {
		t.Fatal(err)
	}
	data, first, err := ReadVirtualConfig(path)
	if err != nil || string(data) != string(contents) {
		t.Fatalf("read: %q %v", data, err)
	}
	_, same, err := ReadVirtualConfig(path)
	if err != nil || same != first {
		t.Fatalf("stable file changed identity: %v", err)
	}
	replacement := path + ".new"
	if err := os.WriteFile(replacement, contents, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, path); err != nil {
		t.Fatal(err)
	}
	_, second, err := ReadVirtualConfig(path)
	if err != nil || second == first {
		t.Fatalf("replacement reused identity: %v", err)
	}
}
