//go:build darwin || linux || freebsd || netbsd

package duckdb

import "github.com/ebitengine/purego"

func openOSLibrary(name string) (uintptr, error) {
	return purego.Dlopen(name, purego.RTLD_NOW|purego.RTLD_GLOBAL)
}

func closeOSLibrary(handle uintptr) error {
	return purego.Dlclose(handle)
}

func librarySymbol(handle uintptr, name string) (uintptr, error) {
	return purego.Dlsym(handle, name)
}
