// Package util provides cross-platform utility functions shared across the application.
package util

import (
	"os"
	"path/filepath"
	"runtime"
)

// AppRootDir resolves the application root directory for cross-platform consistency.
//
// On macOS, if the executable is running inside a .app bundle
// (e.g. /path/to/syha.app/Contents/MacOS/syha), this function walks up the
// directory tree to find the .app boundary and returns the .app's parent
// directory. This ensures that runtime directories (logs/, syha-data/, plugins/)
// live alongside the .app bundle rather than being hidden inside it.
//
// On all other platforms (Windows, Linux), it returns the directory containing
// the executable binary.
func AppRootDir() string {
	exePath, err := os.Executable()
	if err != nil {
		wd, _ := os.Getwd()
		return wd
	}

	exeDir := filepath.Dir(exePath)

	// On macOS, detect whether we are running inside a .app bundle.
	// A .app bundle structure is: <name>.app/Contents/MacOS/[binary]
	// We want to walk up to the .app directory and then return its parent,
	// so that all runtime directories sit alongside the .app bundle.
	if runtime.GOOS == "darwin" {
		dir := exeDir
		for {
			if filepath.Ext(dir) == ".app" {
				// We've found the .app directory; return its parent.
				return filepath.Dir(dir)
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				// Reached filesystem root without finding .app
				break
			}
			dir = parent
		}
	}

	return exeDir
}
