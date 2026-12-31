package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yetone/alma/desktop-native/internal/nupdate"
)

func TestCommunityBuild(t *testing.T) {
	for _, k := range []string{"APPLE_API_KEY", "APPLE_ID", "APPLE_KEYCHAIN_PROFILE", "MYGO_LDFLAGS", "VITE_PUBLIC_POSTHOG_KEY", "ALMA_COMMUNITY_VERSION"} {
		t.Setenv(k, "")
	}
	p := &packer{repo: t.TempDir(), goos: "darwin", goarch: "arm64", version: "0.4.3223.1", community: true}
	if err := os.WriteFile(filepath.Join(p.repo, "package.json"), []byte(`{"version":"0.4.3223"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := p.configureCommunity(); err != nil {
		t.Fatal(err)
	}
	if p.feedURL != nupdate.CommunityURL || p.channel != "latest" || p.macName() != "Alma Community" || !p.rebuildServer || os.Getenv("ALMA_COMMUNITY_VERSION") != p.version {
		t.Fatal("wrong community configuration")
	}
	for _, bad := range []string{"0.4.3223", "0.4.3222.1", "0.4.3223.0", "0.4.3223.01"} {
		q := *p
		q.version = bad
		if q.configureCommunity() == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	p.identity = "Developer ID Application"
	if p.configureCommunity() == nil {
		t.Fatal("accepted a personal signing identity")
	}
	p.identity = ""
	t.Setenv("VITE_PUBLIC_POSTHOG_KEY", "test-key")
	if p.configureCommunity() == nil {
		t.Fatal("accepted tracking")
	}
}
