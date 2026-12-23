package buildinfo

import (
	"fmt"
	"regexp"
	"runtime"
	"runtime/debug"
	"strings"
)

var (
	Version   string
	Revision  string
	Branch    string
	BuildUser string
	BuildDate string
	GoVersion = runtime.Version()
)

type BuildInfo struct {
	Version   string
	Revision  string
	Branch    string
	BuildUser string
	BuildDate string
	GoVersion string
}

// NewDefaultBuildInfo returns the build information obtained from ldflags.
func NewDefaultBuildInfo() BuildInfo {
	return NewBuildInfo(Version, Branch, BuildDate, BuildUser, GoVersion, Revision)
}

// NewBuildInfo returns an object with the build information.
func NewBuildInfo(version, branch, buildDate, buildUser, goVersion, revision string) BuildInfo {
	return BuildInfo{
		Version:   version,
		Branch:    branch,
		BuildDate: buildDate,
		BuildUser: buildUser,
		GoVersion: goVersion,
		Revision:  revision,
	}
}

// FeatureVersion returns the version that decides whether a feature that is
// limited to builds made from source and prerelease builds is available. It is
// Version when the linker set it, which is how the releases and make build are
// made.
//
// A build made with go install has no Version, but the Go toolchain records the
// version of the main module in it: the tag, such as v1.43.0 for a stable
// release, or a prerelease or a pseudo version. That one is returned, so that a
// stable release is not mistaken for a build made from source. It is empty for a
// build with no usable version: no build information, "(devel)", which is what
// go run and go test give, and a stable tag with uncommitted changes, which is a
// build made from source.
func FeatureVersion() string {
	return featureVersion(Version, debug.ReadBuildInfo)
}

// featureVersion is FeatureVersion for the given Version and reader of the build
// information.
func featureVersion(version string, read func() (*debug.BuildInfo, bool)) string {
	if version != "" {
		return version
	}

	info, ok := read()
	if !ok || info == nil {
		return ""
	}

	module := info.Main.Version
	if module == "(devel)" || strings.HasSuffix(module, "+dirty") {
		return ""
	}

	return module
}

// pseudoVersion matches the end of a version that Go made up for a commit that has
// no tag.
var pseudoVersion = regexp.MustCompile(`[-.]\d{14}-[0-9a-f]{12}$`)

// EnginesVersion returns the version that a plugin's engines constraint is
// checked against. It is empty, which meets every constraint, for a build that is
// not of a tag, because Go derives its version from the last tag it can find.
func EnginesVersion() string {
	return enginesVersion(FeatureVersion())
}

func enginesVersion(version string) string {
	if pseudoVersion.MatchString(version) {
		return ""
	}

	return version
}

func GetVersionWithCommit() string {
	return fmt.Sprintf("%v %v", Version, Revision)
}
