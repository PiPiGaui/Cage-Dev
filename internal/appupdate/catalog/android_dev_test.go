package catalog

import (
	"strings"
	"testing"
)

func androidDevRelease(tag string) Release {
	base := "https://github.com/" + AndroidDevRepository + "/releases/download/" + tag + "/"
	return Release{Tag: tag, Assets: []Asset{
		{Name: AndroidDevAPK, URL: base + AndroidDevAPK, State: "uploaded", Size: 123, Digest: "sha256:" + strings.Repeat("1", 64)},
		{Name: "SHA256SUMS", URL: base + "SHA256SUMS", State: "uploaded", Size: 160},
	}}
}

func TestAndroidDevSelectionTracksCodeAcrossUpstreamVersions(t *testing.T) {
	current := androidDevRelease("v0.3.0-dev.13")
	next := androidDevRelease("v0.2.2-dev.14")
	older := androidDevRelease("v1.0.0-dev.12")
	candidate, err := SelectAndroidDev([]Release{current, next, older}, 13)
	if err != nil || candidate == nil || candidate.Version != "0.2.2-dev.14" || candidate.VersionCode != 14 || candidate.Archive.Size != 123 {
		t.Fatalf("unexpected update %#v, %v", candidate, err)
	}
	manifest := []byte(strings.Repeat("1", 64) + "  " + AndroidDevAPK + "\n")
	if digest, err := candidate.SHA256(manifest); err != nil || digest != strings.Repeat("1", 64) {
		t.Fatalf("digest %q, %v", digest, err)
	}
	for _, bad := range []string{
		strings.Repeat("2", 64) + "  " + AndroidDevAPK, string(manifest) + string(manifest), strings.ReplaceAll(string(manifest), AndroidDevAPK, "other.apk"),
	} {
		if _, err := candidate.SHA256([]byte(bad)); err == nil {
			t.Fatal("accepted conflicting, duplicate or irrelevant checksum")
		}
	}
	if candidate, err = SelectAndroidDev([]Release{next, current}, 14); err != nil || candidate != nil {
		t.Fatalf("equal/older build offered %#v, %v", candidate, err)
	}
}

func TestAndroidDevPinsChannelAndBothAssetURLs(t *testing.T) {
	broken := []func(*Release){
		func(r *Release) {
			r.Assets[0].URL = strings.Replace(r.Assets[0].URL, AndroidDevRepository, Repository, 1)
		},
		func(r *Release) { r.Assets[1].URL = strings.Replace(r.Assets[1].URL, r.Tag, "latest", 1) },
		func(r *Release) { r.Assets[0].URL += "?redirect=elsewhere" },
		func(r *Release) { r.Assets[0].Size = 0 },
		func(r *Release) { r.Assets[0].Size = MaxArchive + 1 },
		func(r *Release) { r.Assets[0].Name = "Cage-0.2.2-android-arm64.apk" },
		func(r *Release) { r.Assets[0].State = "new" },
		func(r *Release) { r.Assets = r.Assets[:1] },
		func(r *Release) { r.Assets = nil },
	}
	for i, corrupt := range broken {
		r := androidDevRelease("v0.2.2-dev.14")
		corrupt(&r)
		if val, err := SelectAndroidDev([]Release{r}, 13); val != nil || err == nil {
			t.Fatalf("invalid new release %d accepted or hidden as up to date", i)
		}
	}
	for _, tag := range []string{"v0.2.2", "v0.2.2-dev.2147483648", "v0.2.2-dev.014", "v0.2.2-dev.14+other", "other-dev.14"} {
		if val, err := SelectAndroidDev([]Release{androidDevRelease(tag)}, 13); val != nil || err != nil {
			t.Fatalf("unrelated tag %s affected channel", tag)
		}
	}
	for _, state := range []string{"draft", "prerelease"} {
		r := androidDevRelease("v0.2.2-dev.14")
		r.Draft = state == "draft"
		r.Prerelease = state == "prerelease"
		if val, err := SelectAndroidDev([]Release{r}, 13); val != nil || err != nil {
			t.Fatalf("unpublished channel %s offered", state)
		}
	}
}
