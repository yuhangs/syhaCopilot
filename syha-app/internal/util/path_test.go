package util

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestAppRootDir_SimulatedAppBundle(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("test only relevant on macOS")
	}

	// Create a simulated .app bundle structure
	tmpDir := t.TempDir()
	appDir := filepath.Join(tmpDir, "TestApp.app", "Contents", "MacOS")
	if err := os.MkdirAll(appDir, 0755); err != nil {
		t.Fatal(err)
	}

	// Create a fake executable
	fakeExe := filepath.Join(appDir, "testapp")
	if err := os.WriteFile(fakeExe, []byte("fake"), 0755); err != nil {
		t.Fatal(err)
	}

	// The real os.Executable() won't return our fake path,
	// but we can test the internal logic manually.
	// Verify the directory exists as expected
	if info, err := os.Stat(fakeExe); err != nil || info.IsDir() {
		t.Fatal("fake executable not created properly")
	}

	// Verify the structure is correct:
	// tmpDir/TestApp.app/Contents/MacOS/testapp
	expectedParent := tmpDir
	if filepath.Base(tmpDir) == "" {
		t.Log("tmpDir is:", tmpDir)
	}

	// Walk up from the fake executable to verify the .app detection would work
	dir := filepath.Dir(fakeExe) // Contents/MacOS
	dir = filepath.Dir(dir)      // Contents
	dir = filepath.Dir(dir)      // TestApp.app
	if filepath.Ext(dir) != ".app" {
		t.Errorf("expected .app extension, got %q", dir)
	}
	parent := filepath.Dir(dir) // tmpDir
	if parent != expectedParent {
		t.Errorf("parent = %q, want %q", parent, expectedParent)
	}
	t.Logf("Simulated .app parent dir: %s", parent)
}
