package catalog

import (
	"errors"
	"strconv"
	"strings"

	"golang.org/x/mod/semver"
)

const AndroidDevRepository = "PiPiGaui/Cage-Dev-Releases"
const AndroidDevReleasesURL = "https://api.github.com/repos/" + AndroidDevRepository + "/releases?per_page=100"
const AndroidDevAPK = "CageDev-android-arm64.apk"

type AndroidDevCandidate struct {
	*Candidate
	VersionCode int64
}

// Android upgrades are ordered by the installed build number, independent of
// the upstream version on which a build was based.
func SelectAndroidDev(releases []Release, installedCode int64) (*AndroidDevCandidate, error) {
	if installedCode < 1 || installedCode > 2100000000 {
		return nil, errors.New("当前应用构建号无效，无法安全比较更新")
	}
	bestCode := installedCode
	var best *AndroidDevCandidate
	var incomplete bool
	for _, r := range releases {
		base, build, ok := strings.Cut(r.Tag, "-dev.")
		if r.Draft || r.Prerelease || !ok || semver.Canonical(base) != base || !semver.IsValid(base) || semver.Canonical(r.Tag) != r.Tag {
			continue
		}
		n, err := strconv.ParseInt(build, 10, 32)
		if err != nil || n <= bestCode || n > 2100000000 || strconv.FormatInt(n, 10) != build {
			continue
		}
		c := releaseAssets(r, AndroidDevRepository, AndroidDevAPK)
		if c == nil || c.Checksums.URL == "" {
			incomplete = true
			continue
		}
		best, bestCode = &AndroidDevCandidate{c, n}, n
	}
	if best == nil && incomplete {
		return nil, errors.New("GitHub 新版本缺少可验证的安卓安装包或校验清单，请稍后再试")
	}
	return best, nil
}
