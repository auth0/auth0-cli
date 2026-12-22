package plugins

import (
	"debug/elf"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// libcDetector reports the C library of the running system, which is "glibc" or
// "musl". It is only called on Linux.
type libcDetector func() (string, error)

// CurrentPlatform returns the platform that the CLI runs on. It returns the
// empty platform when no platform of a plugin matches this machine, including a
// Linux system whose C library cannot be told. The system is inspected once, on
// the first call, because the answer cannot change while the CLI runs.
func CurrentPlatform() Platform {
	return currentPlatform()
}

// currentPlatform finds the platform of this machine once.
var currentPlatform = sync.OnceValue(func() Platform {
	platform, _ := detectPlatform(runtime.GOOS, runtime.GOARCH, detectLibc)

	return platform
})

// detectPlatform is CurrentPlatform for the given Go operating system and
// architecture names, using detect to find the C library on Linux. It reports
// false for a combination that is not a platform, and when detect fails or
// reports a library that is not supported.
func detectPlatform(goos, goarch string, detect libcDetector) (Platform, bool) {
	var arch string

	switch goarch {
	case "amd64":
		arch = "x64"
	case "arm64":
		arch = "arm64"
	default:
		return "", false
	}

	libc := ""

	if goos == "linux" {
		var err error

		if libc, err = detect(); err != nil {
			return "", false
		}
	}

	return PlatformFor(goos, arch, libc)
}

// errLibcUnknown means the C library could not be told from the system.
var errLibcUnknown = errors.New("could not tell which C library this system uses")

// interpreterSources are the executables whose ELF interpreter names the C
// library of the system. The shell is dynamically linked on every mainstream
// Linux, including Alpine, where it is a BusyBox built against musl. The CLI
// itself is tried last because a static build has no interpreter.
var interpreterSources = []string{"/bin/sh", "/proc/self/exe"}

// glibcLoaderPatterns are the places to look for the dynamic loader of glibc,
// which is installed as ld-linux-<arch>.so.<n>. They are the last resort for a
// system that has no /bin/sh, such as a minimal container, when the CLI is a
// static build and so has no interpreter to read either. They are checked
// before the loaders of musl because a glibc system can have musl installed as
// well, for example from Debian's musl package.
var glibcLoaderPatterns = []string{
	"/lib64/ld-linux-*.so.2",
	"/lib/ld-linux-*.so.*",
	"/lib/*-linux-gnu/ld-linux-*.so.*",
	"/usr/lib64/ld-linux-*.so.2",
	"/usr/lib/ld-linux-*.so.*",
}

// muslLoaderPatterns are the places to look for the dynamic loader of musl,
// which is installed as ld-musl-<arch>.so.1. It means musl only when no loader
// of glibc is found.
var muslLoaderPatterns = []string{"/lib/ld-musl-*.so.1", "/usr/lib/ld-musl-*.so.1"}

// detectLibc tells glibc from musl by the dynamic loader that the system's own
// executables ask for, and falls back to looking for the loaders of glibc and
// then musl.
func detectLibc() (string, error) {
	return detectLibcFrom(interpreterSources, glibcLoaderPatterns, muslLoaderPatterns)
}

// detectLibcFrom is detectLibc for the given executables and loader patterns.
// A loader of glibc wins over a loader of musl, because the musl loader can be
// there on a glibc system.
func detectLibcFrom(sources, glibcPatterns, muslPatterns []string) (string, error) {
	for _, source := range sources {
		if libc, ok := libcOfExecutable(source); ok {
			return libc, nil
		}
	}

	if hasLoader(glibcPatterns) {
		return libcGlibc, nil
	}

	if hasLoader(muslPatterns) {
		return libcMusl, nil
	}

	return "", errLibcUnknown
}

// hasLoader reports whether any of the patterns matches a file.
func hasLoader(patterns []string) bool {
	for _, pattern := range patterns {
		if matches, err := filepath.Glob(pattern); err == nil && len(matches) > 0 {
			return true
		}
	}

	return false
}

// libcOfExecutable reads the ELF interpreter of the executable at path and
// reports the C library it belongs to.
func libcOfExecutable(path string) (string, bool) {
	file, err := elf.Open(path)
	if err != nil {
		return "", false
	}
	defer file.Close()

	section := file.Section(".interp")
	if section == nil || section.Size == 0 || section.Size > 4096 {
		return "", false
	}

	data, err := section.Data()
	if err != nil {
		return "", false
	}

	return libcOfInterpreter(strings.TrimRight(string(data), "\x00"))
}

// libcOfInterpreter maps the path of a dynamic loader to its C library, for
// example /lib/ld-musl-x86_64.so.1 to musl and /lib64/ld-linux-x86-64.so.2 to
// glibc.
func libcOfInterpreter(interpreter string) (string, bool) {
	name := interpreter[strings.LastIndex(interpreter, "/")+1:]

	switch {
	case strings.HasPrefix(name, "ld-musl-"):
		return libcMusl, true
	case strings.HasPrefix(name, "ld-linux"):
		return libcGlibc, true
	default:
		return "", false
	}
}
